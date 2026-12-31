package email

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// A subject guessed from a draft, without a model: what a person would have
// typed for the short messages that most often go out without one. Tried on
// a sample of real sent mail, a quarter of the new messages had no subject,
// and three rules covered nearly all of them -- a file sent with a line or
// two is named by the file, a bare link by where it points, and anything
// else by its first sentence.

const (
	// guessSubjectMax is the longest guessed subject, in runes.
	guessSubjectMax = 60
	// guessFileSubjectMax bounds a subject made of file names, which are
	// worth more whole than a sentence is, at the bound a model-written
	// subject has (llm.MaxSubjectLen).
	guessFileSubjectMax = 120
	// guessFileBodyMax is the length of a body below which the attachment's
	// name says more than the text does ("See attached.", "Here it is").
	guessFileBodyMax = 40
	// guessLinkProseMax is how much text a message may hold beside its link
	// and still be "a link" ("Link", "fyi", "see this").
	guessLinkProseMax = 15
	// guessMeetingProseMax is the same for a meeting link, whose invitation
	// adds a meeting ID, a passcode and a line of boilerplate.
	guessMeetingProseMax = 100
)

// guessNameWord is one word of a name as a greeting writes it: letters with
// their combining marks, and the dots, apostrophes and hyphens (the Hebrew
// maqaf among them) that names hold.
const guessNameWord = `[\p{L}\p{M}.'’\-־]+`

var (
	guessURL       = regexp.MustCompile(`(?i)\bhttps?://[^\s<>"]+`)
	guessQuoteHead = regexp.MustCompile(`^On .+ wrote:\s*$`)
	// guessSigLine is the "-- " delimiter and a short sign-off written as
	// "--Name" or "-- S", either of which starts the signature.
	guessSigLine = regexp.MustCompile(`^--\s*\S{0,12}\s*$`)
	// guessGreeting is a line that only greets: the greeting and a name with
	// its comma, or a greeting and at most one word ("Hi Dana"), so that
	// "Hey can you send it" stays the message it is.
	guessGreeting = regexp.MustCompile(`(?i)^(hi|hello|hey|dear|greetings|good (morning|afternoon|evening))(( ` + guessNameWord + `){1,3}\s*[,!:]|( ` + guessNameWord + `)?\s*[,!:.]?)$`)
	guessNameLine = regexp.MustCompile(`^\p{Lu}[\p{L}\p{M}.'’\-־ ]{0,30},$`)
	guessSignOff  = regexp.MustCompile(`(?i)^(best( regards| wishes)?|thanks( again)?|thank you|cheers|regards|sincerely|all the best|yours)[,.!]?$`)
	guessOpener   = regexp.MustCompile(`(?i)^(hi|hello|hey|dear)( ` + guessNameWord + `){0,3},\s+|^(thanks|thank you)( (so|very) much)?( for [^.!?,]*)?[.!,]+\s+|^(i )?hope (you are|you're|this finds you|all is)[^.!?]*[.!]+\s+|^as (promised|discussed|requested)[,:]?\s+|^(btw|fyi|ps|p\.s\.)[,:.]?\s+`)
	guessPadding  = regexp.MustCompile(`(?i)^(could|can|would) you (please |kindly )?|^please,?\s+|^(just )?(a )?quick (note|question)[:,\-]?\s*`)
	guessSentence = regexp.MustCompile(`[.!?]+(\s|$)`)
	// guessAbbrev is a word whose period does not end the sentence: a title,
	// a Latin abbreviation or an initial.
	guessAbbrev = regexp.MustCompile(`(?i)(^|[\s(])(dr|mr|mrs|ms|prof|st|vs|cf|e\.g|i\.e|fig|eq|sec|thm|approx|\p{L})\.$`)
	guessBullet = regexp.MustCompile(`^[-*•]\s+`)
)

// GuessSubject writes a subject for a draft from its body and the names of
// its attachments, or returns "" when there is nothing to write one from.
// Quoted text and the signature are not read. The result is one line
// with no control character, fit for a header.
func GuessSubject(body string, attachments []string) string {
	return strings.Join(strings.Fields(oneLine(guessSubject(body, attachments))), " ")
}

func guessSubject(body string, attachments []string) string {
	text := ownText(body)
	if len(attachments) > 0 && utf8.RuneCountInString(guessURL.ReplaceAllString(text, "")) < guessFileBodyMax {
		return fileSubject(attachments)
	}
	if subject := linkSubject(text); subject != "" {
		return subject
	}
	if subject := sentenceSubject(text); subject != "" {
		return subject
	}
	if len(attachments) > 0 {
		return fileSubject(attachments)
	}
	return ""
}

