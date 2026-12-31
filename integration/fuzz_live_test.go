package integration

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/testenv"
)

// Live fuzz tests are opt-in a third time over the mutating live tests: the
// mutating tests need FERAL_LIVE_MUTATE=1 and FERAL_MUTATE_ACCOUNT on a
// `--test` account, and these also need FERAL_LIVE_FUZZ to a positive step
// budget. They only ever create run-named folders and clean them up.
//
//	FERAL_LIVE_MUTATE=1 FERAL_MUTATE_ACCOUNT=test_account \
//	    FERAL_LIVE_FUZZ=100 FERAL_LIVE_FUZZ_SEED=1 \
//	    go test ./integration/ -run LiveFuzz -v

const (
	liveFuzzEnvVar     = "FERAL_LIVE_FUZZ"
	liveFuzzSeedEnvVar = "FERAL_LIVE_FUZZ_SEED"
)

// liveFuzzBudget reads FERAL_LIVE_FUZZ, skipping when it is unset or not
// positive, and clamps the budget to [1, maxBudget].
func liveFuzzBudget(t *testing.T, maxBudget int) int {
	t.Helper()
	raw := strings.TrimSpace(testenv.Getenv(t, liveFuzzEnvVar))
	if raw == "" {
		t.Skipf("live fuzz tests are opt-in; set %s to a positive step budget", liveFuzzEnvVar)
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		t.Skipf("%s=%q is not a positive integer; skipping live fuzz", liveFuzzEnvVar, raw)
	}
	if n > maxBudget {
		n = maxBudget
	}
	return n
}

// liveFuzzSeed reads the optional seed and always logs it so a failure can be
// replayed.
func liveFuzzSeed(t *testing.T) uint64 {
	t.Helper()
	seed := uint64(time.Now().UnixNano())
	raw := strings.TrimSpace(testenv.Getenv(t, liveFuzzSeedEnvVar))
	if raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			t.Fatalf("invalid %s=%q: %v", liveFuzzSeedEnvVar, raw, err)
		}
		seed = parsed
	}
	t.Logf("live fuzz seed %d (rerun with %s=%d)", seed, liveFuzzSeedEnvVar, seed)
	return seed
}

// TestMutationLiveFuzzModel mutates only three fresh run folders against a
// real test account and compares the server's folder contents with a subject
// oracle after every five operations and at the end.
func TestMutationLiveFuzzModel(t *testing.T) {
	steps := liveFuzzBudget(t, 100)
	seed := liveFuzzSeed(t)
	client, acc := mutationClientAccount(t)

	coldBuilder := func() mailclient.MailClient {
		config, err := cfg_g.LoadConfigNoWrite()
		if err != nil || config == nil {
			t.Fatalf("loading configuration for cold client: %v", err)
		}
		cfg := *config
		cfg.SelectedAccount = cfg_g.NameOf(acc)
		cfg.CacheRoot = t.TempDir()
		cfg.AccountCache = cachedir.At(cfg.CacheRoot)
		cfg.ReadOnly = false
		cfg.Limit = 50
		cold, err := mailops.NewMailClient(acc, &cfg, report.Discard())
		if err != nil {
			t.Fatalf("building cold client for %q: %v", acc.Name, err)
		}
		return cold
	}

	runLiveFuzzModel(t, client, acc.Type, seed, steps, 150*time.Millisecond, coldBuilder)
}

// TestMutationLiveFuzzMessages uploads adversarial synthetic messages to one
// fresh folder and verifies each round-trips through the download paths.
func TestMutationLiveFuzzMessages(t *testing.T) {
	count := liveFuzzBudget(t, 20)
	seed := liveFuzzSeed(t)
	client, _ := mutationClientAccount(t)

	folder := runFolder("fuzz_msg")
	cleanupFolders(t, client, folder)
	if err := client.EnsureLabelExists(label.FromServer(folder)); err != nil {
		t.Fatalf("creating folder %q: %v", folder, err)
	}
	runLiveFuzzMessages(t, client, folder, seed, count, 150*time.Millisecond)
}

