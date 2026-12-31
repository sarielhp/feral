package email

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/sarielhp/feral/testenv"
)

// splitMboxEntries splits an mbox file into messages, dropping each From_
// envelope and unescaping leading >From_ lines.
func splitMboxEntries(data []byte) [][]byte {
	var entries [][]byte
	var cur strings.Builder
	inEntry := false
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if strings.HasPrefix(line, "From ") {
			if inEntry && cur.Len() > 0 {
				entries = append(entries, []byte(cur.String()))
			}
			cur.Reset()
			inEntry = true
			continue
		}
		if !inEntry {
			continue
		}
		cur.WriteString(unescapeMboxLine(line))
	}
	if inEntry && cur.Len() > 0 {
		entries = append(entries, []byte(cur.String()))
	}
	return entries
}

// unescapeMboxLine removes one mboxrd quoting > from a From_ line.
func unescapeMboxLine(line string) string {
	trimmed := strings.TrimLeft(line, ">")
	if len(trimmed) < len(line) && strings.HasPrefix(trimmed, "From ") {
		return line[1:]
	}
	return line
}

func assertNoTerminalHazards(t *testing.T, name, field, text string) {
	t.Helper()
	for _, r := range text {
		if r == '\n' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			t.Errorf("%s: %s holds terminal hazard %U in %q", name, field, r, text)
			return
		}
	}
}

func checkDisplayText(t *testing.T, name, field, text string) {
	t.Helper()
	sanitized := StripEscapeSequences(text)
	displayed := BidiDisplay(sanitized)
	wrapped := WrapText(displayed, 80)
	assertNoTerminalHazards(t, name, field, wrapped)
}

func checkAttachmentName(t *testing.T, name, original string) {
	t.Helper()
	safe := SanitizeFilename(original)
	if strings.ContainsAny(safe, "/\\") || strings.Contains(safe, "..") {
		t.Errorf("%s: attachment name %q sanitized to %q still holds path text", name, original, safe)
	}
	for _, r := range safe {
		if unicode.IsControl(r) || isExplicitBidiControl(r) {
			t.Errorf("%s: attachment name %q sanitized to %q holds control %U", name, original, safe, r)
			break
		}
	}
}

func replayCorpusMessage(t *testing.T, name string, raw []byte) (*Email, time.Duration) {
	t.Helper()
	start := time.Now()
	em := ParseReader(bytes.NewReader(raw), ID(name), "")
	if em == nil {
		t.Fatalf("%s: ParseReader returned nil", name)
		return nil, time.Since(start)
	}
	checkDisplayText(t, name, "Subject", em.Subject)
	checkDisplayText(t, name, "FromRaw", em.FromRaw)
	plain, htmlPart, bodyErr := ExtractAlternativeBodyParts(raw)
	if bodyErr == nil && plain != "" {
		checkDisplayText(t, name, "plain body", plain)
	}
	if htmlPart != "" {
		page := ForBrowser(htmlPart)
		if !strings.Contains(page, "Content-Security-Policy") {
			t.Errorf("%s: ForBrowser output has no Content-Security-Policy", name)
		}
		if hasRefresh(t, page) {
			t.Errorf("%s: ForBrowser left a meta refresh", name)
		}
	}
	attachments, attErr := ExtractAttachments(raw)
	if attErr == nil {
		for _, att := range attachments {
			checkAttachmentName(t, name, att.Filename)
		}
	}
	return em, time.Since(start)
}

func assertThreadTreeCovers(t *testing.T, emails []Email) {
	t.Helper()
	roots := BuildThreadTree(emails)
	seen := make(map[*Email]int, len(emails))
	stack := append([]*ThreadNode{}, roots...)
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		seen[node.Email]++
		if seen[node.Email] > 1 {
			t.Fatalf("thread tree visits a message more than once")
		}
		for _, child := range node.Children {
			if child.Parent != node {
				t.Fatalf("thread child's Parent is not the node that lists it")
			}
			stack = append(stack, child)
		}
	}
	for i := range emails {
		if seen[&emails[i]] != 1 {
			t.Errorf("message %d appears %d time(s) in the thread tree, want 1", i, seen[&emails[i]])
		}
	}
}

func TestCorpusReplay_FixturesMbox(t *testing.T) {
	data, readErr := os.ReadFile("../testdata/fixtures.mbox")
	if readErr != nil {
		t.Fatal(readErr)
	}
	entries := splitMboxEntries(data)
	if len(entries) == 0 {
		t.Fatal("fixtures.mbox held no entries")
	}
	emails := make([]Email, 0, len(entries))
	for i, entry := range entries {
		em, _ := replayCorpusMessage(t, fmt.Sprintf("fixtures.mbox[%d]", i), entry)
		emails = append(emails, *em)
	}
	assertThreadTreeCovers(t, emails)
}

func TestCorpusReplay_Dir(t *testing.T) {
	if testenv.Getenv(t, "FERAL_REPLAY_CORPUS") != "1" {
		t.Skip("set FERAL_REPLAY_CORPUS=1 to replay the local corpus")
	}
	dir := testenv.Getenv(t, "FERAL_CORPUS_DIR")
	if dir == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			t.Fatal(homeErr)
		}
		dir = filepath.Join(home, ".cache", "mail_cli_testing", "enron", "corpus")
	}
	limit := 2000
	if text := testenv.Getenv(t, "FERAL_REPLAY_LIMIT"); text != "" {
		n, parseErr := strconv.Atoi(text)
		if parseErr != nil || n < 0 {
			t.Fatalf("FERAL_REPLAY_LIMIT=%q is not a non-negative integer", text)
		}
		limit = n
	}
	start := time.Now()
	emails := []Email{}
	count := 0
	var slowest time.Duration
	slowestName := ""
	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, entryErr error) error {
		if entryErr != nil {
			return entryErr
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		raw, readErr := os.ReadFile(p)
		if readErr != nil {
			return readErr
		}
		em, dur := replayCorpusMessage(t, p, raw)
		emails = append(emails, *em)
		count++
		if dur > slowest {
			slowest = dur
			slowestName = p
		}
		if limit > 0 && count >= limit {
			return fs.SkipAll
		}
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	elapsed := time.Since(start)
	assertThreadTreeCovers(t, emails)
	t.Logf("replayed %d message(s) from %s in %s; slowest: %s (%s)", count, dir, elapsed, slowestName, slowest)
}
