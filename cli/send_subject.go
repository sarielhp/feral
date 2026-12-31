package cli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sarielhp/feral/email"
)

// fillSubject writes the subject an omitted -s left empty, guessed from the
// body and the attachment names (email.GuessSubject) when the config allows
// it, and prints it so the user sees what went out. It never asks the model:
// a send from the command line has no background to wait in, and a subject
// is not worth holding the send for (the TUI asks the model in the
// background and lets its line replace the guess). The guess sends nothing
// anywhere, so it runs under --read-only too. An encrypted message gets
// none: the subject is a header PGP leaves in the clear, and a guess would
// copy the body's first sentence into it.
func fillSubject(session *Session, opts *SendOptions) {
	if strings.TrimSpace(opts.Subject) != "" || session == nil || session.Config == nil {
		return
	}
	if !session.Config.LLM.AutoSubjectWanted() || opts.Encrypt {
		return
	}
	names := make([]string, 0, len(opts.Attachments))
	for _, path := range opts.Attachments {
		names = append(names, filepath.Base(path))
	}
	if subject := email.GuessSubject(opts.Body, names); subject != "" {
		opts.Subject = subject
		fmt.Fprintf(session.out(), "Subject (guessed from the message): %s\n", subject)
	}
}
