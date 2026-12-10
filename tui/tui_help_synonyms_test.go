package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/terminal"
)

// Synonyms in the help search (tui_help_synonyms.go): a word the person
// types ("trash") finds the action by the word in its own text ("delete").

func synonymActionHits(hits []helpEntry, action string) []int {
	var out []int
	for i, h := range hits {
		if h.action == action {
			out = append(out, i)
		}
	}
	return out
}

func lastDirectHit(hits []helpEntry, word string) int {
	last := -1
	for i, h := range hits {
		if tokenTier(h.primaryTokens(), word) < 4 {
			last = i
		}
	}
	return last
}

func TestHelpSynonyms_TrashFindsDeleteAfterDirectTrash(t *testing.T) {
	hits := searchHelpEntries(helpModel(t).helpEntries(), "trash")
	deletes := synonymActionHits(hits, "delete")
	if len(deletes) == 0 {
		t.Fatalf("trash: no delete hit in %d hits", len(hits))
	}
	if direct := lastDirectHit(hits, "trash"); direct < 0 || direct >= deletes[0] {
		t.Errorf("trash: direct hit at %d, first delete at %d, want every direct trash hit before delete", direct, deletes[0])
	}
	for _, i := range deletes {
		if hits[i].synonym != "trash" {
			t.Errorf("trash: delete hit %d carries synonym %q, want trash", i, hits[i].synonym)
		}
	}
}

func TestHelpSynonyms_PrefixNeedsFourLetters(t *testing.T) {
	entries := helpModel(t).helpEntries()
	hits := searchHelpEntries(entries, "postpo")
	snoozes := synonymActionHits(hits, "snooze")
	if len(snoozes) == 0 {
		t.Fatal("postpo: no snooze hit")
	}
	if hits[snoozes[0]].synonym != "postpo" {
		t.Errorf("postpo: snooze hit carries synonym %q, want postpo", hits[snoozes[0]].synonym)
	}
	if got := synonymActionHits(searchHelpEntries(entries, "pos"), "snooze"); len(got) != 0 {
		t.Errorf("pos: snooze hits at %v, want none -- a prefix under four letters does not expand", got)
	}
}

func TestHelpSynonyms_DirectHitsRankBeforeSynonyms(t *testing.T) {
	hits := searchHelpEntries(helpModel(t).helpEntries(), "later")
	snoozes := synonymActionHits(hits, "snooze")
	if len(snoozes) == 0 {
		t.Fatal("later: no snooze hit")
	}
	if direct := lastDirectHit(hits, "later"); direct < 0 || direct >= snoozes[0] {
		t.Errorf("later: direct hit at %d, first snooze at %d, want direct hits ranked first", direct, snoozes[0])
	}
	if hits[0].synonym != "" {
		t.Errorf("later: first hit matched by synonym %q, want a direct hit first", hits[0].synonym)
	}
}

func TestHelpSynonyms_MixedDirectAndSynonymWords(t *testing.T) {
	hits := searchHelpEntries(helpModel(t).helpEntries(), "trash message")
	deletes := synonymActionHits(hits, "delete")
	if len(deletes) == 0 {
		t.Fatal("trash message: no delete hit")
	}
	if hits[deletes[0]].synonym != "trash" {
		t.Errorf("trash message: delete hit carries synonym %q, want trash (message matched directly)", hits[deletes[0]].synonym)
	}
	if got := synonymActionHits(hits, "undo"); len(got) != 0 {
		t.Errorf("trash message: undo hits at %v, want none -- it has no delete for trash to reach", got)
	}
}

func TestHelpSynonyms_EveryTargetAppearsInSomeEntry(t *testing.T) {
	tokens := map[string]bool{}
	for _, e := range helpModel(t).helpEntries() {
		for _, tok := range e.primaryTokens() {
			tokens[tok] = true
		}
	}
	for key, targets := range helpSynonyms {
		if key != strings.ToLower(key) {
			t.Errorf("synonym key %q is not lower-case, and queries are looked up lower-case", key)
		}
		if len(targets) == 0 {
			t.Errorf("synonym %q: no targets", key)
		}
		for _, target := range targets {
			if !tokens[target] {
				t.Errorf("synonym %q -> %q: target appears in no entry's primary tokens", key, target)
			}
		}
	}
}

func TestHelpSynonyms_MarkerShownAndRowFitsAt60(t *testing.T) {
	m := helpModel(t)
	m.width, m.height = 60, 30
	press(m, "?")
	if strings.Contains(stripANSI(m.View()), "(≈ ") {
		t.Fatal("browsed help shows a synonym marker; markers belong to search results only")
	}
	press(m, "/")
	typeText(m, "trash")
	view := m.View()
	if !strings.Contains(stripANSI(view), "(≈ trash)") {
		t.Fatalf("synonym-only row lacks its (≈ trash) marker:\n%s", stripANSI(view))
	}
	for _, line := range strings.Split(stripANSI(view), "\n") {
		if strings.Contains(line, "(≈ trash)") && terminal.Cells(line) > 60 {
			t.Errorf("marker line is %d cells at width 60: %q", terminal.Cells(line), line)
		}
	}
	helpLinesFitWidth(t, "synonym search", 60, 30, strings.Split(view, "\n"))
}
