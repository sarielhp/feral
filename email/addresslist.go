package email

import (
	"encoding/base64"
	"fmt"
	"mime"
	"net/mail"
	"strings"
)

// addressSpecials are the characters that make a display name unusable as a
// bare phrase in an address (RFC 5322 §3.2.3), so the name must be quoted.
// The period is left out: "Harvest H." is common and every parser in use
// accepts it unquoted.
const addressSpecials = `()<>[]:;@\,"`

// FormatAddress is a recipient as a person types it: `Name <addr>`, the name
// quoted when it holds a special such as the comma in "Doe, Alice", or the
// bare address when there is no name. Non-ASCII names stay as written; the
// backend encodes headers when the message is sent.
func FormatAddress(name, addr string) string {
	name = strings.TrimSpace(name)
	if addr == "" {
		return ""
	}
	if name == "" {
		return formatAddrSpec(addr)
	}
	if strings.ContainsAny(name, addressSpecials) {
		name = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
	}
	return name + " <" + formatAddrSpec(addr) + ">"
}

// formatAddrSpec is an address as it goes in a header: its local part quoted
// when the part holds an address special, so "a,b"@example.com (whose
// address, as a parser returns it, is a,b@example.com) stays one recipient
// instead of splitting at the comma. An address with no '@', or one already
// quoted, is left as written.
func formatAddrSpec(addr string) string {
	at := strings.LastIndex(addr, "@")
	if at <= 0 || at == len(addr)-1 {
		return addr
	}
	local, domain := addr[:at], addr[at+1:]
	if len(local) >= 2 && local[0] == '"' && local[len(local)-1] == '"' {
		return addr
	}
	if !localNeedsQuotes(local) {
		return addr
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(local)
	return `"` + escaped + `"@` + domain
}

func localNeedsQuotes(local string) bool {
	if strings.ContainsAny(local, addressSpecials+" ") {
		return true
	}
	return strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..")
}

// addressParser parses address headers as they arrive: an RFC 2047 name is
// decoded in any charset the ianaindex knows. net/mail's own parser knows only
// UTF-8, ISO-8859-1 and US-ASCII, and refuses the whole header for any other --
// a Croatian name in ISO-8859-2 lost every recipient beside it.
var addressParser = mail.AddressParser{WordDecoder: &mime.WordDecoder{CharsetReader: defaultCharsetReader}}

// ParseAddresses parses an address header as it arrived. The header is parsed
// before it is decoded, so a comma inside an encoded name ("Žužić, Đurđica")
// stays inside the name; a header that will not parse so is decoded first
// and parsed again, which is what a header with raw 8-bit text needs.
func ParseAddresses(hdr string) ([]*mail.Address, error) {
	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return nil, nil
	}
	addrs, err := addressParser.ParseList(addressSafeWords(hdr))
	if err == nil {
		return addrs, nil
	}
	if decoded, derr := addressParser.ParseList(decodeHeaderRaw(nil, hdr)); derr == nil {
		return decoded, nil
	}
	return nil, err
}

// ParseAddress is ParseAddresses for a header that names one address, such
// as a From: one, else an error, as mail.ParseAddress.
func ParseAddress(hdr string) (*mail.Address, error) {
	addrs, err := ParseAddresses(hdr)
	if err != nil {
		return nil, err
	}
	if len(addrs) != 1 {
		return nil, fmt.Errorf("mail: %d addresses where one was expected", len(addrs))
	}
	return addrs[0], nil
}

// addressSafeWords is hdr with each encoded word that holds an address
// special -- a comma, a quote -- rewritten in B encoding, which holds none.
// RFC 2047 forbids them in a Q-encoded word inside a name, but mailers write
// them (Go's own mime.QEncoding among them): "=?UTF-8?q?Žužić,_Đurđica?=",
// whose comma net/mail takes for the end of an address. A word that does not
// decode is left for the parser to judge.
func addressSafeWords(hdr string) string {
	return encodedWordRegexp.ReplaceAllStringFunc(hdr, func(word string) string {
		if !strings.ContainsAny(word, addressSpecials) {
			return word
		}
		decoded, err := addressParser.WordDecoder.DecodeHeader(word)
		if err != nil {
			return word
		}
		// Built by hand: mime.BEncoding.Encode returns ASCII text
		// unencoded, and an ASCII comma then splits the address.
		return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(decoded)) + "?="
	})
}

