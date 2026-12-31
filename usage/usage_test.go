package usage

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
	"github.com/sarielhp/clihelp"
)

// ansiSeq matches CSI sequences and OSC sequences (including OSC 8 hyperlinks).
var ansiSeq = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

// stripANSI leaves the text a terminal displays.
func stripANSI(s string) string { return ansiSeq.ReplaceAllString(s, "") }

// visualWidth is the number of terminal columns s occupies.
func visualWidth(s string) int { return runewidth.StringWidth(stripANSI(s)) }

func TestUsage_GetApp(t *testing.T) {
	app := GetApp()
	if app == nil {
		t.Fatal("expected non-nil clihelp.App")
	}
	if app.Name != "feral" {
		t.Errorf("expected app name 'feral', got %q", app.Name)
	}
	if len(app.Commands) < 15 {
		t.Errorf("expected at least 15 commands, got %d", len(app.Commands))
	}
}

func TestUsage_RenderGlobal(t *testing.T) {
	var buf bytes.Buffer
	Render(clihelp.Options{Writer: &buf, Width: 80})
	output := buf.String()

	if !strings.Contains(output, "Usage") || !strings.Contains(output, "feral") {
		t.Errorf("expected global usage header, got: %s", output)
	}
	if !strings.Contains(output, "Commands:") {
		t.Errorf("expected Commands section, got: %s", output)
	}
	if !strings.Contains(output, "scan") || !strings.Contains(output, "spam") || !strings.Contains(output, "tui") {
		t.Errorf("expected key commands listed, got: %s", output)
	}
}

func TestUsage_RenderCommand(t *testing.T) {
	tests := []struct {
		path        []string
		mustContain []string
	}{
		{
			path:        []string{"scan"},
			mustContain: []string{"feral scan", "<lbl_prefix>", "-m, --move"},
		},
		{
			path:        []string{"rule", "add"},
			mustContain: []string{"rule add", "<email|message_id>"},
		},
		{
			path:        []string{"cache", "prune"},
			mustContain: []string{"cache prune", "--wipe"},
		},
		{
			path:        []string{"labels", "rename"},
			mustContain: []string{"labels rename", "<old_name>", "<new_name>"},
		},
		{
			path:        []string{"spam"},
			mustContain: []string{"feral spam", "del", "learn"},
		},
		{
			path:        []string{"tui"},
			mustContain: []string{"tui", "terminal email browser"},
		},
	}

	for _, tt := range tests {
		var buf bytes.Buffer
		ok := Render(clihelp.Options{Writer: &buf, Width: 80}, tt.path...)
		if !ok {
			t.Errorf("expected Render to succeed for path: %v", tt.path)
		}
		output := buf.String()
		for _, exp := range tt.mustContain {
			if !strings.Contains(output, exp) {
				t.Errorf("path %v expected output to contain %q, got:\n%s", tt.path, exp, output)
			}
		}
	}
}

func TestUsage_RenderMarkdown(t *testing.T) {
	tempDir := t.TempDir()
	changed, err := RenderMarkdown(MarkdownOptions{Dir: tempDir})
	if err != nil {
		t.Fatalf("unexpected error rendering markdown: %v", err)
	}
	if !changed {
		t.Errorf("expected markdown to be generated on first run")
	}

	// Second run reports no changes through content-hash caching.
	changed2, err2 := RenderMarkdown(MarkdownOptions{Dir: tempDir})
	if err2 != nil {
		t.Fatalf("unexpected error on second markdown render: %v", err2)
	}
	if changed2 {
		t.Errorf("expected no changes on second run due to hash caching")
	}
}

func TestUsage_RenderMarkdownDetectsStaleDiskContent(t *testing.T) {
	tempDir := t.TempDir()
	changed, err := RenderMarkdown(MarkdownOptions{Dir: tempDir})
	if err != nil {
		t.Fatalf("first render: %v", err)
	}
	if !changed {
		t.Fatal("expected first render to report changes")
	}

	indexPath := filepath.Join(tempDir, "index.md")
	want, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("reading generated index.md: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(tempDir, ".clihelp-hash")); statErr != nil {
		t.Fatalf("expected .clihelp-hash to exist: %v", statErr)
	}
	if writeErr := os.WriteFile(indexPath, []byte("stale 0.0.0\n"), 0o644); writeErr != nil {
		t.Fatalf("writing stale index.md: %v", writeErr)
	}

	changed, err = RenderMarkdown(MarkdownOptions{Dir: tempDir})
	if err != nil {
		t.Fatalf("second render after stale edit: %v", err)
	}
	if !changed {
		t.Fatal("expected render to regenerate stale markdown even with matching hash")
	}
	got, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("reading regenerated index.md: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("regenerated index.md does not match expected content")
	}

	changed, err = RenderMarkdown(MarkdownOptions{Dir: tempDir})
	if err != nil {
		t.Fatalf("third render: %v", err)
	}
	if changed {
		t.Fatal("expected third render to report no changes")
	}
}

