package jmap

import (
	"bytes"
	"context"
	"fmt"
	"net/mail"
	"strings"

	mailemail "github.com/sarielhp/feral/email"

	"git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/identity"
)

// getIdentities is the account's JMAP identities, as the server lists them.
func (c *client) getIdentities() ([]*identity.Identity, error) {
	req := &jmap.Request{}
	req.Invoke(&identity.Get{
		Account: c.accID,
	})
	resp, err := executeJMAPOpWithRetry(context.Background(), "get identity", func() (*jmap.Response, error) {
		return c.client.Do(req)
	})
	if err != nil {
		return nil, err
	}
	// A method-level error is not "no identity found for this address":
	// the server never answered the question.
	if err := methodOutcomeError(resp, "Identity/get", (*identity.GetResponse)(nil)); err != nil {
		return nil, err
	}
	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*identity.GetResponse); ok {
			return r.List, nil
		}
	}
	return nil, nil
}

// getIdentityID picks the submission identity for a message sent from
// fromAddr. The account's primary send address keeps the historical
// behaviour exactly: its identity if listed, else the first identity. Any
// other address is a send-as address and must match an identity exactly
// (case-insensitive) or a wildcard identity "*@domain" of its domain;
// there is no fallback to another identity, which would send the message
// as somebody else.
func (c *client) getIdentityID(fromAddr string) (jmap.ID, error) {
	identities, err := c.getIdentities()
	if err != nil {
		return "", err
	}
	primary := c.account.GetSendAddress()
	target := strings.TrimSpace(fromAddr)
	if target == "" {
		target = primary
	}
	if strings.EqualFold(target, primary) {
		for _, ident := range identities {
			if strings.EqualFold(ident.Email, target) {
				return ident.ID, nil
			}
		}
		if len(identities) > 0 {
			return identities[0].ID, nil
		}
		return "", fmt.Errorf("no identity found for address %s", primary)
	}
	if id, ok := matchSendAsIdentity(identities, target); ok {
		return id, nil
	}
	return "", fmt.Errorf("no JMAP identity for send-as address %s: the server lists no identity for it; add it in Fastmail (Settings -> Sending identities) or send from the account's primary address", target)
}

// matchSendAsIdentity returns the identity for a send-as address: an exact
// match first, then a wildcard "*@domain" identity of its domain.
func matchSendAsIdentity(identities []*identity.Identity, addr string) (jmap.ID, bool) {
	for _, ident := range identities {
		if strings.EqualFold(ident.Email, addr) {
			return ident.ID, true
		}
	}
	domain := ""
	if at := strings.LastIndex(addr, "@"); at >= 0 {
		domain = addr[at+1:]
	}
	if domain == "" {
		return "", false
	}
	for _, ident := range identities {
		if strings.EqualFold(ident.Email, "*@"+domain) {
			return ident.ID, true
		}
	}
	return "", false
}

// SendAsAddresses lists every identity's email, wildcards kept as
// "*@domain": the addresses this server allows the account to send as.
func (c *client) SendAsAddresses() ([]string, error) {
	if err := c.init(); err != nil {
		return nil, err
	}
	identities, err := c.getIdentities()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(identities))
	for _, ident := range identities {
		if email := strings.TrimSpace(ident.Email); email != "" {
			out = append(out, email)
		}
	}
	return out, nil
}

// messageFromAddress is the From address of a raw message, parsed as mail
// that arrived is parsed. A message with no From (a retry of one built
// before From was required) sends as the account's primary address, as it
// always has.
func (c *client) messageFromAddress(rawBytes []byte) (string, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(rawBytes))
	if err != nil {
		return "", fmt.Errorf("parsing message From: %w", err)
	}
	from := strings.TrimSpace(msg.Header.Get("From"))
	if from == "" {
		return c.account.GetSendAddress(), nil
	}
	addr, err := mailemail.ParseAddress(from)
	if err != nil {
		return "", fmt.Errorf("parsing message From %q: %w", from, err)
	}
	return addr.Address, nil
}
