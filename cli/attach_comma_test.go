package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// -a "report, v2.pdf" is one file: the flag splits at the comma, and the send
// failed on a file "report" nobody named.
func TestAttachmentNameMayHoldAComma(t *testing.T) {
	dir := t.TempDir()
	comma, plain := filepath.Join(dir, "report, v2, final.pdf"), filepath.Join(dir, "a.txt")
	for _, f := range []string{comma, plain} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	values := strings.Split(plain+","+comma+","+plain, ",")
	got, err := expandAttachments(values)
	if want := []string{plain, comma}; err != nil || !slices.Equal(got, want) {
		t.Errorf("attachments = %q, %v; want %q", got, err, want)
	}
	missing := []string{filepath.Join(dir, "no"), "such"}
	if got, err = expandAttachments(missing); err != nil || !slices.Equal(got, missing) {
		t.Errorf("missing files = %q, %v; want them as named, for the error to name", got, err)
	}
}

// A label in an example carries its %: `feral scan inbox`, the first example
// scan gave, was refused.
func TestExamplesWriteLabelsWithTheirSigil(t *testing.T) {
	session := &Session{}
	for _, ex := range slices.Concat(ScanCmd(session).Examples, ShowCmd(session).Examples) {
		words := strings.Fields(ex.Line)
		ref := words[slices.IndexFunc(words, func(w string) bool { return w == "scan" || w == "show" })+1]
		if !strings.HasPrefix(ref, "%") && !strings.ContainsAny(ref, "0123456789/") {
			t.Errorf("%q names the label %q without a %%", ex.Line, ref)
		}
	}
}
