package email

import (
	"mime"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/sarielhp/feral/terminal"

	"github.com/mattn/go-runewidth"
)

// DecDecode is DecodeHeader, kept for its callers: the TUI's detail view, its
// LLM summary overlay, its reply-compose subject, and email/reply.go's reply
// composition. It was a second decode path of its own, with no charset
// reader, so a Subject or From in ISO-8859-2 reached a reply as
// "Re: =?ISO-8859-2?Q?...?=".
func DecDecode(dec *mime.WordDecoder, v string) string {
	return DecodeHeader(dec, v)
}

// FormatSender returns the display name from a From header, or the bare address
// when the header has no name.
func FormatSender(fromRaw string) string {
	name, email := parseSenderInfo(fromRaw)
	if name != "" {
		return name
	}
	return email
}

// FormatSenderVerbose returns "Name <address>" from a From header, or just the
// address when the header has no name.
func FormatSenderVerbose(fromRaw string) string {
	name, email := parseSenderInfo(fromRaw)
	if name != "" {
		return name + " <" + email + ">"
	}
	return email
}

// parseSenderInfo splits a From-style header into a display name and an
// address. Both are stripped of terminal escapes: the header was stripped when
// it was decoded, but net/mail decodes RFC 2047 words in a display name again,
// so a name encoded twice reached the terminal as raw escape sequences.
func parseSenderInfo(fromHeader string) (name string, email string) {
	addr, err := ParseAddress(fromHeader)
	if err == nil && addr != nil {
		return displayName(addr.Name), strings.ToLower(displayName(addr.Address))
	}
	return "", strings.ToLower(displayName(fromHeader))
}

// displayName is a parsed address part as it may be shown: trimmed, with
// no terminal escapes, no line break (a name can carry an encoded CR or LF
// into the sender column) and no explicit bidi controls.
func displayName(s string) string {
	return SanitizeLine(strings.TrimSpace(s))
}

// FormatRecipient returns the display name from a To header, or the bare
// address when it has none, and "" when the header is empty. Only the first
// recipient is shown: a listing of a Sent folder gives this the width of a
// sender name, and a message sent to several people must still read as one row.
func FormatRecipient(toRaw string) string {
	name, addr := firstRecipient(toRaw)
	if name != "" {
		return name
	}
	return addr
}

// FormatRecipientVerbose returns "Name <address>" for a To header's first
// recipient, or just the address when it has no name.
func FormatRecipientVerbose(toRaw string) string {
	name, addr := firstRecipient(toRaw)
	if name != "" {
		return name + " <" + addr + ">"
	}
	return addr
}

func firstRecipient(toRaw string) (name, email string) {
	toRaw = strings.TrimSpace(toRaw)
	if toRaw == "" {
		return "", ""
	}
	if addrs, err := ParseAddresses(toRaw); err == nil && len(addrs) > 0 {
		return displayName(addrs[0].Name), strings.ToLower(displayName(addrs[0].Address))
	}
	return parseSenderInfo(toRaw)
}

// RecipientMarker prefixes the recipient in a sender column, so a Sent-folder
// row reads as a destination rather than a source.
const RecipientMarker = "→ "

// SenderColumn is what a listing shows in its sender column: the recipient of a
// message the account's owner wrote, marked so the address is not mistaken for
// the sender, and the sender for everything else. A message with no To header
// falls back to its sender rather than showing an empty column.
func (e Email) SenderColumn(verbose bool) string {
	if e.IsAuthored && e.ToRaw != "" {
		if verbose {
			return RecipientMarker + FormatRecipientVerbose(e.ToRaw)
		}
		return RecipientMarker + FormatRecipient(e.ToRaw)
	}
	if verbose {
		return FormatSenderVerbose(e.FromRaw)
	}
	return FormatSender(e.FromRaw)
}

// ParseSenderInfo splits a From header into its display name and its lowercased
// address, returning an empty name when the header has none.
func ParseSenderInfo(fromHeader string) (name string, email string) {
	return parseSenderInfo(fromHeader)
}

// SenderColumnForm is SenderColumn in one of the list views' sender forms:
// "name" (and ""), today's SenderColumn(false); "short", the name when the
// header has one and otherwise the address's local part followed by "@…";
// "address", the bare address always. An authored message applies the form
// to its recipient, keeping the recipient marker, as SenderColumn does.
func (e Email) SenderColumnForm(form string) string {
	switch form {
	case "address":
		marker, _, addr := e.senderColumnParts()
		return marker + addr
	case "short":
		marker, name, addr := e.senderColumnParts()
		if name != "" {
			return marker + name
		}
		return marker + shortAddress(addr)
	default:
		return e.SenderColumn(false)
	}
}

