package runner

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailops"
)

// roundTripLines are body lines an mbox writer must get past its reader:
// every depth of From quoting, near misses, an empty line, a long one.
var roundTripLines = []string{
	"From here", ">From there", ">>From further", "From", "From:", "", "text",
	" From indented", "From\ttab", "Fromage", ">", ">>", strings.Repeat("x", 9000),
}

// roundTripMessage is message i: headers, then a random body, with CRLF or
// LF endings and a final newline or none.
func roundTripMessage(rng *rand.Rand, i int) string {
	lines := []string{"From: s" + fmt.Sprint(i) + "@example.com", fmt.Sprintf("Subject: m%d", i),
		fmt.Sprintf("Message-ID: <m%d@example.com>", i), ""}
	for range rng.IntN(12) {
		lines = append(lines, roundTripLines[rng.IntN(len(roundTripLines))])
	}
	eol := "\n"
	if rng.IntN(3) == 0 {
		eol = "\r\n"
	}
	raw := strings.Join(lines, eol)
	if rng.IntN(4) != 0 {
		raw += eol
	}
	return raw
}

// roundTripExpected is what feral reads back from an mbox it wrote raw into:
// the same text with LF line endings -- the writer writes Unix mbox -- and a
// final newline, plus the blank line that separates entries, which the
// reader keeps as the message's last line. Anything else is a loss.
func roundTripExpected(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return s + "\n"
}

// TestMbox_WhatFeralWritesItReadsBack: messages appended by
// AppendMboxEntries -- what `mbox save` and `export` use -- in several
// appends, then opened as an mbox, come back one for one, in order, with
// every From line as it was. The writer quotes any >*From line by one more
// '>' and the reader strips one; a slip on either side splits a message in
// two or alters its text.
func TestMbox_WhatFeralWritesItReadsBack(t *testing.T) {
	for seed := range uint64(20) {
		rng := rand.New(rand.NewPCG(seed, 7))
		dir := t.TempDir()
		box := filepath.Join(dir, "saved.mbox")
		var want []string
		for batch := range 1 + rng.IntN(3) {
			var raws [][]byte
			for range 1 + rng.IntN(5) {
				raw := roundTripMessage(rng, len(want))
				want = append(want, roundTripExpected(raw))
				raws = append(raws, []byte(raw))
			}
			if _, err := AppendMboxEntries(box, raws); err != nil {
				t.Fatalf("seed %d, append %d: %v", seed, batch, err)
			}
		}
		got := readMboxBack(t, dir, box)
		if len(got) != len(want) {
			t.Fatalf("seed %d: wrote %d messages, read %d back", seed, len(want), len(got))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("seed %d, message %d:\n got %q\nwant %q", seed, i, got[i], want[i])
			}
		}
	}
}

// readMboxBack opens box as `mbox view` does and returns its messages as the
// cache holds them, in file order.
func readMboxBack(t *testing.T, dir, box string) []string {
	t.Helper()
	acct := cachedir.At(filepath.Join(dir, "view"))
	cfg := &cfg_g.Config{AccountCache: acct, Accounts: []cfg_acc.AccountConfig{{Name: "mbox", Type: "mbox"}}}
	client, err := mailops.OpenMbox(cfg, box, acct)
	if err != nil {
		t.Fatal(err)
	}
	if _, fetchErr := client.FetchAndDownloadEmails(label.FromServer("INBOX"), ""); fetchErr != nil {
		t.Fatal(fetchErr)
	}
	ids, err := folderindex.IDs(acct, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		raw, err := msg.Read(acct, id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		out = append(out, string(raw))
	}
	return out
}
