package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/contactsui"
)

// The smart arguments of tui: each one left after the %folder, .eml and
// no-argument forms is a file to attach or a recipient to write to, and
// anything else is an error before anything starts.

// classifyTuiArgs sorts tui's arguments into recipients and files: an
// existing file is an attachment, an existing directory is an error, a
// missing path is an error, a glob expands as -a patterns do, and anything
// else must resolve as a recipient strictly. Recipients come back expanded.
func classifyTuiArgs(book *contacts.Book, args []string) (recipients, files []string, err error) {
	complete := contactsui.Completer{Book: book}
	for _, arg := range args {
		recipient, attached, err := classifyTuiArg(complete, arg)
		if err != nil {
			return nil, nil, err
		}
		if recipient != "" {
			recipients = append(recipients, recipient)
		}
		files = append(files, attached...)
	}
	return recipients, files, nil
}

func classifyTuiArg(complete contactsui.Completer, arg string) (string, []string, error) {
	if info, err := os.Stat(expandHome(arg)); err == nil {
		return classifyExistingTuiFile(complete, arg, info)
	}
	if strings.ContainsAny(arg, "*?[") {
		return classifyTuiGlob(arg)
	}
	if strings.Contains(arg, "/") {
		return "", nil, fmt.Errorf("%w: no such file: %s", app.ErrUsage, arg)
	}
	recipient, err := complete.ExpandExact(arg)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", app.ErrUsage, err)
	}
	return recipient, nil, nil
}

// classifyExistingTuiFile settles an argument that names something here: a
// regular file is an attachment, unless it also resolves as a recipient, in
// which case the user must say which they meant.
func classifyExistingTuiFile(complete contactsui.Completer, arg string, info os.FileInfo) (string, []string, error) {
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%w: %q is a directory, not a file to attach", app.ErrUsage, arg)
	}
	if _, err := complete.ExpandExact(arg); err == nil {
		return "", nil, fmt.Errorf("%w: %q is both a file here and a recipient; write ./%s for the file or use an address for the person", app.ErrUsage, arg, arg)
	}
	return "", absolutePaths([]string{expandHome(arg)}), nil
}

func classifyTuiGlob(arg string) (string, []string, error) {
	matches, err := expandAttachments([]string{arg})
	if err != nil {
		return "", nil, err
	}
	return "", absolutePaths(matches), nil
}

func absolutePaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		out = append(out, path)
	}
	return out
}

// hasPercentArg reports whether any argument is a %folder reference, which
// opens the TUI on a folder and so cannot stand beside anything else.
func hasPercentArg(args []string) bool {
	for _, arg := range args {
		if strings.HasPrefix(arg, "%") {
			return true
		}
	}
	return false
}

// completeTuiArgs completes one positional argument of tui: a %folder in the
// label form, and anything else as a recipient or a file, each of which the
// smart arguments accept.
func completeTuiArgs(session *Session) func(string) []string {
	completeRecipientsFor := completeRecipients(session)
	return func(toComplete string) []string {
		if strings.HasPrefix(toComplete, "%") {
			return CompleteLabelRefs(toComplete)
		}
		return append(completeRecipientsFor(toComplete), completeFileCandidates("", toComplete)...)
	}
}
