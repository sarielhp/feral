package email

import (
	"strings"
	"testing"
)

func TestHeaderIDSameAndFolded(t *testing.T) {
	a, b := HeaderID("<Abc@Example.com>"), HeaderID("<abc@example.com>")
	if !a.Same(b) || a.Folded() != b.Folded() {
		t.Errorf("%q and %q should match ignoring case", a, b)
	}
	if a.Same("<other@example.com>") {
		t.Error("different identifiers matched")
	}
}

func TestExtractMessageIDsReturnsHeaderIDs(t *testing.T) {
	got := extractMessageIDs("<a@x> junk <b@y>")
	if len(got) != 2 || got[0] != "<a@x>" || got[1] != "<b@y>" {
		t.Errorf("extractMessageIDs = %q", got)
	}
}

func TestParseShortIDAndIDMatches(t *testing.T) {
	if s, ok := ParseShortID(" 1234abcd "); !ok || s != "1234ABCD" {
		t.Errorf("ParseShortID = %q, %v", s, ok)
	}
	for _, bad := range []string{"1234abc", "1234abcde", "1234abcz", "19f3a8216d52dfc6"} {
		if _, ok := ParseShortID(bad); ok {
			t.Errorf("ParseShortID(%q) accepted", bad)
		}
	}
	id := ID("19f3a8216d52dfc6")
	if !IDMatches(id, "19F3A8216D52DFC6") || !IDMatches(id, strings.ToLower(string(ComputeShortID(id)))) {
		t.Error("IDMatches must accept the full ID and the short ID in any case")
	}
	if IDMatches(id, "19f3a821") {
		t.Error("a prefix is not a short ID")
	}
}
