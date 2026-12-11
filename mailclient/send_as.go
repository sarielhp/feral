package mailclient

import (
	"fmt"
	"strings"
)

// SendAsLister is a backend that can list the addresses the server allows
// the account to send as: JMAP identities (a wildcard identity stays
// "*@domain") and Gmail's accepted send-as aliases. It is a read, so the
// read-only decorator passes it through. A backend with no such listing
// (Outlook) does not implement it, and the test send is the only check
// there.
type SendAsLister interface {
	SendAsAddresses() ([]string, error)
}

// SendAsListerFor returns the SendAsLister behind c, looking through the
// CheckingMailClient and ReadOnlyMailClient decorators. The decorators
// themselves implement SendAsAddresses (below), so a plain type assertion
// on them would claim every backend lists its send-as addresses; looking
// through them is what tells a backend that lists them from one that does
// not.
func SendAsListerFor(c MailClient) (SendAsLister, bool) {
	for c != nil {
		switch v := c.(type) {
		case *CheckingMailClient:
			c = v.Delegate
		case *ReadOnlyMailClient:
			c = v.Delegate
		default:
			lister, ok := c.(SendAsLister)
			return lister, ok
		}
	}
	return nil, false
}

// SendAsListed reports whether addr is in list, exactly or through a
// "*@domain" wildcard entry. The comparison ignores case.
func SendAsListed(list []string, addr string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
	domain := ""
	if at := strings.LastIndex(addr, "@"); at >= 0 {
		domain = addr[at+1:]
	}
	for _, entry := range list {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == addr {
			return true
		}
		if domain != "" && entry == "*@"+domain {
			return true
		}
	}
	return false
}

// SendAsAddresses delegates through the read-only decorator: listing the
// server's send-as addresses changes nothing on it.
func (r *ReadOnlyMailClient) SendAsAddresses() ([]string, error) {
	return delegateSendAsAddresses(r.Delegate)
}

// SendAsAddresses delegates through the checking decorator, which adds no
// cache bookkeeping to a listing.
func (c *CheckingMailClient) SendAsAddresses() ([]string, error) {
	return delegateSendAsAddresses(c.Delegate)
}

func delegateSendAsAddresses(delegate MailClient) ([]string, error) {
	if lister, ok := SendAsListerFor(delegate); ok {
		return lister.SendAsAddresses()
	}
	return nil, fmt.Errorf("this backend does not list its send-as addresses")
}
