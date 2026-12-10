package cfg_g

import "testing"

// A reference that names an account this machine has is not held merely
// because its spelling differs in case from the account's name: account
// names are matched ignoring case (Lookup, LinksNaming). "Work" names the
// account "work" here, so a merged default_send_account or link account
// spelled that way must be taken, not restored to this machine's old value.
func TestHoldReferencesIgnoringCase(t *testing.T) {
	link := func(account string) map[string]any {
		return map[string]any{"account": account, "args": []any{"tui"}}
	}
	merged := map[string]any{
		"default_send_account": "Work",
		"links":                map[string]any{"mt": link("Work")},
	}
	out := &syncOutcome{
		local: syncFiles{"config.json": merged},
		base: syncFiles{"config.json": map[string]any{
			"default_send_account": "home",
			"links":                map[string]any{"mt": link("home")},
		}},
	}
	local := syncFiles{"config.json": map[string]any{
		"default_send_account": "home",
		"links":                map[string]any{"mt": link("home")},
	}}
	base := syncFiles{"config.json": map[string]any{
		"default_send_account": "home",
		"links":                map[string]any{"mt": link("home")},
	}}
	here := []string{"work", "home"}

	reasons := holdReferences(out, local, base, here)
	if len(reasons) != 0 {
		t.Fatalf("held %v, want nothing held: WORK names the account work here", reasons)
	}
	top, _ := out.local["config.json"].(map[string]any)
	if top["default_send_account"] != "Work" {
		t.Errorf("default_send_account = %v, want the merged %q taken", top["default_send_account"], "Work")
	}
	links, _ := top["links"].(map[string]any)
	mt, _ := links["mt"].(map[string]any)
	if mt["account"] != "Work" {
		t.Errorf("link mt account = %v, want the merged %q taken", mt["account"], "Work")
	}
}