func isFolderStyle(backendType string) bool {
	return strings.EqualFold(backendType, "outlook")
}

type fuzzModelRun struct {
	t           *testing.T
	client      mailclient.MailClient
	folders     [3]string
	want        map[string]map[string]bool
	runID       string
	rng         *rand.Rand
	pace        time.Duration
	folderStyle bool
	subjectSeq  int
}

// runLiveFuzzModel drives a stateful model over three fresh folders, checks
// the subject oracle against the server periodically, and finally checks a
// cold cache built by coldBuilder.
func runLiveFuzzModel(t *testing.T, client mailclient.MailClient, backendType string, seed uint64, steps int, pace time.Duration, coldBuilder func() mailclient.MailClient) {
	t.Helper()
	folders := [3]string{runFolder("fuzz_a"), runFolder("fuzz_b"), runFolder("fuzz_c")}
	cleanupFolders(t, client, folders[0], folders[1], folders[2])
	for _, f := range folders {
		if err := client.EnsureLabelExists(label.FromServer(f)); err != nil {
			t.Fatalf("creating folder %q: %v", f, err)
		}
	}

	st := &fuzzModelRun{
		t:           t,
		client:      client,
		folders:     folders,
		want:        make(map[string]map[string]bool),
		runID:       fmt.Sprintf("%d-%d", seed, time.Now().UnixNano()%1000000),
		rng:         rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		pace:        pace,
		folderStyle: isFolderStyle(backendType),
	}
	for _, f := range folders {
		st.want[f] = make(map[string]bool)
	}
	st.seedModelMessages(4)

	for step := 1; step <= steps; step++ {
		st.step()
		if step%5 == 0 || step == steps {
			verifyLiveFuzzOracle(t, client, folders, st.want)
		}
	}
	if coldBuilder == nil {
		return
	}
	cold := coldBuilder()
	for _, f := range folders {
		fuzzCompareSubjects(t, "cold cache folder "+f, subjectsIn(t, cold, f), st.want[f])
	}
}

func (s *fuzzModelRun) seedModelMessages(n int) {
	for i := 0; i < n; i++ {
		s.uploadTo(s.folders[0])
	}
}

func (s *fuzzModelRun) uploadTo(folder string) {
	s.subjectSeq++
	subject := fmt.Sprintf("[feral-test %s] Fuzz Model #%d", s.runID, s.subjectSeq)
	raw := fuzzModelMessage(subject, s.runID, s.subjectSeq)
	if _, err := s.client.UploadRawEmail(raw, label.FromServer(folder)); err != nil {
		s.t.Fatalf("uploading model message %d to %q: %v", s.subjectSeq, folder, err)
	}
	s.want[folder][subject] = true
}

func fuzzModelMessage(subject, runID string, seq int) []byte {
	overrides := map[string]string{
		"Subject": subject,
		"From":    fmt.Sprintf("Fuzz Model %d <fuzz-model-%d@example.com>", seq, seq),
	}
	body := fmt.Sprintf("Synthetic fuzz model message #%d.\r\n", seq)
	return fuzzRawMessage(runID, seq, overrides, body)
}

func (s *fuzzModelRun) step() {
	op := s.rng.IntN(100)
	switch {
	case op < 20:
		s.opMoveSingle()
	case op < 35:
		s.opMoveBatch()
	case op < 50:
		s.opCopy()
	case op < 60:
		s.opMark(true)
	case op < 70:
		s.opMark(false)
	case op < 80:
		s.opSetFlagged()
	case op < 88:
		s.opUpload()
	case op < 96:
		s.opDelete()
	default:
		s.opFetch()
	}
	if s.pace > 0 {
		time.Sleep(s.pace)
	}
}

func (s *fuzzModelRun) randomPair() (string, string) {
	src := s.rng.IntN(3)
	dst := (src + 1 + s.rng.IntN(2)) % 3
	return s.folders[src], s.folders[dst]
}

