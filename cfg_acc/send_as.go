package cfg_acc

import (
	"strings"
)

// NormalizeSendAsAddress is addr as SendAsAddress.Address stores it: the
// bare address, trimmed and lower-cased.
func NormalizeSendAsAddress(addr string) string {
	return strings.ToLower(strings.TrimSpace(addr))
}

// FromAddresses are the addresses this account may send from: the primary
// send address first, then each send-as address, with no
// duplicates (compared case-insensitively). An empty primary contributes
// nothing.
func (acc AccountConfig) FromAddresses() []string {
	var out []string
	seen := map[string]bool{}
	add := func(addr string) {
		addr = strings.TrimSpace(addr)
		key := strings.ToLower(addr)
		if addr == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, addr)
	}
	add(acc.GetSendAddress())
	for _, sa := range acc.SendAs {
		add(sa.Address)
	}
	return out
}

// SendAsFor returns the send-as entry for addr (case-insensitive,
// surrounding space ignored), and whether there is one. The primary send
// address is not a send-as entry and never matches here.
func (acc AccountConfig) SendAsFor(addr string) (SendAsAddress, bool) {
	want := NormalizeSendAsAddress(addr)
	if want == "" {
		return SendAsAddress{}, false
	}
	for _, sa := range acc.SendAs {
		if NormalizeSendAsAddress(sa.Address) == want {
			return sa, true
		}
	}
	return SendAsAddress{}, false
}

// SendAsAmong returns the first send-as entry any of addrs names,
// in the order given.
func (acc AccountConfig) SendAsAmong(addrs []string) (SendAsAddress, bool) {
	for _, addr := range addrs {
		if sa, ok := acc.SendAsFor(addr); ok {
			return sa, true
		}
	}
	return SendAsAddress{}, false
}
