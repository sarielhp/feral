package email

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// reReferenceLine matches an entry of the link list under References, in
// the form w3m writes ("[3] https://...") or the titled form labelLinks
// makes of it (`[3]: https://... "Help"`): one link per line, never joined.
var reReferenceLine = regexp.MustCompile(`^\[\d+\]:?(\s|$)`)

func isBulletOrHeader(line string) bool {
	trimmed := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "+ ") || strings.HasPrefix(trimmed, "• ") {
		return true
	}
	for i, r := range trimmed {
		if r >= '0' && r <= '9' {
			continue
		}
		if i > 0 && (r == '.' || r == ')') && len(trimmed) > i+1 && (trimmed[i+1] == ' ' || trimmed[i+1] == '\t') {
			return true
		}
		break
	}
	if reReferenceLine.MatchString(trimmed) || IsASCIIDivider(line) {
		return true
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "from:") || strings.HasPrefix(lower, "to:") || strings.HasPrefix(lower, "date:") || strings.HasPrefix(lower, "subject:") || (strings.HasPrefix(lower, "on ") && strings.HasSuffix(trimmed, "wrote:")) || strings.HasPrefix(trimmed, "---") || strings.HasPrefix(trimmed, "___") {
		return true
	}
	return false
}

func getLeadingIndent(line string) int {
	indent := 0
loop:
	for _, r := range line {
		switch r {
		case ' ':
			indent++
		case '\t':
			indent += 4
		default:
			break loop
		}
	}
	return indent
}

func canJoinParagraphLines(prev, curr string) bool {
	tPrev := strings.TrimSpace(prev)
	tCurr := strings.TrimSpace(curr)
	if tPrev == "" || tCurr == "" {
		return false
	}
	qPrev := ExtractQuotePrefix(prev)
	qCurr := ExtractQuotePrefix(curr)
	if qPrev != qCurr {
		return false
	}
	// What a line says is judged without its quote marks: a lone ">" is the
	// blank line between quoted paragraphs, and "> - item" or "> On ...
	// wrote:" is a bullet or an attribution like its unquoted form. Judged
	// with the marks, a quoted reply ran its paragraphs together.
	noQuotePrev := unquoted(prev, qPrev)
	noQuoteCurr := unquoted(curr, qCurr)
	if strings.TrimSpace(noQuotePrev) == "" || strings.TrimSpace(noQuoteCurr) == "" {
		return false
	}
	if isBulletOrHeader(noQuotePrev) || isBulletOrHeader(noQuoteCurr) {
		return false
	}
	if strings.HasSuffix(tPrev, ":") {
		return false
	}

	indentPrev := getLeadingIndent(noQuotePrev)
	indentCurr := getLeadingIndent(noQuoteCurr)

	if indentPrev >= 4 || indentCurr >= 4 {
		return false
	}
	if indentPrev != indentCurr {
		return false
	}

	return true
}

// unquoted is line without its quote prefix q, which ExtractQuotePrefix may
// report with a trailing space the line itself lacks (a lone ">").
func unquoted(line, q string) string {
	if rest, ok := strings.CutPrefix(line, q); ok {
		return rest
	}
	return strings.TrimPrefix(strings.TrimLeft(line, " \t"), strings.TrimRight(q, " "))
}

// ReflowParagraphs connects short lines of the same paragraph if the next line
// starts at the same column / indentation in the original message.
// ReflowParagraphs rejoins hard-wrapped paragraphs so they can be rewrapped.
func ReflowParagraphs(text string) string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) <= 1 {
		return text
	}
	var out strings.Builder
	var para paragraph
	para.start(lines[0])
	for _, line := range lines[1:] {
		if canJoinParagraphLines(para.probe(), line) {
			qPrefix := ExtractQuotePrefix(line)
			para.join(strings.TrimPrefix(strings.TrimLeft(line, " \t"), strings.TrimRight(qPrefix, " ")))
			continue
		}
		para.writeTo(&out)
		out.WriteByte('\n')
		para.start(line)
	}
	para.writeTo(&out)
	return out.String()
}

// paragraph is a paragraph being rejoined, kept as its lines so that joining
// one more costs only that line. It used to be one string, rebuilt and
// re-examined whole for every line, so a body of N short lines took time in
// N squared: 160 KB of them took 35 s.
type paragraph struct {
	first string   // the first line, right-trimmed once a line joins it
	rest  []string // each joined line's text, trimmed as the join trims it
	mid   string   // a middle line standing in for all of them in probe
}