func (s *fuzzModelRun) candidateSubjects(src, dst string) []string {
	var out []string
	for subject := range s.want[src] {
		if !s.want[dst][subject] {
			out = append(out, subject)
		}
	}
	sort.Strings(out)
	return out
}

func (s *fuzzModelRun) idsForSubject(folder, subject string) []email.ID {
	ids := idsFor(s.t, s.client, folder, []string{subject})
	if len(ids) == 0 {
		s.t.Fatalf("oracle drift: subject %q missing from %q", subject, folder)
	}
	return email.IDs(ids)
}

func (s *fuzzModelRun) moveWant(src, dst string, subjects []string) {
	for _, subject := range subjects {
		delete(s.want[src], subject)
		s.want[dst][subject] = true
	}
}

func (s *fuzzModelRun) opMoveSingle() {
	src, dst := s.randomPair()
	cands := s.candidateSubjects(src, dst)
	if len(cands) == 0 {
		return
	}
	subject := cands[s.rng.IntN(len(cands))]
	ids := s.idsForSubject(src, subject)
	if err := s.client.MoveEmail(ids, label.FromServer(src), label.FromServer(dst)); err != nil {
		s.t.Fatalf("MoveEmail(%q -> %q): %v", src, dst, err)
	}
	s.moveWant(src, dst, []string{subject})
}

func (s *fuzzModelRun) opMoveBatch() {
	src, dst := s.randomPair()
	cands := s.candidateSubjects(src, dst)
	if len(cands) == 0 {
		return
	}
	n := 1 + s.rng.IntN(2)
	if n > len(cands) {
		n = len(cands)
	}
	perm := s.rng.Perm(len(cands))[:n]
	chosen := make([]string, 0, n)
	for _, i := range perm {
		chosen = append(chosen, cands[i])
	}
	ids := idsFor(s.t, s.client, src, chosen)
	if len(ids) != len(chosen) {
		s.t.Fatalf("move batch in %q matched %d ids for %d subjects", src, len(ids), len(chosen))
	}
	if err := s.client.MoveEmail(email.IDs(ids), label.FromServer(src), label.FromServer(dst)); err != nil {
		s.t.Fatalf("batch MoveEmail(%q -> %q): %v", src, dst, err)
	}
	s.moveWant(src, dst, chosen)
}

func (s *fuzzModelRun) opCopy() {
	src, dst := s.randomPair()
	cands := s.candidateSubjects(src, dst)
	if len(cands) == 0 {
		return
	}
	subject := cands[s.rng.IntN(len(cands))]
	ids := s.idsForSubject(src, subject)
	if err := s.client.CopyEmail(ids, label.FromServer(src), label.FromServer(dst)); err != nil {
		s.t.Fatalf("CopyEmail(%q -> %q): %v", src, dst, err)
	}
	s.want[dst][subject] = true
}

func (s *fuzzModelRun) opMark(read bool) {
	folder := s.randomNonEmptyFolder()
	if folder == "" {
		return
	}
	subject := s.randomSubjectIn(folder)
	ids := s.idsForSubject(folder, subject)
	if read {
		if err := s.client.MarkAsRead(ids); err != nil {
			s.t.Fatalf("MarkAsRead(%q): %v", folder, err)
		}
		return
	}
	if err := s.client.MarkAsUnread(ids); err != nil {
		s.t.Fatalf("MarkAsUnread(%q): %v", folder, err)
	}
}

func (s *fuzzModelRun) opSetFlagged() {
	folder := s.randomNonEmptyFolder()
	if folder == "" {
		return
	}
	subject := s.randomSubjectIn(folder)
	ids := s.idsForSubject(folder, subject)
	flagged := s.rng.IntN(2) == 0
	err := s.client.SetFlagged(ids, flagged)
	if err != nil && !errors.Is(err, errors.ErrUnsupported) {
		s.t.Fatalf("SetFlagged(%q, %v): %v", folder, flagged, err)
	}
}