// DisplayAddressList is an address header as a person reads and types it:
// each address `Name <addr>` with the name decoded (FormatAddress), joined by
// ", ". It is the form a reply's To and Cc are filled with, and a resumed
// draft's: the encoded form (=?UTF-8?Q?...?=) is unreadable there, and a
// plain decode would split "Žužić, Đurđica" at its comma. A header that does not
// parse is decoded as it stands. Terminal escapes are stripped.
func DisplayAddressList(hdr string) string {
	addrs, err := ParseAddresses(hdr)
	if err != nil || len(addrs) == 0 {
		// Unparseable, or a group of no one ("undisclosed-recipients:;"):
		// shown as written, which says more than an empty field.
		return SanitizeLine(DecodeHeader(nil, strings.TrimSpace(hdr)))
	}
	items := make([]string, 0, len(addrs))
	for _, a := range addrs {
		items = append(items, FormatAddress(displayName(a.Name), displayName(a.Address)))
	}
	return strings.Join(items, ", ")
}

// EncodeAddressList is an address header as it goes on the wire: each name
// that is not ASCII RFC 2047-encoded (RFC 5322 allows only ASCII in a header),
// a special in a name quoted. A list of ASCII is returned as written. An
// entry that does not parse is kept as typed: changing it would send the
// message somewhere the user did not write.
func EncodeAddressList(list string) string {
	if !isNonASCII(list) {
		return list
	}
	if addrs, err := mail.ParseAddressList(list); err == nil {
		return joinAddresses(addrs)
	}
	entries := SplitAddressList(list)
	for i, entry := range entries {
		if a, err := mail.ParseAddress(entry); err == nil {
			entries[i] = a.String()
		}
	}
	return strings.Join(entries, ", ")
}

func joinAddresses(addrs []*mail.Address) string {
	items := make([]string, len(addrs))
	for i, a := range addrs {
		items[i] = a.String()
	}
	return strings.Join(items, ", ")
}

// SplitAddressList splits a comma-separated recipient field into its trimmed,
// non-empty entries. A comma inside a quoted name or inside angle brackets is
// part of its entry, so `"Doe, Alice" <a@x>` stays one recipient.
func SplitAddressList(list string) []string {
	var out []string
	start := 0
	for _, sep := range addressSeparators(list) {
		out = appendEntry(out, list[start:sep])
		start = sep + 1
	}
	return appendEntry(out, list[start:])
}

// LastAddressStart is the byte offset where the last entry of a recipient
// field begins: just past the last separating comma, or 0.
func LastAddressStart(list string) int {
	seps := addressSeparators(list)
	if len(seps) == 0 {
		return 0
	}
	return seps[len(seps)-1] + 1
}

