package email

import (
	"regexp"
	"strings"
)

// Outlook sends a reaction ("Cao reacted to your message") as a message
// whose HTML shows the emoji as a remote image -- an <img> from
// outlook.cdn.office.net with the reaction's name as its alt text -- and
// whose plain part has only that name in brackets: "[celebrate]     Cao
// reacted to your message:". feral loads nothing remote, so the reader saw
// the word where the sender saw 🎉. The name is enough to draw the emoji.

// outlookReactions are Outlook's reaction names and the emoji each stands
// for. The heart is U+2764 without the emoji selector: with it, go-runewidth
// counts one cell and lipgloss two, and every row after it drifts.
var outlookReactions = map[string]string{
	"like":      "👍",
	"heart":     "❤",
	"love":      "❤",
	"celebrate": "🎉",
	"laugh":     "😆",
	"surprised": "😮",
	"sad":       "😢",
}

// reReactionLine is the first line of an Outlook reaction notice, in either
// part: the bracketed name, then who reacted. Only a line that says
// "reacted to" is touched, so "[like]" written by a person stays as written.
var reReactionLine = regexp.MustCompile(`(?im)^(\s*)\[([a-z]+)\](\s+[^\n]*\breacted to\b)`)

// DrawOutlookReactions replaces the bracketed reaction name on the line of
// an Outlook reaction notice with its emoji. A name it does not know stays.
func DrawOutlookReactions(text string) string {
	if !strings.Contains(text, "reacted to") {
		return text
	}
	return reReactionLine.ReplaceAllStringFunc(text, func(line string) string {
		m := reReactionLine.FindStringSubmatch(line)
		emoji, ok := outlookReactions[strings.ToLower(m[2])]
		if !ok {
			return line
		}
		return m[1] + emoji + m[3]
	})
}