func (s *fuzzModelRun) opUpload() {
	if s.totalDistinctSubjects() >= 10 {
		return
	}
	folder := s.folders[s.rng.IntN(3)]
	s.uploadTo(folder)
}

func (s *fuzzModelRun) opDelete() {
	if s.totalEntries() <= 1 {
		return
	}
	folder := s.randomNonEmptyFolder()
	if folder == "" {
		return
	}
	subject := s.randomSubjectIn(folder)
	ids := s.idsForSubject(folder, subject)
	if err := s.client.DeleteMessages(ids, label.FromServer(folder)); err != nil {
		s.t.Fatalf("DeleteMessages(%q): %v", folder, err)
	}
	if s.folderStyle {
		delete(s.want[folder], subject)
		return
	}
	for _, f := range s.folders {
		delete(s.want[f], subject)
	}
}

func (s *fuzzModelRun) opFetch() {
	folder := s.folders[s.rng.IntN(3)]
	if _, err := s.client.FetchAndDownloadEmails(label.FromServer(folder), "fuzz"); err != nil {
		s.t.Fatalf("FetchAndDownloadEmails(%q): %v", folder, err)
	}
}

func (s *fuzzModelRun) randomNonEmptyFolder() string {
	var nonEmpty []string
	for _, f := range s.folders {
		if len(s.want[f]) > 0 {
			nonEmpty = append(nonEmpty, f)
		}
	}
	if len(nonEmpty) == 0 {
		return ""
	}
	return nonEmpty[s.rng.IntN(len(nonEmpty))]
}

func (s *fuzzModelRun) randomSubjectIn(folder string) string {
	subjects := make([]string, 0, len(s.want[folder]))
	for subject := range s.want[folder] {
		subjects = append(subjects, subject)
	}
	sort.Strings(subjects)
	return subjects[s.rng.IntN(len(subjects))]
}

func (s *fuzzModelRun) totalDistinctSubjects() int {
	seen := make(map[string]bool)
	for _, m := range s.want {
		for subject := range m {
			seen[subject] = true
		}
	}
	return len(seen)
}

func (s *fuzzModelRun) totalEntries() int {
	total := 0
	for _, m := range s.want {
		total += len(m)
	}
	return total
}

func verifyLiveFuzzOracle(t *testing.T, client mailclient.MailClient, folders [3]string, want map[string]map[string]bool) {
	t.Helper()
	for _, folder := range folders {
		ids, err := client.FetchAndDownloadEmails(label.FromServer(folder), "fuzz")
		if err != nil {
			t.Fatalf("listing %q: %v", folder, err)
		}
		summaries, err := client.GetMessageSummariesBatch(ids)
		if err != nil {
			t.Fatalf("summarizing %q: %v", folder, err)
		}
		got := make(map[string]bool, len(summaries))
		for _, s := range summaries {
			if s != nil {
				got[s.Subject] = true
			}
		}
		fuzzCompareSubjects(t, folder, got, want[folder])
		cfg := client.Config()
		if cfg == nil || cfg.AccountCache.Path() == "" || len(ids) == 0 {
			continue
		}
		idx, err := folderindex.IDs(cfg.AccountCache, folder)
		if err != nil {
			t.Fatalf("reading folder index for %q: %v", folder, err)
		}
		if len(idx) != len(ids) {
			t.Errorf("folder index for %q holds %d ids, listing returned %d", folder, len(idx), len(ids))
		}
	}
}

func fuzzCompareSubjects(t *testing.T, where string, got, want map[string]bool) {
	t.Helper()
	var missing, ghost []string
	for subject := range want {
		if !got[subject] {
			missing = append(missing, subject)
		}
	}
	for subject := range got {
		if !want[subject] {
			ghost = append(ghost, subject)
		}
	}
	if len(missing) == 0 && len(ghost) == 0 {
		return
	}
	sort.Strings(missing)
	sort.Strings(ghost)
	t.Errorf("%s: missing=%q ghost=%q", where, missing, ghost)
}

type adversarialMsg struct {
	subject string
	raw     []byte
}

