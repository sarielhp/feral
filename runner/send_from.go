package runner

import (
	"fmt"
	"net/mail"
	"strings"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
)

// verifiedFromHeader is the From header for a message sent from acc as the
// bare address chosen (empty means the primary send address). A chosen
// address must be one of the account's FromAddresses -- its primary or a
// send-as address, verified or listed by the server -- and anything else
// is refused before any request is made, naming how to add it. A send-as
// address sends under its given name when it has one, else the account's
// sender name.
func verifiedFromHeader(acc cfg_acc.AccountConfig, chosen string) (formatted, canonical string, err error) {
	chosen = strings.TrimSpace(chosen)
	if chosen == "" {
		return accountFromHeader(acc), acc.GetSendAddress(), nil
	}
	parsed, parseErr := email.ParseAddress(chosen)
	bare := chosen
	if parseErr == nil {
		bare = parsed.Address
	}
	for _, cand := range acc.FromAddresses() {
		if !strings.EqualFold(cand, bare) {
			continue
		}
		name := acc.GetSenderName()
		if sa, ok := acc.SendAsFor(cand); ok && sa.Name != "" {
			name = sa.Name
		}
		return email.FormatAddress(name, cand), cand, nil
	}
	return "", "", fmt.Errorf("%s is not a send-as address of %s; add it with feral account send-as import or send-as add", bare, acc.Name)
}

// replySendAsAddress is the send-as address a reply to a message with
// these headers goes out as: the first of the account's send-as
// addresses named by To, then Cc, then Delivered-To -- the addresses the
// original was sent to. "" when none of them is one.
func replySendAsAddress(acc cfg_acc.AccountConfig, hdr mail.Header) string {
	for _, name := range []string{"To", "Cc", "Delivered-To"} {
		addrs, err := email.ParseAddresses(hdr.Get(name))
		if err != nil {
			continue
		}
		bare := make([]string, 0, len(addrs))
		for _, a := range addrs {
			bare = append(bare, a.Address)
		}
		if sa, ok := acc.SendAsAmong(bare); ok {
			return sa.Address
		}
	}
	return ""
}

// replyFromHeader is a reply's From header: an explicit --from wins, else
// the send-as address the original was sent to, else the primary address.
func replyFromHeader(acc cfg_acc.AccountConfig, hdr mail.Header, explicit string) (string, error) {
	chosen := strings.TrimSpace(explicit)
	if chosen == "" {
		chosen = replySendAsAddress(acc, hdr)
	}
	formatted, _, err := verifiedFromHeader(acc, chosen)
	return formatted, err
}
