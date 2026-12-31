package outlook

import (
	"strings"
	"testing"
)

// FixLabels made Junk Email, Sent Items and Deleted Items in a mailbox that has
// them under German names. The archive, which a mailbox may lack, is all there
// is to make.
func TestFixLabelsMakesNoEnglishDuplicates(t *testing.T) {
	c, sent := strayFoldersClient(t, "")
	if err := c.FixLabels(); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], `"Archive"`) {
		t.Errorf("requests = %v; want the archive created alone", *sent)
	}
}
