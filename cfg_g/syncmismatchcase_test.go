package cfg_g

import (
	"strings"
	"testing"
)

// Two machines that meet for the first time with an account of the same
// name (matched ignoring case, as everywhere else) but another type or
// username hold two different accounts: neither may be merged into the
// other. "Work" here and "work" there are that same name.
func TestMismatchedAccountsIgnoringCase(t *testing.T) {
	tree := func(name, typ, user string) syncFiles {
		return syncFiles{"config.json": map[string]any{
			"accounts": []any{map[string]any{"name": name, "type": typ, "username": user}},
		}}
	}
	base := syncFiles{}
	local := tree("Work", "gmail", "a@example.com")
	remote := tree("work", "outlook", "b@example.com")

	names, reasons := mismatchedAccounts(base, local, remote)
	if len(names) != 1 || !strings.EqualFold(names[0], "work") {
		t.Fatalf("mismatched = %v (reasons %v), want the one differently-cased name held apart", names, reasons)
	}
	if len(reasons) != 1 {
		t.Errorf("reasons = %v, want one explanation", reasons)
	}
}
