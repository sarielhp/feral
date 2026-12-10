package email

import (
	"strings"
	"time"
)

// MessageFileStem is the name, before the extension, that a saved or exported
// message is given: its date and its short ID, as in
// "2026-11-25_1430_AB12CD34". Both are facts feral holds. The subject is not
// used (decided 2026-11-25): the sender writes it, so it named the file
// "invoice.pdf.eml" when the sender liked, and a subject in Hebrew or
// Japanese left nothing a file name kept, so every one saved as no_subject.
//
// The short ID is the one a listing prints, so a name can be given back to
// `feral show`. The date is the message's (Email.EmailDate) in local time,
// the hour the listings show. A part feral does not know is left out; a
// message with neither is "message". The TUI's save and `export` both name
// files with it, so a message saved either way gets the same name.
func MessageFileStem(id ID, date time.Time) string {
	var parts []string
	if !date.IsZero() {
		parts = append(parts, date.Local().Format("2006-01-02_1504"))
	}
	if id != "" {
		parts = append(parts, string(ComputeShortID(id)))
	}
	if len(parts) == 0 {
		return "message"
	}
	return strings.Join(parts, "_")
}