// ownText is what the sender wrote in a body: up to the quoted original or
// the signature, without the greeting above it or the sign-off below it.
func ownText(body string) string {
	var lines []string
	for raw := range strings.SplitSeq(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, ">") || guessQuoteHead.MatchString(line) || guessSigLine.MatchString(line) {
			break
		}
		if guessSignOff.MatchString(line) && len(lines) > 0 {
			break
		}
		if len(lines) == 0 && (line == "" || guessGreeting.MatchString(line) || guessNameLine.MatchString(line)) {
			continue
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// fileSubject names the attached files as they are named: one by its name,
// several by as many names as fit, and a count of the rest.
func fileSubject(names []string) string {
	clean := make([]string, 0, len(names))
	for _, n := range names {
		if n = oneLine(n); n != "" {
			clean = append(clean, n)
		}
	}
	if len(clean) == 0 {
		return ""
	}
	joined := strings.Join(clean, ", ")
	if len(clean) == 1 || utf8.RuneCountInString(joined) <= guessSubjectMax {
		return cutWords(joined, guessFileSubjectMax)
	}
	return cutWords(clean[0], guessFileSubjectMax-12) + " (+" + strconv.Itoa(len(clean)-1) + " more)"
}

// linkSubject labels a message that is a link and little else by where the
// link points: a meeting link by its service, any other by host and path. A
// meeting invitation carries its ID and passcode beside the link, so it may
// hold more text and still be one.
func linkSubject(text string) string {
	link := guessURL.FindString(text)
	if link == "" {
		return ""
	}
	u, err := url.Parse(unwrapLink(link))
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	prose := letterCount(guessURL.ReplaceAllString(text, ""))
	if label := meetingLabel(host); label != "" && prose <= guessMeetingProseMax {
		return label
	}
	if prose > guessLinkProseMax {
		return ""
	}
	return cutWords("Link: "+host+strings.TrimRight(u.EscapedPath(), "/"), guessSubjectMax)
}

// unwrapLink is where a link leads once a mail scanner's or a search
// engine's redirect is taken off it.
func unwrapLink(link string) string {
	link = strings.TrimRight(link, ".,;:!?)")
	if decoded, ok := DecodeURLDefense(link); ok {
		link = decoded
	}
	u, err := url.Parse(link)
	if err != nil || u.Path != "/url" || !strings.HasSuffix(strings.ToLower(u.Hostname()), "google.com") {
		return link
	}
	for _, key := range []string{"q", "url"} {
		if target := u.Query().Get(key); strings.HasPrefix(target, "http") {
			return target
		}
	}
	return link
}

// sentenceLinkHost is how a link reads inside a sentence: its host, so "the draft
// is at https://example.org/x.pdf" keeps saying where.
func sentenceLinkHost(link string) string {
	u, err := url.Parse(unwrapLink(link))
	if err != nil || u.Host == "" {
		return " "
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// meetingLabel names the video-call service a host belongs to, or "".
func meetingLabel(host string) string {
	switch {
	case host == "zoom.us" || strings.HasSuffix(host, ".zoom.us"):
		return "Zoom link"
	case host == "meet.google.com":
		return "Google Meet link"
	case host == "teams.microsoft.com":
		return "Teams link"
	}
	return ""
}

// sentenceSubject is the first sentence of the text, without the openers
// that say nothing ("Thanks for ...", "Hope you are well.") and the
// politeness that does not belong in a subject ("Could you please").
func sentenceSubject(text string) string {
	flat := strings.Join(strings.Fields(guessURL.ReplaceAllStringFunc(text, sentenceLinkHost)), " ")
	for range 3 {
		stripped := guessOpener.ReplaceAllString(flat, "")
		if stripped == flat {
			break
		}
		flat = stripped
	}
	sentence := firstSentence(flat)
	sentence = strings.TrimLeft(guessBullet.ReplaceAllString(sentence, ""), ". ")
	sentence = strings.TrimSpace(guessPadding.ReplaceAllString(sentence, ""))
	sentence = strings.TrimRight(sentence, ". ,;:")
	if letterCount(sentence) < 2 {
		return ""
	}
	return cutWords(capitalize(sentence), guessSubjectMax)
}

// firstSentence is text up to the first period, question or exclamation mark
// that ends a sentence rather than an abbreviation.
func firstSentence(text string) string {
	for _, at := range guessSentence.FindAllStringIndex(text, -1) {
		sentence := strings.TrimSpace(text[:at[1]])
		if at[0] > 0 && !guessAbbrev.MatchString(sentence) {
			return sentence
		}
	}
	return text
}

// cutWords shortens s to at most limit runes, at a space where there is one
// and never inside a character, and marks the cut.
func cutWords(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	end, runes := 0, 0
	for rest := s; rest != ""; {
		cluster, next, _, _ := uniseg.FirstGraphemeClusterInString(rest, -1)
		if runes += utf8.RuneCountInString(cluster); runes > limit-3 {
			break
		}
		end += len(cluster)
		rest = next
	}
	cut := s[:end]
	if i := strings.LastIndex(cut, " "); i > len(cut)/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:") + "..."
}

func capitalize(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if !unicode.IsLower(r) {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

func letterCount(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// oneLine keeps a name header-safe: no control characters, one line.
func oneLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}
