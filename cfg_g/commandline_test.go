package cfg_g

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSplitCommandLine(t *testing.T) {
	tests := []struct {
		line string
		want []string
	}{
		{"emacs -nw -bogi", []string{"emacs", "-nw", "-bogi"}},
		{"  emacsclient\t-t  ", []string{"emacsclient", "-t"}},
		{`'/opt/my editor/bin/ed' --x`, []string{"/opt/my editor/bin/ed", "--x"}},
		{`emacs --eval "(setq a \"b\")"`, []string{"emacs", "--eval", `(setq a "b")`}},
		{`vim my\ file`, []string{"vim", "my file"}},
		{`a"b c"'d e'f`, []string{"ab cd ef"}},
		{`x ''`, []string{"x", ""}},
		{`emacs ~/x $HOME`, []string{"emacs", "~/x", "$HOME"}}, // no shell expansion
		{"", nil},
	}
	for _, tt := range tests {
		got, err := SplitCommandLine(tt.line)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("SplitCommandLine(%q) = %q, %v; want %q", tt.line, got, err, tt.want)
		}
	}
	for _, bad := range []string{`emacs 'open`, `emacs "open`, `emacs \`} {
		if _, err := SplitCommandLine(bad); !errors.Is(err, ErrUnterminatedQuote) {
			t.Errorf("SplitCommandLine(%q) = %v, want ErrUnterminatedQuote", bad, err)
		}
	}
}

// What JoinCommandLine prints splits back into the same words.
func TestJoinCommandLineRoundTrips(t *testing.T) {
	for _, words := range [][]string{
		{"emacs", "-nw"},
		{"/opt/my editor/ed", "it's", `a"b`, `c\d`, "", "$HOME", "~"},
	} {
		line := JoinCommandLine(words)
		back, err := SplitCommandLine(line)
		if err != nil || !reflect.DeepEqual(back, words) {
			t.Errorf("JoinCommandLine(%q) = %q, splits to %q, %v", words, line, back, err)
		}
	}
	if got := JoinCommandLine([]string{"emacs", "-nw"}); got != "emacs -nw" {
		t.Errorf("plain words were quoted: %q", got)
	}
}

// editor_args belongs to the editor: a chosen editor runs with exactly its
// arguments, and only a config with no editor gets the default's.
func TestLoadedEditorRunsWithExactlyItsArgs(t *testing.T) {
	tests := []struct {
		name string
		file map[string]any
		want []string
	}{
		{"no editor: the default", map[string]any{}, DefaultEditor()},
		{"vim, no args: none added", map[string]any{"editor": "vim"}, []string{"vim"}},
		{"emacs, no args: no -nw added", map[string]any{"editor": "emacs"}, []string{"emacs"}},
		{"args kept", map[string]any{"editor": "emacsclient", "editor_args": []string{"-t"}}, []string{"emacsclient", "-t"}},
	}
	for _, tt := range tests {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		t.Setenv("EDITOR", "")
		file := map[string]any{"accounts": []map[string]string{{"name": "a", "type": "jmap"}}}
		for k, v := range tt.file {
			file[k] = v
		}
		writeJSON(t, filepath.Join(home, ".config", AppName, "config.json"), file)
		cfg, err := LoadConfigNoWrite()
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got := EditorWords(cfg); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: runs %q, want %q", tt.name, got, tt.want)
		}
	}
}
