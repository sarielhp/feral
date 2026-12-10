package related

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

var testNow = time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)

type fakeReader struct{ msgs []CachedMessage }

func (f fakeReader) CachedMessages(ctx context.Context) ([]CachedMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return f.msgs, nil
}

func cached(id, folder, from string, date time.Time) CachedMessage {
	return CachedMessage{
		Email:  email.Email{ID: email.ID(id), FromRaw: from, EmailDate: date},
		Folder: folder,
	}
}

func withHeaders(m CachedMessage, messageID, refs, inReplyTo string) CachedMessage {
	m.Email.MessageID = email.HeaderID(messageID)
	m.Email.References = refs
	m.Email.InReplyTo = inReplyTo
	return m
}

func idsOf(msgs []CachedMessage) []email.ID {
	out := make([]email.ID, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.Email.ID)
	}
	slices.Sort(out)
	return out
}

func wantIDs(t *testing.T, got []email.ID, want ...string) {
	t.Helper()
	w := make([]email.ID, 0, len(want))
	for _, s := range want {
		w = append(w, email.ID(s))
	}
	slices.Sort(w)
	got = slices.Clone(got)
	slices.Sort(got)
	if !slices.Equal(got, w) {
		t.Errorf("IDs = %v, want %v", got, w)
	}
}

// chainMsgs is A <- B <- C, where C's References names only B: the
// truncated-References case the closure exists for.
func chainMsgs() []CachedMessage {
	d := testNow.Add(-72 * time.Hour)
	a := withHeaders(cached("a", "INBOX", "Alice <alice@example.com>", d), "<a@x>", "", "")
	b := withHeaders(cached("b", "INBOX", "Bob <bob@example.com>", d.Add(time.Hour)), "<b@x>", "<a@x>", "<a@x>")
	c := withHeaders(cached("c", "Sent", "Me <me@example.com>", d.Add(2*time.Hour)), "<c@x>", "<b@x>", "<b@x>")
	return []CachedMessage{a, b, c}
}