func runLiveFuzzMessages(t *testing.T, client mailclient.MailClient, folder string, seed uint64, count int, pace time.Duration) {
	t.Helper()
	runID := fmt.Sprintf("%d-%d", seed, time.Now().UnixNano()%1000000)
	tag := fmt.Sprintf("[feral-test %s]", runID)
	msgs := generateAdversarialMessages(seed, runID, count)
	for i, msg := range msgs {
		if _, err := client.UploadRawEmail(msg.raw, label.FromServer(folder)); err != nil {
			t.Fatalf("uploading adversarial message %d: %v", i, err)
		}
		if pace > 0 {
			time.Sleep(pace)
		}
	}

	ids, err := client.FetchAndDownloadEmails(label.FromServer(folder), "fuzzmsg")
	if err != nil {
		t.Fatalf("listing %q: %v", folder, err)
	}
	if len(ids) != len(msgs) {
		t.Fatalf("folder %q holds %d ids, uploaded %d messages", folder, len(ids), len(msgs))
	}
	summaries, err := client.GetMessageSummariesBatch(ids)
	if err != nil {
		t.Fatalf("summarizing %q: %v", folder, err)
	}
	for i, summary := range summaries {
		if summary == nil {
			t.Fatalf("summary %d for %q is nil", i, folder)
		}
		if !strings.HasPrefix(summary.Subject, tag) {
			t.Errorf("message %d subject %q lacks tag %q", i, summary.Subject, tag)
		}
		raw, err := client.GetRawMessage(summary.ID)
		if err != nil {
			t.Fatalf("fetching raw message %q: %v", summary.ID, err)
		}
		verifyDownloadedMessage(t, raw, summary)
	}
}

func generateAdversarialMessages(seed uint64, runID string, count int) []adversarialMsg {
	out := make([]adversarialMsg, 0, count)
	for i := 0; i < count; i++ {
		tag := fmt.Sprintf("[feral-test %s] Fuzz Msg %d", runID, i)
		switch i % 5 {
		case 0:
			out = append(out, adversarialControlMessage(seed, runID, i, (i/5)%3, tag))
		case 1:
			out = append(out, adversarialBidiMessage(runID, i, tag))
		case 2:
			out = append(out, adversarialMboxTrapMessage(runID, i, tag))
		case 3:
			out = append(out, adversarialAttachmentMessage(runID, i, tag))
		default:
			out = append(out, adversarialHTMLMessage(runID, i, tag))
		}
	}
	return out
}

func fuzzBEncode(s string) string {
	return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}

func adversarialControlMessage(seed uint64, runID string, index, variant int, tag string) adversarialMsg {
	payload := fmt.Sprintf("\x1b[31mRED%d\x1b[0m \x1b]0;fuzz-title\x07 \x01\x02\x7f\u0085\u009b", (seed+uint64(index))%10)
	subject := tag + " raw control " + payload
	from := `"Fuzz ` + payload + `" <fuzz-raw@example.com>`
	if variant == 1 {
		subject = tag + " b-encoded control " + fuzzBEncode(payload)
		from = fuzzBEncode(payload) + " <fuzz-b64@example.com>"
	}
	if variant == 2 {
		outer := fuzzBEncode(fuzzBEncode(payload))
		subject = tag + " twice-encoded control " + outer
		from = outer + " <fuzz-twice@example.com>"
	}
	body := "Plain body with the control payload:\r\n" + payload + "\r\nEnd of control message.\r\n"
	raw := fuzzRawMessage(runID, index, map[string]string{"Subject": subject, "From": from}, body)
	return adversarialMsg{subject: subject, raw: raw}
}

func adversarialBidiMessage(runID string, index int, tag string) adversarialMsg {
	subject := tag + " bidi שלום עולם مرحبا بالعالم Hello 🌍\u202Eevil\u202C"
	body := "Mixed direction line:\r\n" +
		"שלום עולם مرحبا بالعالم Hello World 🌍 🚀\r\n" +
		"English then עברית then العربية then emoji 😀\r\n"
	raw := fuzzRawMessage(runID, index, map[string]string{"Subject": subject}, body)
	return adversarialMsg{subject: subject, raw: raw}
}

