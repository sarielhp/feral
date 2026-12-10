package email

import (
	"bytes"
	"fmt"
	"maps"
	"mime"
	"net/mail"
	"strings"
)

// ReplyDetails contains pre-computed headers and quoted body for replying to an email.
type ReplyDetails struct {
	To         string
	Cc         []string
	Subject    string
	InReplyTo  string
	References string
	QuotedBody string
}

// BuildReplyDetails extracts reply headers and quotes the original message.
//
// authored says the original is a message the user wrote -- it was read from a
// Sent folder. A reply to one's own mail goes to the people it was sent to, not
// back to oneself, so authored selects the original To as the target; the
// original Cc becomes the reply's Cc on a group reply. own is the set of the
// user's own addresses, lower-cased (OwnSet); none of them is copied onto the
// Cc of a group reply.
func BuildReplyDetails(orig *mail.Message, own map[string]bool, groupReply, authored bool) ReplyDetails {
	if orig == nil {
		return ReplyDetails{}
	}

	toAddress, cc := ReplyRecipients(orig, own, groupReply, authored)

	dec := new(mime.WordDecoder)
	subject := DecDecode(dec, orig.Header.Get("Subject"))
	subject = formatReplySubject(subject)

	msgID := strings.TrimSpace(orig.Header.Get("Message-ID"))
	origRefs := strings.TrimSpace(orig.Header.Get("References"))
	references := msgID
	if origRefs != "" {
		references = origRefs + " " + msgID
	}

	return ReplyDetails{
		To:         toAddress,
		Cc:         cc,
		Subject:    subject,
		InReplyTo:  msgID,
		References: references,
		QuotedBody: FormatReplyQuote(orig),
	}
}

// ReplyRecipients is the To and Cc of a reply, each address in the form a
// person reads and types (DisplayAddressList): a name decoded, never the
// =?UTF-8?Q?...?= it arrived as. A reply to the user's own mail -- authored,
// read from a Sent folder -- addresses the people it was sent to; any other
// reply addresses Reply-To, else the sender. Only a group reply has a Cc: to
// the user's own mail the original Cc, to received mail the original's other
// recipients; neither holds an address the user owns (own, lower-cased) or
// one already in the To.
func ReplyRecipients(orig *mail.Message, own map[string]bool, groupReply, authored bool) (string, []string) {
	raw := ""
	if authored {
		raw = orig.Header.Get("To")
	}
	if strings.TrimSpace(raw) == "" {
		raw = orig.Header.Get("Reply-To")
	}
	if strings.TrimSpace(raw) == "" {
		raw = orig.Header.Get("From")
	}
	to := DisplayAddressList(raw)
	switch {
	case !groupReply:
		return to, nil
	case authored:
		return to, BuildAuthoredReplyCC(orig, own)
	}
	return to, BuildGroupReplyCC(orig, to, own)
}

// formatReplySubject ensures the subject starts with "Re: ".
func formatReplySubject(subj string) string {
	trimmed := strings.TrimSpace(subj)
	if trimmed == "" {
		return "Re: "
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "re:") {
		return trimmed
	}
	return "Re: " + trimmed
}

// FormatReplyQuote formats the plain-text body of the original message into a standard quote.
func FormatReplyQuote(orig *mail.Message) string {
	bodyText, err := ExtractPlainBodyText(orig)
	if err != nil || strings.TrimSpace(bodyText) == "" {
		return ""
	}

	bodyText = strings.ReplaceAll(bodyText, "\r\n", "\n")
	bodyText = strings.ReplaceAll(bodyText, "\r", "\n")

	dec := new(mime.WordDecoder)
	origFrom := SanitizeLine(DecDecode(dec, orig.Header.Get("From")))
	origDate := SanitizeLine(orig.Header.Get("Date"))

	var buf bytes.Buffer
	switch {
	case origDate != "" && origFrom != "":
		fmt.Fprintf(&buf, "On %s, %s wrote:\n", origDate, origFrom)
	case origFrom != "":
		fmt.Fprintf(&buf, "%s wrote:\n", origFrom)
	default:
		buf.WriteString("Quoted message:\n")
	}

	lines := strings.Split(strings.TrimSpace(bodyText), "\n")
	for _, line := range lines {
		fmt.Fprintf(&buf, "> %s\n", line)
	}

	return buf.String()
}

