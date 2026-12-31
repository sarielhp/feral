package mailclient

import (
	"errors"
	"fmt"
	"github.com/sarielhp/feral/email"
	"strings"
)

// PartialMoveError reports that a batch operation partly succeeded.
//
// A batch backend does not fail as a unit. JMAP's Email/set returns a
// per-message notUpdated map, so a request for forty messages can move
// thirty-eight and refuse two -- and the refusal used to be flattened into one
// error naming the first offender. Every caller then read that as "nothing
// happened" and skipped reconciliation for the whole batch, which left the
// thirty-eight that did move listed in their old folder until something else
// refreshed the index.
//
// Failed names the messages the server refused. Everything else in the batch is
// on the server's new side of the operation and must be reconciled locally,
// even though the operation as a whole reports an error.
//
// What names the operation in the message -- "moved" for a move, the
// default, "flagged" or "unflagged" for SetFlagged -- so a refusal is
// not reported as a message that was not moved when nothing was ever
// asked to move. The type keeps its move name: it is the one partial
// shape every caller already reconciles from, and a flag is a label
// change of exactly the same kind.
type PartialMoveError struct {
	Failed []email.ID
	Err    error
	// What is the verb the refused messages did not get, past tense:
	// "flagged", "unflagged", "marked read". Empty means "moved".
	What string
}

func (e *PartialMoveError) Error() string {
	what := e.What
	if what == "" {
		what = "moved"
	}
	if len(e.Failed) == 1 {
		return fmt.Sprintf("%v (1 message not %s: %s)", e.Err, what, e.Failed[0])
	}
	const named = 10 // a failed Gmail batch can hold a thousand
	names := strings.Join(email.IDStrings(e.Failed[:min(named, len(e.Failed))]), ", ")
	if more := len(e.Failed) - named; more > 0 {
		names += fmt.Sprintf(" and %d more", more)
	}
	return fmt.Sprintf("%v (%d messages not %s: %s)", e.Err, len(e.Failed), what, names)
}

func (e *PartialMoveError) Unwrap() error { return e.Err }

// movedDespite returns the IDs of a batch that are not named as failures.
//
// With no PartialMoveError to consult, nothing is assumed to have moved: an
// error from a backend that cannot report per-message outcomes might mean the
// request never reached the server at all.
func movedDespite(all []email.ID, err error) []email.ID {
	var partial *PartialMoveError
	if !errors.As(err, &partial) {
		return nil
	}
	failed := make(map[email.ID]bool, len(partial.Failed))
	for _, id := range partial.Failed {
		failed[id] = true
	}
	moved := make([]email.ID, 0, len(all))
	for _, id := range all {
		if !failed[id] {
			moved = append(moved, id)
		}
	}
	return moved
}

// AcceptedIDs reports the IDs of a batch an operation accepted: every
// ID when err is nil, the ones a *PartialMoveError does not name when
// it partly succeeded, and none when err is any other failure -- which
// may mean the request never reached the server. It is movedDespite
// for callers outside this package, such as a command reporting only
// what a flag change actually did.
func AcceptedIDs(all []email.ID, err error) []email.ID {
	if err == nil {
		return all
	}
	return movedDespite(all, err)
}
