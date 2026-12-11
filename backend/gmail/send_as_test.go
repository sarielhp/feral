package gmail

import (
	"slices"
	"testing"

	gmailapi "google.golang.org/api/gmail/v1"
)

// Only accepted aliases (and the primary, however Gmail reports it) may be
// sent as: a pending alias is refused by the precheck before any mail goes.
func TestAcceptedSendAsAddresses(t *testing.T) {
	list := []*gmailapi.SendAs{
		{SendAsEmail: "me@example.com", IsPrimary: true, VerificationStatus: "verificationStatusUnspecified"},
		{SendAsEmail: "alias@example.com", VerificationStatus: "accepted"},
		{SendAsEmail: "pending@example.com", VerificationStatus: "pending"},
		nil,
	}
	got := acceptedSendAsAddresses(list, "login@example.com")
	want := []string{"me@example.com", "alias@example.com"}
	if !slices.Equal(got, want) {
		t.Fatalf("acceptedSendAsAddresses = %v, want %v", got, want)
	}
	// The configured primary counts even when Gmail lists it under the
	// login address with no accepted status.
	got = acceptedSendAsAddresses([]*gmailapi.SendAs{
		{SendAsEmail: "login@example.com", VerificationStatus: "pending"},
	}, "login@example.com")
	if !slices.Equal(got, []string{"login@example.com"}) {
		t.Fatalf("primary = %v, want it listed", got)
	}
}
