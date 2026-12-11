package gmail

import (
	"context"
	"fmt"
	"strings"

	"github.com/sarielhp/feral/cache/msgstore"

	gmailapi "google.golang.org/api/gmail/v1"
)

// SendAsAddresses lists the addresses Gmail allows this account to send
// as: every send-as alias whose verificationStatus is "accepted", plus
// the primary address.
func (c *client) SendAsAddresses() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), msgstore.DefaultFetchTimeout)
	defer cancel()
	srv, err := c.service(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := srv.Users.Settings.SendAs.List("me").Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("list Gmail send-as addresses: %w", err)
	}
	return acceptedSendAsAddresses(resp.SendAs, c.account.GetSendAddress()), nil
}

// acceptedSendAsAddresses is list reduced to the usable addresses: those
// Gmail accepted, and the primary address whatever its listing says.
func acceptedSendAsAddresses(list []*gmailapi.SendAs, primary string) []string {
	var out []string
	for _, sa := range list {
		if sa == nil {
			continue
		}
		addr := strings.TrimSpace(sa.SendAsEmail)
		if addr == "" {
			continue
		}
		if sa.IsPrimary || strings.EqualFold(sa.VerificationStatus, "accepted") || strings.EqualFold(addr, primary) {
			out = append(out, addr)
		}
	}
	return out
}