func TestThreadClosureFixpoint(t *testing.T) {
	msgs := chainMsgs()
	for _, seedIdx := range []int{0, 1, 2} {
		seed := msgs[seedIdx].Email
		got := ThreadClosure(&seed, msgs)
		wantIDs(t, idsOf(got), "a", "b", "c")
	}

	// Through Conversation the view is date-ascending, seed included.
	seed := msgs[2].Email
	res, err := Conversation(context.Background(), fakeReader{msgs}, &seed, Options{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback {
		t.Error("a three-message thread must not fall back")
	}
	if !slices.Equal(res.IDs, []email.ID{"a", "b", "c"}) {
		t.Errorf("IDs = %v, want oldest first [a b c]", res.IDs)
	}
	if res.Name != "thread: (no subject)" {
		t.Errorf("Name = %q, want thread name from the empty subject", res.Name)
	}
	if res.FolderMap["c"] != "Sent" {
		t.Errorf("FolderMap[c] = %q, want Sent", res.FolderMap["c"])
	}
}

func TestThreadClosureCycle(t *testing.T) {
	d := testNow.Add(-time.Hour)
	a := withHeaders(cached("a", "INBOX", "Alice <alice@example.com>", d), "<a@x>", "<b@x>", "")
	b := withHeaders(cached("b", "INBOX", "Bob <bob@example.com>", d.Add(time.Minute)), "<b@x>", "<a@x>", "")
	msgs := []CachedMessage{a, b}
	seed := a.Email
	wantIDs(t, idsOf(ThreadClosure(&seed, msgs)), "a", "b")
}

func TestThreadClosureUnrelatedThreadsStayApart(t *testing.T) {
	msgs := chainMsgs()
	d := testNow.Add(-time.Hour)
	x := withHeaders(cached("x", "INBOX", "Xu <xu@example.com>", d), "<x@x>", "", "")
	y := withHeaders(cached("y", "INBOX", "Yan <yan@example.com>", d.Add(time.Minute)), "<y@x>", "<x@x>", "")
	all := append(slices.Clone(msgs), x, y)
	seed := msgs[0].Email
	wantIDs(t, idsOf(ThreadClosure(&seed, all)), "a", "b", "c")
	seedX := x.Email
	wantIDs(t, idsOf(ThreadClosure(&seedX, all)), "x", "y")
}

func TestConversationSeedWithoutMessageIDFallsBack(t *testing.T) {
	seedMsg := cached("seed", "INBOX", "Alice <alice@example.com>", testNow.Add(-time.Hour))
	other := cached("other", "INBOX", "alice@example.com", testNow.Add(-2*time.Hour))
	msgs := []CachedMessage{seedMsg, other}
	seed := seedMsg.Email
	res, err := Conversation(context.Background(), fakeReader{msgs}, &seed, Options{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback {
		t.Fatal("a seed with no thread IDs has a thread of itself, so the fallback applies")
	}
	wantIDs(t, res.IDs, "seed", "other")
	if want := "No thread -- recent mail from alice@example.com"; res.Name != want {
		t.Errorf("Name = %q, want %q", res.Name, want)
	}
}

func TestConversationFallbackWhenAlone(t *testing.T) {
	own := map[string]bool{"me@example.com": true}
	seedMsg := cached("seed", "INBOX", "Alice <ALICE@Example.COM>", testNow.Add(-3*time.Hour))
	fromAlice := cached("from-alice", "Archive", "alice@example.com", testNow.Add(-2*time.Hour))

	toAlice := cached("to-alice", "Sent", "Me <me@example.com>", testNow.Add(-time.Hour))
	toAlice.Email.ToRaw = "Alice <alice@example.com>"
	ccAlice := cached("cc-alice", "Sent", "me@example.com", testNow.Add(-50*time.Minute))
	ccAlice.Email.CcRaw = "alice@example.com"
	bccAlice := cached("bcc-alice", "Sent", "me@example.com", testNow.Add(-40*time.Minute))
	bccAlice.Bcc = "Alice <alice@example.com>"

	toOther := cached("to-other", "Sent", "Me <me@example.com>", testNow.Add(-30*time.Minute))
	toOther.Email.ToRaw = "Someone Else <else@example.com>"
	fromOther := cached("from-other", "INBOX", "Bob <bob@example.com>", testNow.Add(-20*time.Minute))
	strangerToAlice := cached("stranger", "INBOX", "Carol <carol@example.com>", testNow.Add(-10*time.Minute))
	strangerToAlice.Email.ToRaw = "alice@example.com"

	msgs := []CachedMessage{seedMsg, fromAlice, toAlice, ccAlice, bccAlice, toOther, fromOther, strangerToAlice}
	seed := seedMsg.Email
	res, err := Conversation(context.Background(), fakeReader{msgs}, &seed,
		Options{Now: testNow, OwnAddresses: own})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback || res.Sender != "alice@example.com" {
		t.Fatalf("Fallback = %v, Sender = %q", res.Fallback, res.Sender)
	}
	wantIDs(t, res.IDs, "seed", "from-alice", "to-alice", "cc-alice", "bcc-alice")
}

func TestMatchesSender(t *testing.T) {
	own := map[string]bool{"me@example.com": true}
	tests := []struct {
		name   string
		m      CachedMessage
		sender string
		want   bool
	}{
		{"from same address, other case", cached("m", "INBOX", "Alice <ALICE@EXAMPLE.COM>", testNow), "alice@example.com", true},
		{"from same address with display name", cached("m", "INBOX", "Alice A. <alice@example.com>", testNow), "ALICE@example.com", true},
		{"from someone else", cached("m", "INBOX", "Bob <bob@example.com>", testNow), "alice@example.com", false},
		{"own mail to the sender", func() CachedMessage {
			m := cached("m", "Sent", "Me <ME@example.com>", testNow)
			m.Email.ToRaw = "Alice <alice@example.com>"
			return m
		}(), "alice@example.com", true},
		{"own mail cc the sender", func() CachedMessage {
			m := cached("m", "Sent", "me@example.com", testNow)
			m.Email.CcRaw = "alice@example.com"
			return m
		}(), "alice@example.com", true},
		{"own mail bcc the sender", func() CachedMessage {
			m := cached("m", "Sent", "me@example.com", testNow)
			m.Bcc = "alice@example.com"
			return m
		}(), "alice@example.com", true},
		{"own mail to someone else", func() CachedMessage {
			m := cached("m", "Sent", "Me <me@example.com>", testNow)
			m.Email.ToRaw = "else@example.com"
			return m
		}(), "alice@example.com", false},
		{"a stranger mail to the sender is not the conversation", func() CachedMessage {
			m := cached("m", "INBOX", "Carol <carol@example.com>", testNow)
			m.Email.ToRaw = "alice@example.com"
			return m
		}(), "alice@example.com", false},
		{"no sender matches nothing", cached("m", "INBOX", "alice@example.com", testNow), "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchesSender(tc.m, tc.sender, own); got != tc.want {
				t.Errorf("MatchesSender = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFallbackWindowBoundary(t *testing.T) {
	seedMsg := cached("seed", "INBOX", "Alice <alice@example.com>", testNow.Add(-40*24*time.Hour))
	atBoundary := cached("at-boundary", "INBOX", "alice@example.com", testNow.Add(-30*24*time.Hour))
	pastBoundary := cached("past", "INBOX", "alice@example.com", testNow.Add(-30*24*time.Hour-time.Second))
	msgs := []CachedMessage{seedMsg, atBoundary, pastBoundary}
	seed := seedMsg.Email
	res, err := Conversation(context.Background(), fakeReader{msgs}, &seed, Options{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	// Exactly 30 days is inside; a second older is not. The seed is
	// included even though it is older than the window.
	wantIDs(t, res.IDs, "seed", "at-boundary")

	// FromSender takes its window from since, not from Now.
	res, err = FromSender(context.Background(), fakeReader{msgs}, "alice@example.com",
		testNow.Add(-time.Hour), Options{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, res.IDs)
}

func TestCapKeepsNewest(t *testing.T) {
	msgs := make([]CachedMessage, 0, 205)
	for i := range 205 {
		date := testNow.Add(-time.Duration(205-i) * time.Hour)
		msgs = append(msgs, cached(fmt.Sprintf("m%03d", i), "INBOX", "alice@example.com", date))
	}
	seed := msgs[0].Email
	res, err := Conversation(context.Background(), fakeReader{msgs}, &seed, Options{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || res.Total != 205 || len(res.IDs) != MaxMessages {
		t.Fatalf("Truncated = %v, Total = %d, kept = %d", res.Truncated, res.Total, len(res.IDs))
	}
	if res.IDs[0] != "m005" || res.IDs[len(res.IDs)-1] != "m204" {
		t.Errorf("kept %s..%s, want the newest 200 m005..m204", res.IDs[0], res.IDs[len(res.IDs)-1])
	}
	if !strings.Contains(res.Description, "cut") || !strings.Contains(res.Description, "200") {
		t.Errorf("Description = %q, want it to say the view was cut to 200", res.Description)
	}
}

func TestMessageInTwoFoldersListedOnce(t *testing.T) {
	msgs := chainMsgs()
	dup := msgs[1]
	dup.Folder = "Archive"
	all := append(slices.Clone(msgs), dup)
	seed := msgs[2].Email
	res, err := Conversation(context.Background(), fakeReader{all}, &seed, Options{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, res.IDs, "a", "b", "c")
	if len(res.IDs) != 3 {
		t.Errorf("IDs = %v, want the duplicated message once", res.IDs)
	}
}

func TestSeedNotInCacheIsIncluded(t *testing.T) {
	seedMsg := withHeaders(cached("seed", "", "Alice <alice@example.com>", testNow.Add(-time.Hour)), "<seed@x>", "", "")
	seedMsg.Folder = "INBOX"
	other := cached("other", "INBOX", "Bob <bob@example.com>", testNow.Add(-2*time.Hour))
	seed := seedMsg.Email
	res, err := Conversation(context.Background(), fakeReader{[]CachedMessage{other}}, &seed, Options{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, res.IDs, "seed")
}

func TestConversationCancelledContext(t *testing.T) {
	seedMsg := cached("seed", "INBOX", "alice@example.com", testNow)
	seed := seedMsg.Email
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Conversation(ctx, fakeReader{[]CachedMessage{seedMsg}}, &seed, Options{Now: testNow}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestCacheReaderOverDisk(t *testing.T) {
	acc := cachedir.At(t.TempDir())
	rdate := func(d time.Time) string { return d.Format(time.RFC1123Z) }
	raws := map[email.ID]string{
		"m1": "Message-ID: <a@x>\r\nDate: " + rdate(testNow.Add(-72*time.Hour)) + "\r\nFrom: Alice <alice@example.com>\r\nTo: me@example.com\r\nSubject: hi\r\n\r\nbody\r\n",
		"m2": "Message-ID: <b@x>\r\nReferences: <a@x>\r\nDate: " + rdate(testNow.Add(-71*time.Hour)) + "\r\nFrom: Me <me@example.com>\r\nTo: alice@example.com\r\nSubject: Re: hi\r\n\r\nbody\r\n",
		"m3": "Message-ID: <c@x>\r\nDate: " + rdate(testNow.Add(-time.Hour)) + "\r\nFrom: Me <me@example.com>\r\nTo: bob@example.com\r\nBcc: Alice <alice@example.com>\r\nSubject: note\r\n\r\nbody\r\n",
	}
	dates := map[email.ID]time.Time{
		"m1": testNow.Add(-72 * time.Hour),
		"m2": testNow.Add(-71 * time.Hour),
		"m3": testNow.Add(-time.Hour),
	}
	for id, raw := range raws {
		if err := msg.Store(acc, id, []byte(raw), dates[id]); err != nil {
			t.Fatal(err)
		}
	}
	// m1 is indexed under two folders; it is listed once.
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"m1", "m3"}); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acc, "Archive", []email.ID{"m1", "m2"}); err != nil {
		t.Fatal(err)
	}
	labels := `[{"Name":"INBOX","FullName":"INBOX"},{"Name":"Archive","FullName":"Archive"}]`
	if err := os.WriteFile(filepath.Join(acc.Path(), "labels_cache.json"), []byte(labels), 0o600); err != nil {
		t.Fatal(err)
	}

	reader := NewCacheReader(acc)
	msgs, err := reader.CachedMessages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 {
		t.Fatalf("read %d messages, want 3 unique: %+v", len(msgs), msgs)
	}
	byID := make(map[email.ID]CachedMessage, len(msgs))
	for _, m := range msgs {
		byID[m.Email.ID] = m
	}
	if got := byID["m1"].Folder; got != "Archive" {
		t.Errorf("m1 folder = %q, want Archive (first sorted key, server spelling)", got)
	}
	if got := byID["m3"].Bcc; !strings.Contains(got, "alice@example.com") {
		t.Errorf("m3 Bcc = %q, want the alice recipient read from the raw header", got)
	}

	seed := byID["m2"].Email
	res, err := Conversation(context.Background(), reader, &seed, Options{Now: testNow,
		OwnAddresses: map[string]bool{"me@example.com": true}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.IDs, []email.ID{"m1", "m2"}) {
		t.Errorf("thread IDs = %v, want [m1 m2]", res.IDs)
	}
	if res.FolderMap["m2"] != "Archive" {
		t.Errorf("FolderMap[m2] = %q, want Archive", res.FolderMap["m2"])
	}
}
