package gmail

import "testing"

// A message in the trash or spam keeps its other labels, and is there all the
// same: a draft thrown away was listed in Drafts.
func TestTrashedMessageIsInTheTrash(t *testing.T) {
	names := map[string]string{"DRAFT": "DRAFT", "TRASH": "TRASH", "L1": "Receipts"}
	for want, labels := range map[string][]string{
		"TRASH":    {"DRAFT", "L1", "TRASH"},
		"SPAM":     {"UNREAD", "L1", "SPAM"},
		"Receipts": {"SENT", "L1"},
		"DRAFT":    {"DRAFT"},
	} {
		if got := resolveFolderFromLabels(labels, names); got != want {
			t.Errorf("labels %v are in %q, want %q", labels, got, want)
		}
	}
}
