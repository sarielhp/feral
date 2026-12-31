package cli

import (
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/sarielhp/clihelp"

	"github.com/sarielhp/feral/cfg_g"
)

// The help surface's rules (AGENTS.md, "CLI Help Surface"), checked on every
// visible command rather than on the few a past change touched: a summary is
// one sentence of at most 45 characters that starts with a capital and ends
// with a full stop, a name with its aliases fits the 16-column name column,
// every visible flag says what it does on one line, and every example runs a
// command that exists.

const (
	maxSummaryLen = 45
	maxNameColumn = 16
)

// helpStyleExceptions are the known breaches and why they stand. Each is in
// plans/cli_audit.md for a decision; delete the entry with its fix.
var helpStyleExceptions = map[string]string{
	// clihelp builds these commands and their text; fixing it there fixes
	// every program that uses the library, overriding it here would fork it.
	"utils completion":           "clihelp",
	"utils completion bash":      "clihelp",
	"utils completion fish":      "clihelp",
	"utils completion zsh":       "clihelp",
	"utils completion install":   "clihelp",
	"utils completion uninstall": "clihelp",
	"utils completion keys":      "clihelp",
	"utils completion wrap":      "clihelp",
	"utils manpage":              "clihelp",
	// Its aliases overflow the name column; dropping one breaks scripts that
	// type it.
	"spam empty": "aliases",
}

func TestHelpStyle_EveryVisibleCommand(t *testing.T) {
	app := InitCLI(&Session{Config: &cfg_g.Config{}})
	walkVisible(app.Commands, "", func(path string, c clihelp.Command) {
		if _, known := helpStyleExceptions[path]; known {
			return
		}
		if msg := summaryProblem(c.Description); msg != "" {
			t.Errorf("%s: summary %q %s", path, c.Description, msg)
		}
		if name := strings.Join(append([]string{c.Name}, c.Aliases...), ", "); len(name) > maxNameColumn {
			t.Errorf("%s: name column %q is %d wide, over %d", path, name, len(name), maxNameColumn)
		}
		for _, opt := range c.Options {
			if opt.Hidden {
				continue
			}
			if d := strings.TrimSpace(opt.Description); d == "" || strings.Contains(d, "\n") {
				t.Errorf("%s: flag %s has no one-line description: %q", path, opt.Flags, opt.Description)
			}
		}
		usage, _, _ := strings.Cut(c.UsageLine, " <")
		if missing := missingCommand(app, usage); missing != "" {
			t.Errorf("%s: its usage line %q runs %q, which is no command", path, c.UsageLine, missing)
		}
		for _, ex := range c.Examples {
			if missing := missingCommand(app, ex.Line); missing != "" {
				t.Errorf("%s: example %q runs %q, which is no command", path, ex.Line, missing)
			}
		}
	})
}

// `label sort examples` prints a list of its own, which went on naming the
// command by its old name, `feral splice`.
func TestHelpStyle_SortExamplesRun(t *testing.T) {
	app := InitCLI(&Session{Config: &cfg_g.Config{}})
	for _, ex := range getSpliceExampleList() {
		if missing := missingCommand(app, ex.command); missing != "" {
			t.Errorf("example %q runs %q, which is no command", ex.command, missing)
		}
	}
}

// TestHelpStyle_ExampleCheckerCatchesAStaleExample: the example check is
// only worth its pass if it can fail.
func TestHelpStyle_ExampleCheckerCatchesAStaleExample(t *testing.T) {
	app := InitCLI(&Session{Config: &cfg_g.Config{}})
	cases := map[string]string{
		"feral nosuch inbox":              "nosuch",
		"feral -A work utils nosuch":      "nosuch",
		"feral -A work scan inbox":        "",
		"feral % -n 5":                    "",
		"echo hi | feral msg send -s x a": "",
		"feral utils cache clear":         "",
	}
	for line, want := range cases {
		if got := missingCommand(app, line); got != want {
			t.Errorf("missingCommand(%q) = %q, want %q", line, got, want)
		}
	}
}

// walkVisible visits every command that is not hidden, by its full path.
func walkVisible(cmds []clihelp.Command, prefix string, visit func(string, clihelp.Command)) {
	for _, c := range cmds {
		if c.Hidden {
			continue
		}
		path := strings.TrimSpace(prefix + " " + c.Name)
		visit(path, c)
		walkVisible(c.Subcommands, path, visit)
	}
}

// summaryProblem is what is wrong with a one-line summary, or "".
func summaryProblem(s string) string {
	switch {
	case s == "":
		return "is empty"
	case len(s) > maxSummaryLen:
		return "is over 45 characters"
	case strings.Contains(s, "\n"):
		return "is more than one line"
	case !unicode.IsUpper([]rune(s)[0]):
		return "does not start with a capital"
	case !strings.HasSuffix(s, "."):
		return "does not end with a full stop"
	}
	return ""
}

// missingCommand is the word of an example that should name a command and
// names none, or "". After "feral" (or "%" for the folder shortcut) it skips
// flags -- and the value of one that takes a value -- then needs a command;
// below a command that only groups subcommands (no Run of its own) the next
// plain word must be one of them. Anything later is an argument.
func missingCommand(app *clihelp.App, line string) string {
	words := strings.Fields(line)
	for len(words) > 0 && words[0] != "feral" {
		words = words[1:]
	}
	if len(words) == 0 {
		return ""
	}
	takesValue := valueFlags(app.PersistentOptions)
	level, groupOnly := app.Commands, true
	for i := 1; i < len(words) && groupOnly; i++ {
		w := words[i]
		switch {
		case w == "|" || w == "<" || w == ">" || strings.HasPrefix(w, "%"):
			return ""
		case strings.HasPrefix(w, "-"):
			if takesValue[w] {
				i++
			}
			continue
		}
		c, ok := findCommand(level, w)
		if !ok {
			return w
		}
		level, groupOnly = c.Subcommands, c.Run == nil && len(c.Subcommands) > 0
	}
	return ""
}

// valueFlags are the spellings of the options that take a value.
func valueFlags(opts []clihelp.Option) map[string]bool {
	out := map[string]bool{}
	for _, o := range opts {
		if !strings.Contains(o.Flags, "<") && !strings.Contains(o.Flags, " N") {
			continue
		}
		for _, part := range strings.Split(o.Flags, ",") {
			out[strings.Fields(part)[0]] = true
		}
	}
	return out
}

// findCommand is the command in level called w, by name or alias.
func findCommand(level []clihelp.Command, w string) (clihelp.Command, bool) {
	for _, c := range level {
		if c.Name == w || slices.Contains(c.Aliases, w) {
			return c, true
		}
	}
	return clihelp.Command{}, false
}

// TestHelpStyle_OneSpellingSetPerVerb: a listing answers to list and ls, a
// removal to rm and del, whichever one the help shows, so a word that works
// under one command works under all of them.
func TestHelpStyle_OneSpellingSetPerVerb(t *testing.T) {
	want := map[string][]string{"list": {"list", "ls"}, "ls": {"list", "ls"}, "rm": {"rm", "del"}}
	app := InitCLI(&Session{Config: &cfg_g.Config{}})
	walkVisible(app.Commands, "", func(path string, c clihelp.Command) {
		spellings, ok := want[c.Name]
		if !ok {
			return
		}
		names := append([]string{c.Name}, c.Aliases...)
		for _, s := range spellings {
			if !slices.Contains(names, s) {
				t.Errorf("%s does not answer to %q (names %v)", path, s, names)
			}
		}
	})
}