// OwnSet returns the lower-cased set of the given addresses, skipping blanks:
// the form of the user's own addresses the reply builders take.
func OwnSet(addrs ...string) map[string]bool {
	own := make(map[string]bool, len(addrs))
	for _, a := range addrs {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
			own[a] = true
		}
	}
	return own
}

// BuildGroupReplyCC is the Cc list for a group reply to received mail: every
// address in the original To and Cc, except the user's own addresses (own,
// lower-cased) and toAddress, which is the reply's To.
func BuildGroupReplyCC(origMsg *mail.Message, toAddress string, own map[string]bool) []string {
	seen := maps.Clone(own)
	if seen == nil {
		seen = map[string]bool{}
	}
	if addrs, err := ParseAddresses(toAddress); err == nil {
		for _, a := range addrs {
			seen[strings.ToLower(a.Address)] = true
		}
	} else if toAddress != "" {
		seen[strings.ToLower(strings.TrimSpace(toAddress))] = true
	}
	var cc []string
	for _, hdr := range []string{origMsg.Header.Get("To"), origMsg.Header.Get("Cc")} {
		cc = append(cc, recipientsExcluding(hdr, seen)...)
	}
	return cc
}

// BuildAuthoredReplyCC is the Cc list for a group reply to a message the user
// wrote: the original Cc, minus the user's own addresses. The original To is
// not copied -- it is the reply's To -- and neither are addresses the user
// owns, which would mail the message back to its sender. The seen set is
// therefore seeded with the reply's To addresses (the original To), so
// nobody is in both To and Cc of the reply.
func BuildAuthoredReplyCC(origMsg *mail.Message, own map[string]bool) []string {
	seen := maps.Clone(own)
	if seen == nil {
		seen = map[string]bool{}
	}
	_ = recipientsExcluding(origMsg.Header.Get("To"), seen)
	return recipientsExcluding(origMsg.Header.Get("Cc"), seen)
}

// recipientsExcluding parses a header's address list and drops any address in
// seen (lower-cased), keeping the rest in the form a person reads and types
// (FormatAddress, the name decoded). Every address kept is
// added to seen, so a caller walking several headers gets each address once;
// seen may be nil.
func recipientsExcluding(header string, seen map[string]bool) []string {
	if header == "" {
		return nil
	}
	if seen == nil {
		seen = map[string]bool{}
	}
	recips, salvaged := replyRecipientList(header)
	var out []string
	for _, recip := range recips {
		if salvaged && !recipientParses(recip) {
			continue
		}
		key := strings.ToLower(recip.Address)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, FormatAddress(recip.Name, recip.Address))
	}
	return out
}

// replyRecipientList is recipientsExcluding's parse of a header: the whole
// list when it parses, else the per-entry salvage ParseRecipientList
// applies, reported as salvaged so the caller keeps only the entries that
// parse on their own instead of losing every recipient beside one
// malformed entry.
func replyRecipientList(header string) ([]ParsedRecipient, bool) {
	addrs, err := ParseAddresses(header)
	if err == nil {
		out := make([]ParsedRecipient, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, ParsedRecipient{
				Name:    displayName(a.Name),
				Address: displayName(a.Address),
			})
		}
		return out, false
	}
	return ParseRecipientList(nil, header), true
}

// recipientParses reports whether one salvaged recipient parses as an
// address on its own: the fallback ParseRecipientList keeps malformed
// entries as bare text ("garbage", the address out of "<bad>"), and a
// reply's Cc must not copy those onto a new message.
func recipientParses(recip ParsedRecipient) bool {
	if recip.Address == "" {
		return false
	}
	_, err := ParseAddresses(FormatAddress(recip.Name, recip.Address))
	return err == nil
}
