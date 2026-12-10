package cfg_g

import "testing"

// planLive lays a merged view over this machine's account entry so that
// what is not exported (a secret, a machine-local key) stays. The view and
// the live entry name the same account ignoring case -- "Work" here,
// "work" in the merged view -- so the entry must be laid over, not read as
// removed here and added from there with its local keys lost.
func TestOverlayAccountsIgnoringCase(t *testing.T) {
	full := []any{map[string]any{
		"name": "Work", "type": "jmap", "password": "mine", "calendar_manager": true,
	}}
	view := []any{map[string]any{
		"name": "work", "type": "jmap", "spam_folder": "Junk",
	}}

	var plan livePlan
	out := plan.overlayAccounts(full, view)
	if len(plan.removed) != 0 {
		t.Fatalf("removed = %v, want none: the merged view still has this account", plan.removed)
	}
	if len(out) != 1 {
		t.Fatalf("accounts = %v, want the one account", out)
	}
	acc, _ := out[0].(map[string]any)
	if acc["password"] != "mine" {
		t.Errorf("password = %v, want this machine's secret kept through the overlay", acc["password"])
	}
	if acc["calendar_manager"] != true {
		t.Errorf("calendar_manager = %v, want this machine's local key kept", acc["calendar_manager"])
	}
	if acc["spam_folder"] != "Junk" {
		t.Errorf("spam_folder = %v, want the merged view's %q", acc["spam_folder"], "Junk")
	}
}