// senderColumnParts is the name and lowercased address SenderColumn shows,
// with the marker ahead of a recipient's: the recipient of an authored
// message, else its sender.
func (e Email) senderColumnParts() (marker, name, addr string) {
	if e.IsAuthored && e.ToRaw != "" {
		n, a := firstRecipient(e.ToRaw)
		return RecipientMarker, n, a
	}
	n, a := parseSenderInfo(e.FromRaw)
	return "", n, a
}

// shortAddress is addr's local part followed by "@…": the domain a narrow
// sender column cannot show. An address with no local part, or no "@" at
// all, is returned as it is.
func shortAddress(addr string) string {
	local, _, found := strings.Cut(addr, "@")
	if !found || local == "" {
		return addr
	}
	return local + "@…"
}

// WrapText reflows text and wraps it to width columns, keeping each line's quote
// prefix; a non-positive width returns text unchanged.
func WrapText(text string, width int) string {
	if width <= 0 {
		return text
	}
	text = ReflowParagraphs(text)
	var lines []string
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	for _, l := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimRight(l, " \t\r")
		if strings.TrimSpace(trimmed) == "" {
			lines = append(lines, "")
			continue
		}
		qPrefix := ExtractQuotePrefix(trimmed)
		if qPrefix != "" {
			lines = append(lines, WrapQuotedLine(trimmed, qPrefix, width)...)
			continue
		}
		lines = append(lines, wrapWords(trimmed, width))
	}
	return strings.Join(lines, "\n")
}

func truncateWord(word string, maxLen int) string {
	if strings.Contains(word, "\x1b") {
		return word
	}
	return runewidth.Truncate(word, maxLen, "")
}

// wrapWords wraps an unquoted line to maxLen columns, as WrapQuotedLine wraps a
// quoted one: a word wider than the line -- a meeting link in an invitation,
// a URL in a text attachment -- is broken across lines. It used to be cut to
// the width when another word preceded it, losing its end, and to overflow
// the pane when it began the line, where the viewport cropped it.
func wrapWords(s string, maxLen int) string {
	return strings.Join(WrapQuotedLine(s, "", maxLen), "\n")
}

// CountQuoteDepth returns how many '>' quoting markers appear in the first 21
// runes of a line.
func CountQuoteDepth(line string) int {
	runes := []rune(line)
	count := 0
	for i, r := range runes {
		if i > 20 {
			break
		}
		if r == '>' {
			count++
		}
	}
	return count
}

// IsASCIIDivider checks if a line is an ASCII separator line made of underscores, dashes, equals, etc.
func IsASCIIDivider(line string) bool {
	trimmed := strings.TrimSpace(line)
	runes := []rune(trimmed)
	if len(runes) < 4 {
		return false
	}
	first := runes[0]
	if first == '_' || first == '-' || first == '=' || first == '~' || first == '*' || first == '─' {
		isAllSame := true
		for _, r := range runes {
			if r != first && r != ' ' {
				isAllSame = false
				break
			}
		}
		if isAllSame {
			return true
		}
	}
	if strings.HasPrefix(trimmed, "-::~") || strings.HasPrefix(trimmed, "~~//~~") || strings.HasPrefix(trimmed, "__//__") {
		return true
	}
	return false
}

var reJoinMeeting = regexp.MustCompile(`(?i)(Join(?:\s+with\s+Google\s+Meet|\s+Zoom\s+Meeting|\s+Microsoft\s+Teams\s+Meeting)?)\s*(:?)\s*\n\s*(https?://\S+)`)

// CleanMeetingText collapses redundant newlines between 'Join' labels and URLs.
// CleanMeetingText strips the boilerplate a meeting invite wraps its body in.
func CleanMeetingText(rawBody string) string {
	return reJoinMeeting.ReplaceAllString(rawBody, "$1: $3")
}

// ExtractQuotePrefix extracts the leading quote markers (e.g. "> ", ">> ", "> > ") from a line.
func ExtractQuotePrefix(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	if !strings.HasPrefix(trimmed, ">") {
		return ""
	}
	var sb strings.Builder
	runes := []rune(trimmed)
	i := 0
	for i < len(runes) && (runes[i] == '>' || runes[i] == ' ' || runes[i] == '\t') {
		sb.WriteRune(runes[i])
		i++
	}
	p := sb.String()
	if !strings.HasSuffix(p, " ") {
		p += " "
	}
	return p
}

