package runner

import "testing"

// A copy filed in Presentations was taken for the sent one, so the check
// reported mail that had arrived as missing.
func TestIsSentFolderName(t *testing.T) {
	for folder, want := range map[string]bool{
		"Sent": true, "sent items": true, "[Gmail]/Sent Mail": true, "[Gmail]/Drafts": true,
		"Presentations": false, "Absentees": false, "Drafting/Plans": false, "Inbox": false,
	} {
		if got := isSentFolderName(folder); got != want {
			t.Errorf("isSentFolderName(%q) = %v, want %v", folder, got, want)
		}
	}
}