func TestUsage_DocumentationCommandDetectsStaleDiskContent(t *testing.T) {
	t.Chdir("..")
	tempDir := t.TempDir()
	cliApp := GetApp()
	var stdout, stderr bytes.Buffer
	cliApp.Stdout = &stdout
	cliApp.Stderr = &stderr

	if err := cliApp.Execute([]string{"docs", "-o", tempDir}); err != nil {
		t.Fatalf("first docs run: %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout, got %q", stdout.String())
	}
	wantGen := "help pages generated under " + tempDir
	if !strings.Contains(stderr.String(), wantGen) {
		t.Fatalf("expected stderr to contain %q, got %q", wantGen, stderr.String())
	}

	indexPath := filepath.Join(tempDir, "index.md")
	want, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("reading generated index.md: %v", err)
	}
	if writeErr := os.WriteFile(indexPath, []byte("stale 0.0.0\n"), 0o644); writeErr != nil {
		t.Fatalf("writing stale index.md: %v", writeErr)
	}

	stdout.Reset()
	stderr.Reset()
	if execErr := cliApp.Execute([]string{"docs", "-o", tempDir}); execErr != nil {
		t.Fatalf("second docs run: %v", execErr)
	}
	if !strings.Contains(stderr.String(), wantGen) {
		t.Fatalf("expected stderr to contain %q after stale edit, got %q", wantGen, stderr.String())
	}
	got, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("reading regenerated index.md: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("regenerated index.md does not match expected content")
	}

	stdout.Reset()
	stderr.Reset()
	if err := cliApp.Execute([]string{"docs", "-o", tempDir}); err != nil {
		t.Fatalf("third docs run: %v", err)
	}
	wantUpToDate := "help pages up to date under " + tempDir
	if !strings.Contains(stderr.String(), wantUpToDate) {
		t.Fatalf("expected stderr to contain %q, got %q", wantUpToDate, stderr.String())
	}
}

func TestUsage_ReflowWidths(t *testing.T) {
	widths := []int{60, 100}
	paths := [][]string{{"scan"}, {"spam"}, {"rule", "add"}}

	for _, width := range widths {
		for _, path := range paths {
			var buf bytes.Buffer
			opts := clihelp.Options{Writer: &buf, Width: width}
			ok := Render(opts, path...)
			if !ok {
				t.Errorf("Render failed for width=%d path=%v", width, path)
				continue
			}
			output := buf.String()
			lines := strings.Split(output, "\n")
			for i, line := range lines {
				// visualWidth, not a third-party stripper and len().
				// Two things were wrong with that: the stripper does not
				// understand the OSC 8 hyperlinks this library emits, so a
				// linked label measured as its whole escape sequence — the same
				// defect that made clihelp's own tree package measure a
				// four-column link as twenty-two; and len() counts bytes, so any
				// accented or CJK character was miscounted in the other
				// direction.
				if cols := visualWidth(line); cols > width {
					t.Errorf("width=%d path=%v line %d exceeds %d cols: %d columns: %q",
						width, path, i+1, width, cols, stripANSI(line))
				}
			}
		}
	}
}

func TestUsage_GlobalRendersAtWidths(t *testing.T) {
	widths := []int{60, 100}
	for _, width := range widths {
		var buf bytes.Buffer
		ok := Render(clihelp.Options{Writer: &buf, Width: width})
		if !ok {
			t.Errorf("Global Render failed for width=%d", width)
		}
		output := buf.String()
		if !strings.Contains(output, "Usage") || !strings.Contains(output, "feral") {
			t.Errorf("width=%d: expected global usage header", width)
		}
		if !strings.Contains(output, "Commands:") {
			t.Errorf("width=%d: expected Commands section", width)
		}
	}
}
