package cfg_acc

import (
	"slices"
	"testing"
)

func TestFromAddresses_PrimaryFirstNoDuplicates(t *testing.T) {
	acc := AccountConfig{
		Username:  "login@example.com",
		UserEmail: "me@example.com",
		SendAs: []SendAsAddress{
			{Address: "alias@example.com", Verified: "2026-01-01T00:00:00Z"},
			{Address: "ME@example.com", Verified: "2026-01-01T00:00:00Z"},
			{Address: "alias@example.com", Verified: "2026-01-02T00:00:00Z"},
			{Address: "", Verified: "2026-01-01T00:00:00Z"},
		},
	}
	got := acc.FromAddresses()
	want := []string{"me@example.com", "alias@example.com"}
	if !slices.Equal(got, want) {
		t.Fatalf("FromAddresses = %q, want %q", got, want)
	}

	noPrimary := AccountConfig{SendAs: []SendAsAddress{{Address: "alias@example.com"}}}
	if got := noPrimary.FromAddresses(); !slices.Equal(got, []string{"alias@example.com"}) {
		t.Fatalf("no-primary FromAddresses = %q, want just the send-as", got)
	}
}

func TestSendAsFor_MatchesCaseInsensitivelyButNotPrimary(t *testing.T) {
	acc := AccountConfig{
		Username:  "login@example.com",
		UserEmail: "me@example.com",
		SendAs: []SendAsAddress{
			{Address: "alias@example.com", Name: "Alias", Verified: "2026-01-01T00:00:00Z"},
		},
	}
	sa, found := acc.SendAsFor("  ALIAS@Example.com ")
	if !found || sa.Name != "Alias" {
		t.Fatalf("SendAsFor(alias) = %+v, %v; want the alias entry", sa, found)
	}
	if _, primaryFound := acc.SendAsFor("me@example.com"); primaryFound {
		t.Error("the primary address matched as a send-as entry")
	}
	if _, otherFound := acc.SendAsFor("other@example.com"); otherFound {
		t.Error("an unknown address matched")
	}
	got, amongFound := acc.SendAsAmong([]string{"someone@example.com", "Alias@EXAMPLE.com"})
	if !amongFound || got.Address != "alias@example.com" {
		t.Errorf("SendAsAmong = %+v, %v; want the alias", got, amongFound)
	}
}
