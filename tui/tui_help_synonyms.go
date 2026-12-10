package tui

import (
	"slices"
	"strings"
	"unicode"
)

// Synonyms for the help search (tui_help_index.go): a word a person might
// type ("trash") mapped to words that appear in the entries' own text
// ("delete"), so the search finds an action by the word the person has for
// it. Every target is a word in some entry's primary tokens -- a test
// (tui_help_synonyms_test.go) iterates this table and holds each target to
// that, so a synonym here always leads somewhere real. The targets are
// adjusted to the words actually present: "file"/"put" also target
// "folder" because the save-to-a-folder entry's words are save/folder,
// with no "move" in it.
//
// Keys whose word already finds its entries directly have no row: "star"
// is in the flag entry's description, "attach"/"attachment" prefix-match
// the attachments entries, "mail" is a substring of "email" in the compose
// entries, and "undo", "quit" and "unsubscribe" are the entries' own words.
// A phrase a person might type is decomposed word by word, which is how the
// search matches it: "send on" keeps "send" (forward), "new message" keeps
// the direct "new" in the compose entry plus "message" below, and "open in
// browser" needs nothing because those words are the browser entry's own.
//
// A query word is looked up whole (exact, lower-case: the search lowercases
// its fields) or as a prefix of a key when the word has at least four
// letters, so "postpo" expands through "postpone" but "pos" does not.
var helpSynonyms = map[string][]string{
	// Deleting.
	"trash":  {"delete"},
	"bin":    {"delete"},
	"remove": {"delete"},
	"erase":  {"delete"},
	// Filing a message away.
	"file":   {"move", "folder"},
	"folder": {"move"},
	"put":    {"move", "folder"},
	// Spam and flagging.
	"junk":      {"spam"},
	"important": {"flag"},
	"pin":       {"flag"},
	// Snoozing: a message dealt with later.
	"later":    {"snooze"},
	"remind":   {"snooze"},
	"defer":    {"snooze"},
	"postpone": {"snooze"},
	// Replying and forwarding.
	"answer":  {"reply"},
	"respond": {"reply"},
	"send":    {"forward"},
	"fwd":     {"forward"},
	// Finding things.
	"find": {"search", "filter"},
	"look": {"search", "filter"},
	// Reading state: new mail is unread mail.
	"new":    {"unread", "read"},
	"unread": {"unread", "read"},
	// Marking.
	"label": {"tag", "label"},
	"tag":   {"tag", "label"},
	// Muting a thread.
	"hide":    {"mute"},
	"silence": {"mute"},
	"ignore":  {"mute"},
	// Leaving lists, and undoing.
	"optout":  {"unsubscribe"},
	"opt-out": {"unsubscribe"},
	"revert":  {"undo"},
	"oops":    {"undo"},
	// Quitting.
	"exit":  {"quit"},
	"leave": {"quit"},
	// Writing mail.
	"write":   {"compose"},
	"message": {"compose"},
	// Reading on the web.
	"print": {"browser"},
	// Threads.
	"thread":       {"thread", "conversation"},
	"conversation": {"thread", "conversation"},
}

// synonymTargets are the words query word expands to: its own row when it
// names one, else the rows of every key it prefixes (at least four letters
// in the word, so "postpo" expands through "postpone" and "pos" is left
// alone). A short word that is a key in its own right -- "bin", "fwd" --
// still expands whole.
func synonymTargets(word string) []string {
	if targets, ok := helpSynonyms[word]; ok {
		return targets
	}
	letters := 0
	for _, r := range word {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters < 4 {
		return nil
	}
	var out []string
	for key, targets := range helpSynonyms {
		if !strings.HasPrefix(key, word) {
			continue
		}
		for _, t := range targets {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

// synonymMatch reports whether word, expanded through its synonyms, matches
// tokens: a target that a token equals or starts with ("tag" reaches
// "tags"). Substring matches do not count -- "read" as a target must not
// reach every "thread" -- so tokenTier is held to its exact/prefix tiers.
func synonymMatch(tokens []string, word string) bool {
	for _, target := range synonymTargets(word) {
		if tokenTier(tokens, target) <= 1 {
			return true
		}
	}
	return false
}

// helpSynonymMarker is the dim suffix a search row carries when a query word
// matched it only through a synonym: " (≈ trash)". Empty outside a search,
// and for a row that matched on its own words.
func helpSynonymMarker(e helpEntry, searching bool) string {
	if !searching || e.synonym == "" {
		return ""
	}
	return " (≈ " + e.synonym + ")"
}