// addressSeparators are the offsets of the commas that separate entries:
// those outside a quoted name, an RFC 2047 encoded word, a parenthesised
// comment and angle brackets -- none of those commas separates recipients.
func addressSeparators(list string) []int {
	var seps []int
	quoted, angle := false, false
	commentDepth := 0
	for i := 0; i < len(list); i++ {
		c := list[i]
		if quoted {
			if c == '\\' {
				i++ // an escaped character inside quotes
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if commentDepth > 0 {
			switch c {
			case '\\':
				i++ // an escaped character inside a comment
			case '(':
				commentDepth++
			case ')':
				commentDepth--
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '(':
			commentDepth++
		case '<':
			angle = true
		case '>':
			angle = false
		case '=':
			if end, ok := encodedWordEnd(list, i); ok && !angle {
				i = end - 1 // loop increment steps past the encoded word
			}
		case ',':
			if !angle {
				seps = append(seps, i)
			}
		}
	}
	return seps
}

// encodedWordEnd is the offset just past the RFC 2047 encoded word starting
// at list[start] (a "=?" sequence), when the word is terminated by "?=".
// The word is read through its charset and encoding fields first -- the
// "?" before the encoding is followed by the encoding letter, and the "?"
// after it may be followed by an '=' starting the text's first =XX escape,
// so a plain search for "?=" would end the word there.
func encodedWordEnd(list string, start int) (int, bool) {
	if start+1 >= len(list) || list[start+1] != '?' {
		return 0, false
	}
	rest := list[start+2:]
	charsetEnd := strings.IndexByte(rest, '?')
	if charsetEnd <= 0 {
		return 0, false
	}
	rest = rest[charsetEnd+1:]
	encodingEnd := strings.IndexByte(rest, '?')
	if encodingEnd <= 0 {
		return 0, false
	}
	text := rest[encodingEnd+1:]
	idx := strings.Index(text, "?=")
	if idx < 0 {
		return 0, false
	}
	return start + 2 + charsetEnd + 1 + encodingEnd + 1 + idx + 2, true
}

func appendEntry(out []string, entry string) []string {
	if entry = strings.TrimSpace(entry); entry != "" {
		out = append(out, entry)
	}
	return out
}

// ParsedRecipient represents a parsed email address with name and address parts.
type ParsedRecipient struct {
	Name    string
	Address string
}

// ParseRecipientList parses a header containing one or more email addresses,
// decoding MIME-encoded words and handling malformed entries gracefully.
func ParseRecipientList(dec *mime.WordDecoder, hdr string) []ParsedRecipient {
	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return nil
	}
	addrs, err := ParseAddresses(hdr)
	if err == nil {
		out := make([]ParsedRecipient, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, ParsedRecipient{
				Name:    displayName(a.Name),
				Address: displayName(a.Address),
			})
		}
		return out
	}
	return parseRecipientListFallback(dec, hdr)
}

// parseRecipientListFallback salvages what it can from a header that does
// not parse as a list: the raw header is split into entries first and each
// entry decoded on its own, so a comma decoded out of a good recipient's
// encoded name cannot become a separator (splitting after a whole-header
// decode did exactly that). An entry that does not parse is kept as its
// fallback name and address, as ParseRecipientList has always done.
func parseRecipientListFallback(dec *mime.WordDecoder, hdr string) []ParsedRecipient {
	var out []ParsedRecipient
	for _, entry := range SplitAddressList(hdr) {
		if addrs, err := ParseAddresses(entry); err == nil && len(addrs) > 0 {
			for _, a := range addrs {
				out = append(out, ParsedRecipient{
					Name:    displayName(a.Name),
					Address: displayName(a.Address),
				})
			}
			continue
		}
		decoded := DecodeHeader(dec, entry)
		if a, err := mail.ParseAddress(decoded); err == nil && a != nil {
			out = append(out, ParsedRecipient{
				Name:    displayName(a.Name),
				Address: displayName(a.Address),
			})
			continue
		}
		name, addr := extractFallbackNameAndAddr(decoded)
		out = append(out, ParsedRecipient{Name: name, Address: addr})
	}
	return out
}

func extractFallbackNameAndAddr(entry string) (string, string) {
	entry = strings.TrimSpace(entry)
	start := strings.Index(entry, "<")
	end := strings.Index(entry, ">")
	if start != -1 && end > start {
		name := strings.Trim(strings.TrimSpace(entry[:start]), `"`)
		addr := strings.TrimSpace(entry[start+1 : end])
		return name, addr
	}
	return "", entry
}

// FormatAddressListNames formats recipient list hdr (e.g. CC/BCC) by showing
// only the display name of each person when available, falling back to their
// email address only when no name is present.
func FormatAddressListNames(dec *mime.WordDecoder, hdr string) string {
	recipients := ParseRecipientList(dec, hdr)
	if len(recipients) == 0 {
		return ""
	}
	names := make([]string, 0, len(recipients))
	for _, r := range recipients {
		if r.Name != "" {
			names = append(names, r.Name)
		} else if r.Address != "" {
			names = append(names, r.Address)
		}
	}
	return strings.Join(names, ", ")
}

// FormatAddressListVerbose formats recipient list hdr (e.g. To) showing both
// the display name and email address for each person (Name <email>, or just email).
func FormatAddressListVerbose(dec *mime.WordDecoder, hdr string) string {
	recipients := ParseRecipientList(dec, hdr)
	if len(recipients) == 0 {
		return ""
	}
	items := make([]string, 0, len(recipients))
	for _, r := range recipients {
		switch {
		case r.Name != "" && r.Address != "":
			items = append(items, r.Name+" <"+r.Address+">")
		case r.Name != "":
			items = append(items, r.Name)
		case r.Address != "":
			items = append(items, r.Address)
		}
	}
	return strings.Join(items, ", ")
}