func (p *paragraph) start(line string) {
	*p = paragraph{first: line}
}

// join appends body as the next line, trimmed as the old single string was:
// its left edge, and the right edge of the line before it.
func (p *paragraph) join(body string) {
	if len(p.rest) == 0 {
		p.first = strings.TrimRight(p.first, " \t")
	} else {
		last := len(p.rest) - 1
		p.rest[last] = strings.TrimRight(p.rest[last], " \t")
		p.noteMiddle(p.rest[last])
	}
	p.rest = append(p.rest, strings.TrimLeft(body, " \t"))
}

// noteMiddle keeps one middle line for probe: the first that is not made
// only of the paragraph's opening character and spaces, if there is one,
// else any -- which is all IsASCIIDivider can tell of the middle.
func (p *paragraph) noteMiddle(line string) {
	if p.mid == "" || (p.uniform(p.mid) && !p.uniform(line)) {
		p.mid = line
	}
}

// uniform reports whether line is only the paragraph's opening character
// and spaces.
func (p *paragraph) uniform(line string) bool {
	c, _ := utf8.DecodeRuneInString(strings.TrimSpace(p.first))
	for _, r := range line {
		if r != c && r != ' ' {
			return false
		}
	}
	return true
}

// probe is the paragraph as canJoinParagraphLines needs to see it: every
// check it makes reads the start, the end, or whether all of it is one
// divider character, and the first line, one middle line and the last
// answer each exactly as the whole would.
func (p *paragraph) probe() string {
	switch {
	case len(p.rest) == 0:
		return p.first
	case p.mid == "":
		return p.first + " " + p.rest[len(p.rest)-1]
	default:
		return p.first + " " + p.mid + " " + p.rest[len(p.rest)-1]
	}
}

func (p *paragraph) writeTo(out *strings.Builder) {
	out.WriteString(p.first)
	for _, part := range p.rest {
		out.WriteByte(' ')
		out.WriteString(part)
	}
}

var (
	reOnWrote     = regexp.MustCompile(`(?i)^On\s+.+wrote:\s*$`)
	reOriginalMsg = regexp.MustCompile(`(?i)^[-_]{2,}\s*(Original Message|Forwarded Message)\s*[-_]{2,}`)
	reOutlookFrom = regexp.MustCompile(`(?i)^From:\s+.+`)
	reDivider     = regexp.MustCompile(`^_{10,}`)
)

// isQuoteBlockToEnd reports whether every non-blank line from start onward is
// quote-prefixed. A client-inserted quoted reply always continues, aside from
// blank lines, through the end of the message; a single ">" line followed by
// the sender's own text (a shell command, a markdown blockquote) does not,
// and must not be mistaken for where quoting begins.
func isQuoteBlockToEnd(lines []string, start int) bool {
	for _, line := range lines[start:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, ">") {
			return false
		}
	}
	return true
}

// findOriginalMessageEnd finds the line index in rawBody where the original email body ends
// and quoted replies or signatures begin.
func findOriginalMessageEnd(rawBody string) int {
	lines := strings.Split(rawBody, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, ">") && isQuoteBlockToEnd(lines, i) {
			return i
		}
		if reOnWrote.MatchString(trimmed) {
			return i
		}
		if reOriginalMsg.MatchString(trimmed) {
			return i
		}
		if i > 0 && (strings.TrimSpace(lines[i-1]) == "" || reDivider.MatchString(lines[i-1])) && reOutlookFrom.MatchString(trimmed) {
			return i
		}
		if trimmed == "--" || trimmed == "-- " {
			return i
		}
	}
	return len(lines)
}

// SplitMessageAndQuotes splits rawBody into (originalBody, quotedOrSignature).
func SplitMessageAndQuotes(rawBody string) (string, string) {
	lines := strings.Split(rawBody, "\n")
	idx := findOriginalMessageEnd(rawBody)
	if idx <= 0 {
		return "", rawBody
	}
	if idx >= len(lines) {
		return rawBody, ""
	}
	original := strings.Join(lines[:idx], "\n")
	quoted := strings.Join(lines[idx:], "\n")
	return original, quoted
}
