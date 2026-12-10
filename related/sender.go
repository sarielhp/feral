package related

import (
	"strings"

	"github.com/sarielhp/feral/email"
)

// SenderAddress is the bare address a From header names, lower-cased:
// parsed with email.ParseAddress, so display names and case never take
// part in the comparison. A header that will not parse falls back to the
// address in angle brackets, then to a lone token holding an "@"; a
// header naming no address at all yields "".
func SenderAddress(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if addr, err := email.ParseAddress(raw); err == nil && addr != nil {
		return strings.ToLower(addr.Address)
	}
	if lo := strings.Index(raw, "<"); lo >= 0 {
		if rel := strings.Index(raw[lo+1:], ">"); rel > 0 {
			return strings.ToLower(strings.TrimSpace(raw[lo+1 : lo+1+rel]))
		}
	}
	if strings.Contains(raw, "@") && !strings.ContainsAny(raw, " \t") {
		return strings.ToLower(raw)
	}
	return ""
}

// SenderOf is the seed's sender as SenderAddress reads it, falling back
// to the bare FromEmail a summary carries when the raw header does not
// parse. "" when the seed names no sender.
func SenderOf(e *email.Email) string {
	if e == nil {
		return ""
	}
	if addr := SenderAddress(e.FromRaw); addr != "" {
		return addr
	}
	if addr := strings.ToLower(strings.TrimSpace(e.FromEmail)); strings.Contains(addr, "@") {
		return addr
	}
	return ""
}

// MatchesSender reports whether m belongs to sender's side of a
// conversation: m is from sender, or m is from one of the owner's own
// addresses and is addressed (To, Cc or Bcc) to sender. Addresses compare
// case-insensitively, by address only, parsed with email.ParseAddresses.
// own's keys are matched case-insensitively, as cfg_g.Config.OwnAddresses
// already lower-cases them.
func MatchesSender(m CachedMessage, sender string, own map[string]bool) bool {
	sender = SenderAddress(sender)
	if sender == "" {
		return false
	}
	from := SenderAddress(m.Email.FromRaw)
	if from == "" {
		from = strings.ToLower(strings.TrimSpace(m.Email.FromEmail))
	}
	if from == sender {
		return true
	}
	if !isOwn(from, own) {
		return false
	}
	return addressedTo(m, sender)
}

func isOwn(from string, own map[string]bool) bool {
	if from == "" {
		return false
	}
	for addr := range own {
		if strings.EqualFold(addr, from) {
			return true
		}
	}
	return false
}

// addressedTo reports whether any recipient header of m names sender. A
// header that will not parse as a list is tried entry by entry, so one
// malformed recipient does not lose the rest.
func addressedTo(m CachedMessage, sender string) bool {
	for _, hdr := range []string{m.Email.ToRaw, m.Email.CcRaw, m.Bcc} {
		if headerNames(hdr, sender) {
			return true
		}
	}
	return false
}

func headerNames(hdr, sender string) bool {
	if strings.TrimSpace(hdr) == "" {
		return false
	}
	if addrs, err := email.ParseAddresses(hdr); err == nil {
		for _, a := range addrs {
			if a != nil && strings.EqualFold(a.Address, sender) {
				return true
			}
		}
		return false
	}
	for _, entry := range email.SplitAddressList(hdr) {
		if SenderAddress(entry) == sender {
			return true
		}
	}
	return false
}