// WrapQuotedLine wraps one quoted line, repeating its quote prefix.
func WrapQuotedLine(trimmed, qPrefix string, width int) []string {
	bodyPart := strings.TrimPrefix(strings.TrimLeft(trimmed, " \t"), strings.TrimRight(qPrefix, " "))
	words := strings.Fields(bodyPart)
	if len(words) == 0 {
		// A lone quote marker is the blank line between quoted paragraphs;
		// dropped, the paragraphs above and below it ran together.
		return []string{strings.TrimRight(qPrefix, " ")}
	}
	prefixW := VisibleStringWidth(qPrefix)
	effectiveWidth := max(10, width-prefixW)
	var lines []string
	var sb strings.Builder
	curW := 0

	for _, word := range words {
		wLen := VisibleStringWidth(word)
		// A word wider than the pane -- a URL where the terminal has no
		// hyperlinks -- is broken across lines; the viewport would otherwise
		// crop it and lose its end. A word carrying an escape is a link
		// already shortened to fit, and splitting it would break the link.
		if wLen > effectiveWidth && !strings.Contains(word, "\x1b") {
			room := 0
			if sb.Len() > 0 {
				room = effectiveWidth - curW - 1
			}
			pieces := splitByWidth(word, room, effectiveWidth)
			if pieces[0] != "" {
				sb.WriteByte(' ')
				sb.WriteString(pieces[0])
			}
			for _, piece := range pieces[1:] {
				if sb.Len() > 0 {
					lines = append(lines, qPrefix+sb.String())
					sb.Reset()
				}
				sb.WriteString(piece)
			}
			curW = VisibleStringWidth(sb.String())
			continue
		}
		if sb.Len() == 0 {
			sb.WriteString(word)
			curW = wLen
			continue
		}
		if curW+1+wLen > effectiveWidth {
			lines = append(lines, qPrefix+sb.String())
			sb.Reset()
			sb.WriteString(word)
			curW = wLen
			continue
		}
		sb.WriteByte(' ')
		sb.WriteString(word)
		curW += 1 + wLen
	}
	if sb.Len() > 0 {
		lines = append(lines, qPrefix+sb.String())
	}
	return lines
}

// splitByWidth cuts word into pieces no wider than width, except the first,
// which fills the room left on the current line. Less room than a few
// characters is not worth using, so the first piece is then empty. The cuts
// are terminal.Cut's, in a loop: measured rune by rune, a joined emoji
// counts its joiner and its neighbours separately and is cut in half.
func splitByWidth(word string, room, width int) []string {
	var pieces []string
	limit := room
	if limit < 8 {
		pieces = append(pieces, "")
		limit = width
	}
	for rest := word; ; {
		head, tail := terminal.Cut(rest, limit)
		head, tail = avoidLeadingClosingPunct(head, tail)
		pieces = append(pieces, head)
		if tail == "" {
			return pieces
		}
		rest, limit = tail, width
	}
}

// closingPunctAtLineStart are the fullwidth closing punctuation a line
// must never start with (kinsoku): "。" and its fellows belong to the
// line they close, so a break that would open with one moves earlier.
const closingPunctAtLineStart = "。、，．！？）」』】"

// startsWithClosingPunct reports whether s opens with closing punctuation.
func startsWithClosingPunct(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return r != utf8.RuneError && strings.ContainsRune(closingPunctAtLineStart, r)
}

// avoidLeadingClosingPunct moves a break one grapheme earlier while
// the line after it would start with closing punctuation: the last
// grapheme of head opens tail instead, whole -- a grapheme is never
// split. A head of one grapheme cannot give one up and keep the caller
// advancing, so the break stands there.
func avoidLeadingClosingPunct(head, tail string) (string, string) {
	for startsWithClosingPunct(tail) {
		start := lastGraphemeStart(head)
		if start <= 0 {
			break
		}
		head, tail = head[:start], head[start:]+tail
	}
	return head, tail
}

// lastGraphemeStart is the byte index where s's last grapheme cluster
// begins, or 0 when s holds at most one.
func lastGraphemeStart(s string) int {
	last := 0
	for rest := s; rest != ""; {
		cluster, next, _, _ := uniseg.FirstGraphemeClusterInString(rest, -1)
		if next == "" {
			return last
		}
		last += len(cluster)
		rest = next
	}
	return last
}
