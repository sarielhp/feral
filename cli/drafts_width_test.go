package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/unicodetest"
)

// The drafts listing's TO column is 30 cells whatever the script: it was cut
// and padded by bytes, so a Croatian, Hebrew or Japanese name pushed the
// subject out of line, and a cut could fall inside a letter.
func TestDraftsList_ColumnsLineUpInAnyScript(t *testing.T) {
	s, out := draftsSession(t, stubOrganize{})
	store := draftStore(s)
	day := time.Date(2026, 9, 30, 9, 0, 0, 0, time.Local)
	tos := []string{"a@example.com"}
	for _, p := range unicodetest.People { // invented people, reserved addresses
		tos = append(tos, p.Address())
	}
	for _, to := range tos {
		if _, err := store.Create(day, []byte("To: "+to+"\r\nSubject: SUBJ\r\n\r\nbody\r\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := runDraftsList(s); err != nil {
		t.Fatal(err)
	}
	col := -1
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n")[1:] {
		i := strings.Index(line, "SUBJ")
		if i < 0 {
			t.Fatalf("no subject in %q", line)
		}
		c := terminal.Cells(line[:i])
		if col >= 0 && c != col {
			t.Errorf("subject at cell %d, want %d, in:\n%s", c, col, out)
		}
		col = c
	}
}