func adversarialMboxTrapMessage(runID string, index int, tag string) adversarialMsg {
	subject := tag + " mbox trap and quoted-printable"
	body := "First line.\r\nFrom here a line begins with an unescaped From.\r\n" +
		">From already quoted line.\r\nsoft=\r\nbreak continuation\r\n" +
		"=46rom encoded capital F at line start.\r\n"
	raw := fuzzRawMessage(runID, index, map[string]string{
		"Subject":                   subject,
		"Content-Transfer-Encoding": "quoted-printable",
	}, body)
	return adversarialMsg{subject: subject, raw: raw}
}

func adversarialAttachmentMessage(runID string, index int, tag string) adversarialMsg {
	subject := tag + " hostile attachments"
	content := base64.StdEncoding.EncodeToString([]byte("hostile attachment body\r\n"))
	var b strings.Builder
	b.WriteString("--fuzzmix\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nPlain body for hostile attachments.\r\n")
	parts := []struct {
		contentType string
		disposition string
	}{
		{"text/plain; charset=utf-8", `attachment; filename="../../etc/passwd"`},
		{"text/plain; charset=utf-8", `attachment; filename*=UTF-8''bad%1B%5B31m.txt`},
		{"text/csv; charset=utf-8", `attachment; filename="sub\\name.csv"`},
		{"text/plain; charset=utf-8", `attachment; filename="résumé-日本語-😀.txt"`},
	}
	for _, p := range parts {
		fmt.Fprintf(&b, "--fuzzmix\r\nContent-Type: %s\r\nContent-Disposition: %s\r\n", p.contentType, p.disposition)
		fmt.Fprintf(&b, "Content-Transfer-Encoding: base64\r\n\r\n%s\r\n", content)
	}
	b.WriteString("--fuzzmix--\r\n")
	raw := fuzzRawMessage(runID, index, map[string]string{
		"Subject":      subject,
		"Content-Type": `multipart/mixed; boundary="fuzzmix"`,
	}, b.String())
	return adversarialMsg{subject: subject, raw: raw}
}

func adversarialHTMLMessage(runID string, index int, tag string) adversarialMsg {
	subject := tag + " hostile html"
	var b strings.Builder
	b.WriteString("--fuzza\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nPlain alternative body.\r\n")
	b.WriteString("--fuzza\r\nContent-Type: text/html; charset=utf-8\r\n\r\n")
	b.WriteString(`<!doctype html><html><head><meta http-equiv="refresh" content="0;url=https://evil.example/"></head><body>` +
		`<script>alert(1)</script>` +
		`<svg><style><meta http-equiv="refresh" content="0;url=https://evil.example/"></style></svg>` +
		`<img src="https://evil.example/px.gif"><p>Hostile HTML body.</p></body></html>`)
	b.WriteString("\r\n--fuzza--\r\n")
	raw := fuzzRawMessage(runID, index, map[string]string{
		"Subject":      subject,
		"Content-Type": `multipart/alternative; boundary="fuzza"`,
	}, b.String())
	return adversarialMsg{subject: subject, raw: raw}
}

func fuzzRawMessage(runID string, index int, overrides map[string]string, body string) []byte {
	when := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC).AddDate(0, 0, index)
	headers := map[string]string{
		"From":         fmt.Sprintf("Fuzz Sender %d <fuzz-%d@example.com>", index, index),
		"To":           "fuzz-target@example.com",
		"Subject":      fmt.Sprintf("[feral-test %s] Fuzz Message %d", runID, index),
		"Date":         when.Format(time.RFC1123Z),
		"Message-ID":   fmt.Sprintf("<fuzz-%s-%d@example.com>", runID, index),
		"MIME-Version": "1.0",
		"Content-Type": `text/plain; charset="utf-8"`,
	}
	for k, v := range overrides {
		headers[k] = v
	}
	order := []string{"From", "To", "Subject", "Date", "Message-ID", "MIME-Version", "Content-Type", "Content-Transfer-Encoding"}
	var b strings.Builder
	written := make(map[string]bool, len(headers))
	for _, k := range order {
		if v, ok := headers[k]; ok {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
			written[k] = true
		}
	}
	var extra []string
	for k := range headers {
		if !written[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		fmt.Fprintf(&b, "%s: %s\r\n", k, headers[k])
	}
	b.WriteString("\r\n")
	b.WriteString(body)
	return []byte(b.String())
}

