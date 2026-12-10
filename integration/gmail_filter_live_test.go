package integration

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sarielhp/feral/label"
)

// The Gmail upload filter probe needs one filter on the test account, made by
// hand in Gmail's settings: messages from filterProbeSender get the label
// filterProbeLabel (and, optionally, Skip the Inbox). Nothing here creates or
// changes a filter.
const (
	filterProbeSender = "filtertest@example.com"
	filterProbeLabel  = "FilterTest"
)

// lockedBuffer is a bytes.Buffer safe to hand to a slog handler.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureSlog sends slog to a buffer for the rest of the test.
func captureSlog(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// TestMutationGmailUploadNotRefiledByFilter answers what the upload's filter
// correction (backend/gmail undoFilterSorting) assumes: whether a Gmail filter
// acts on a message inserted through the API, and whether it has acted by the
// time the upload reads the labels back. The upload logs the labels twice --
// in the insert response and on the read-back -- and this test prints both.
// It then waits, because a filter that runs after the read-back would re-file
// the message once the correction has already looked, and checks that the
// message is in the folder it was uploaded to and not under the filter's
// label.
func TestMutationGmailUploadNotRefiledByFilter(t *testing.T) {
	client, acc := mutationClientAccount(t)
	if !strings.EqualFold(acc.Type, "gmail") {
		t.Skipf("account %q is %s; the filter probe is for Gmail", acc.Name, acc.Type)
	}
	labels, err := client.GetMatchingLabels(filterProbeLabel)
	if err != nil {
		t.Fatalf("listing labels: %v", err)
	}
	if !containsFold(labels, filterProbeLabel) {
		t.Skipf("no %q label: add a Gmail filter on %s (from %s -> apply label %s) first",
			filterProbeLabel, acc.Name, filterProbeSender, filterProbeLabel)
	}

	folder := runFolder("filterprobe")
	if err := client.EnsureLabelExists(label.FromServer(folder)); err != nil {
		t.Fatalf("creating folder %q: %v", folder, err)
	}
	cleanupFolders(t, client, folder)

	logs := captureSlog(t)
	run := time.Now().UnixNano()
	subject := fmt.Sprintf("feral filter probe %d", run)
	raw := fmt.Sprintf("From: Filter Probe <%s>\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\n"+
		"Message-ID: <filterprobe.%d@feral.example>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"+
		"A message a Gmail filter on the test account matches.\r\n",
		filterProbeSender, acc.Username, subject, time.Now().Format(time.RFC1123Z), run)
	if _, err := client.UploadRawEmail([]byte(raw), label.FromServer(folder)); err != nil {
		t.Fatalf("uploading to %q: %v", folder, err)
	}
	for line := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
		if strings.Contains(line, "gmail upload") {
			t.Log(line)
		}
	}

	// A filter that runs after the read-back would show up here.
	time.Sleep(20 * time.Second)
	if !subjectsIn(t, client, folder)[subject] {
		t.Errorf("the probe is not in %q, where it was uploaded", folder)
	}
	if subjectsIn(t, client, filterProbeLabel)[subject] {
		t.Errorf("the probe carries %q 20s after the upload: the filter re-filed it after the correction looked", filterProbeLabel)
	}
}

func containsFold(list []string, want string) bool {
	for _, s := range list {
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}