func verifyDownloadedMessage(t *testing.T, raw []byte, summary *email.Email) {
	t.Helper()
	if parsed := email.ParseReader(bytes.NewReader(raw), summary.ID, ""); parsed == nil {
		t.Fatalf("ParseReader returned nil for %q", summary.ID)
	}
	fuzzAssertDisplaySafe(t, "summary.Subject", summary.Subject)
	fuzzAssertDisplaySafe(t, "summary.FromRaw", summary.FromRaw)
	plain, htmlPart, err := email.ExtractAlternativeBodyParts(raw)
	if err != nil {
		t.Errorf("ExtractAlternativeBodyParts(%q): %v", summary.ID, err)
		return
	}
	if plain != "" {
		fuzzAssertDisplaySafe(t, "plain body", plain)
	}
	fuzzAssertHTMLSafe(t, summary.ID, htmlPart)
	atts, err := email.ExtractAttachments(raw)
	if err != nil {
		t.Errorf("ExtractAttachments(%q): %v", summary.ID, err)
		return
	}
	for _, att := range atts {
		clean := email.SanitizeFilename(att.Filename)
		if bad := fuzzFilenameHazard(clean); bad != "" {
			t.Errorf("attachment %q from %q sanitizes to %q with %s", att.Filename, summary.ID, clean, bad)
		}
	}
}

func fuzzAssertHTMLSafe(t *testing.T, id email.ID, htmlPart string) {
	t.Helper()
	if htmlPart == "" {
		return
	}
	safe := email.ForBrowser(htmlPart)
	if !strings.Contains(safe, "Content-Security-Policy") {
		t.Errorf("browser HTML for %q lacks Content-Security-Policy", id)
	}
	if fuzzHasRefresh(t, safe) {
		t.Errorf("a meta refresh survives ForBrowser for %q", id)
	}
}

func fuzzAssertDisplaySafe(t *testing.T, what, s string) {
	t.Helper()
	cleaned := email.WrapText(email.BidiDisplay(email.StripEscapeSequences(s)), 72)
	if bad := fuzzTerminalHazard(cleaned); bad != "" {
		t.Errorf("%s keeps terminal hazard %s after cleaning: %q", what, bad, cleaned)
	}
}

func fuzzTerminalHazard(s string) string {
	for _, r := range s {
		if r == 0x1b || r == 0x7f || (r < 0x20 && r != '\n' && r != '\t') || (r >= 0x80 && r <= 0x9f) {
			return fmt.Sprintf("U+%04X", r)
		}
	}
	return ""
}

func fuzzFilenameHazard(name string) string {
	if strings.Contains(name, "/") {
		return "a slash"
	}
	if strings.Contains(name, "\\") {
		return "a backslash"
	}
	if strings.Contains(name, "..") {
		return "a dot-dot"
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return fmt.Sprintf("control U+%04X", r)
		}
	}
	return ""
}

func fuzzHasRefresh(t *testing.T, page string) bool {
	t.Helper()
	for _, scripting := range []bool{true, false} {
		root, err := html.ParseWithOptions(strings.NewReader(page), html.ParseOptionEnableScripting(scripting))
		if err != nil {
			t.Fatalf("parsing sanitized html: %v", err)
		}
		for n := range root.Descendants() {
			for _, a := range n.Attr {
				if n.Data == "meta" && a.Key == "http-equiv" && strings.EqualFold(strings.TrimSpace(a.Val), "refresh") {
					return true
				}
			}
		}
	}
	return false
}
