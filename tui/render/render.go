package render

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/terminal"
)

type styBuilder struct {
	segments []Segment
	curFg    ColorID
	curBg    ColorID
}

func newStyBuilder() *styBuilder {
	return &styBuilder{}
}

func (b *styBuilder) PushString(s string) *styBuilder {
	if s == "" {
		return b
	}
	if len(b.segments) > 0 {
		last := &b.segments[len(b.segments)-1]
		if last.Fg == b.curFg && last.Bg == b.curBg {
			last.Text += s
			return b
		}
	}
	b.segments = append(b.segments, Segment{Text: s, Fg: b.curFg, Bg: b.curBg})
	return b
}

func (b *styBuilder) PushSegment(s string, fg, bg ColorID) *styBuilder {
	b.curFg, b.curBg = fg, bg
	return b.PushString(s)
}

func (b *styBuilder) Build() ColoredString {
	return ColoredString{Segments: b.segments}
}

func joinCols(collections ...ColoredString) ColoredString {
	var all []Segment
	for _, cs := range collections {
		all = append(all, cs.Segments...)
	}
	return ColoredString{Segments: all}
}

// renderCounterWidth is the row counter at width cells. A counter wider
// than its column overflows it, as %4d always did past 9999.
func renderCounterWidth(idx int, highlight bool, width int) ColoredString {
	text := fmt.Sprintf("%*d", width, idx)
	if highlight {
		return Plain(text).WithFg(ColorHighlightFg).WithBg(ColorHighlightBg)
	}
	return Plain(text).WithFg(ColorDim)
}

// nowFunc is the clock the short date is judged against; a var so a test
// can fix "today".
var nowFunc = time.Now

// renderDateCell is the date column at width cells. A column narrower
// than 8 cells draws the short form of the message's time; a wider one,
// and a message with no time, draw FormattedDate cut from the left, as
// the list always has.
func renderDateCell(e email.Email, highlight bool, width int) ColoredString {
	if width >= 8 || e.EmailDate.IsZero() {
		return renderDateWidth(e.FormattedDate, highlight, width)
	}
	return renderDateWidth(shortDate(e.EmailDate, nowFunc()), highlight, width)
}

// shortDate is t as a narrow date column shows it, against now: the time
// of day today, the month and day this year, and the year alone before
// that. Callers cut and pad it to the column, so it is never wider than
// the column.
func shortDate(t, now time.Time) string {
	switch {
	case sameDay(t, now):
		return t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("Jan 2")
	default:
		return t.Format("2006")
	}
}

// sameDay reports whether a and b fall on the same calendar day, each in
// its own location.
func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// renderDateWidth is the date at width cells, cut from the left so its
// end survives and padded on the right, so dates line up on their first
// character whatever their length ("10:30", "Nov 24", "11/24/26").
func renderDateWidth(date string, highlight bool, width int) ColoredString {
	var dateCS ColoredString
	if highlight {
		dateCS = Plain(date).WithFg(ColorHighlightFg).WithBg(ColorHighlightBg)
	} else {
		dateCS = Plain(date).WithFg(ColorDate).WithBg(ColorDefault)
	}
	return dateCS.TruncateLeft(width).PadRight(width)
}

func renderSender(e email.Email, highlight bool) ColoredString {
	return renderSenderWidth(e, highlight, Column{Kind: ColSender}.EffectiveWidth())
}

// renderSenderWidth is the sender column at width cells.
func renderSenderWidth(e email.Email, highlight bool, width int) ColoredString {
	return renderSenderForm(e, highlight, width, "")
}

// renderSenderForm is the sender column at width cells in form ("name"
// when form is "" or "name"). The thread summary rule belongs to the name
// form, as SenderColumn(false) has always been drawn; the short and
// address forms show the message's own sender (or recipient).
func renderSenderForm(e email.Email, highlight bool, width int, form string) ColoredString {
	return styleSenderCell(email.BidiCell(senderColumnText(e, form), width), highlight)
}

// renderSenderWithEllipsis is renderSenderForm for a non-classic view: a
// sender wider than its column is cut with a trailing ellipsis, as a
// subject is, instead of ending mid-name. The classic view never takes
// this path.
func renderSenderWithEllipsis(e email.Email, highlight bool, width int, form string) ColoredString {
	return styleSenderCell(ellipsisBidiCell(senderColumnText(e, form), width), highlight)
}

// senderColumnText is the sender text renderSenderForm draws in form,
// before it is cut to the column: the form's own text, with the thread
// summary replacing it in the name form for a collapsed thread, and an
// unknown sender named as such.
func senderColumnText(e email.Email, form string) string {
	from := e.SenderColumnForm(form)
	if (form == "" || form == "name") && e.ThreadHasReplies && e.ThreadCollapsed && e.ThreadSenderSummary != "" {
		from = e.ThreadSenderSummary
	}
	if from == "" {
		from = "(Unknown Sender)"
	}
	return from
}

// styleSenderCell is text, already cut and in display order, in the sender
// column's colours.
func styleSenderCell(text string, highlight bool) ColoredString {
	if highlight {
		return Plain(text).WithFg(ColorHighlightFg).WithBg(ColorHighlightBg)
	}
	return Plain(text).WithFg(ColorSender).WithBg(ColorDefault)
}

// ellipsisBidiCell is s as one column width cells wide, cut with an
// ellipsis when it is wider: cutSubjectText puts the ellipsis at the
// logical end in reading order, then BidiCell reorders for display and
// pads, exactly as renderSubject cuts a subject. BidiCell cuts in reading
// order and only then reorders, for the thread summary as for an ordinary
// sender: reordered first, a cut kept a right-to-left name's end and
// dropped the words it starts with, and the summary branch used to
// replace the reordered column outright.
func ellipsisBidiCell(s string, width int) string {
	s = strings.TrimSpace(email.SanitizeLine(s))
	if terminal.Cells(s) <= width {
		return email.BidiCell(s, width)
	}
	return email.BidiCell(cutSubjectText(s, width), width)
}

func renderThreadSubjectPrefix(e email.Email, highlight bool) ColoredString {
	var prefix string
	if e.ThreadPrefix != "" {
		prefix = e.ThreadPrefix
	} else if e.ThreadDepth > 0 {
		prefix = strings.Repeat("  ", e.ThreadDepth-1) + "└─> "
	}
	if prefix == "" {
		return ColoredString{}
	}
	if highlight {
		return Plain(prefix).WithFg(ColorHighlightFg).WithBg(ColorHighlightBg)
	}
	return Plain(prefix).WithFg(ColorHighlightFg).WithBg(ColorDefault)
}

func renderSubject(e email.Email, subjWidth int, highlight bool) ColoredString {
	// A subject keeps LF/CR/TAB and bidi controls after parsing:
	// sanitize the line before the cut and the reordering, so no
	// control splits this row or reorders it twice.
	subjText := email.SanitizeLine(e.Subject)
	if e.ThreadDepth > 0 || e.ThreadPrefix != "" {
		if cleaned := email.StripSubjectPrefix(subjText); cleaned != "" {
			subjText = cleaned
		}
	}
	subjCS := decorateSubject(e, email.BidiDisplay(subjText), highlight)
	if subjCS.Width() <= subjWidth {
		return subjCS
	}
	// Cut in reading order, before reordering for display, and mark
	// the cut: cut after reordering, a right-to-left subject kept its
	// end and lost its first words, and a plain segment cut left a
	// left-to-right subject ending mid-word with no ellipsis (or on a
	// trailing space). The room is what the badges and thread prefix
	// leave of the column.
	room := subjWidth - (subjCS.Width() - terminal.Cells(subjText))
	if room < 1 {
		return subjCS.TruncateRight(subjWidth)
	}
	subjText = cutSubjectText(subjText, room)
	return decorateSubject(e, email.BidiDisplay(subjText), highlight).TruncateRight(subjWidth)
}

// cutSubjectText is s cut to room cells in reading order, ending with
// an ellipsis and no trailing space. A cut that would split a digit
// run ("10:30", "2026-1107") backs off to before the run instead of
// showing a mangled fragment of it.
func cutSubjectText(s string, room int) string {
	if room < 1 {
		return ""
	}
	if terminal.Cells(s) <= room {
		return s
	}
	head, _ := terminal.Cut(s, room-1)
	if terminal.Cells(head) > room-1 {
		head = ""
	}
	backedOff := false
	if start, ok := splitDigitRun([]rune(s), len([]rune(head))); ok {
		head = string([]rune(s)[:start])
		backedOff = true
	}
	head = strings.TrimRight(head, " ")
	if backedOff {
		head = strings.TrimRight(strings.TrimSuffix(head, "-"), " ")
	}
	return head + terminal.Ellipsis
}

// splitDigitRun reports whether the cut after cut runes of runes falls
// inside a digit run, and where that run starts: a run of digits with
// single separators between digits, as in a time or a reference.
func splitDigitRun(runes []rune, cut int) (int, bool) {
	for i := 0; i < len(runes); {
		if !unicode.IsDigit(runes[i]) {
			i++
			continue
		}
		end := digitRunEnd(runes, i)
		if i < cut && cut < end {
			return i, true
		}
		i = end
	}
	return 0, false
}

// digitRunEnd is where the digit run starting at start ends.
func digitRunEnd(runes []rune, start int) int {
	end := start + 1
	for end < len(runes) {
		if unicode.IsDigit(runes[end]) {
			end++
			continue
		}
		if !isDigitSeparator(runes[end]) || end+1 >= len(runes) || !unicode.IsDigit(runes[end+1]) {
			break
		}
		end++
	}
	return end
}

// isDigitSeparator is a character that joins digits into one run when
// a digit follows it: the colon in a time, the hyphen in a reference.
func isDigitSeparator(r rune) bool {
	switch r {
	case ':', '.', ',', '-':
		return true
	}
	return false
}

// decorateSubject is the subject cell around subjText, already in display
// order: the thread prefix and the badges ahead of it, in the row's colours.
func decorateSubject(e email.Email, subjText string, highlight bool) ColoredString {
	prefixCS := renderThreadSubjectPrefix(e, highlight)
	var textCS ColoredString
	if highlight {
		textCS = Plain(subjText).WithFg(ColorHighlightFg).WithBg(ColorHighlightBg)
	} else {
		fgColor := ColorSubject
		if e.IsSpam || e.IsPolitical || e.IsBlacklisted {
			fgColor = getBadgeFg(e)
		}
		textCS = Plain(subjText).WithFg(fgColor).WithBg(ColorDefault)
	}

	subjCS := textCS
	if len(prefixCS.Segments) > 0 {
		subjCS = joinCols(prefixCS, textCS)
	}

	if badge := listBadgeText(e); badge != "" {
		subjCS = withBadge(subjCS, badge, ColorDate, highlight)
	}
	if e.IsSpam || e.IsPolitical || e.IsBlacklisted {
		subjCS = withBadge(subjCS, getBadgeText(e), getBadgeFg(e), highlight)
	}
	if e.Account != "" {
		// Padded to two cells, an emoji's width, so the subjects of rows with
		// a letter and rows with an emoji start in the same column.
		accBadge := terminal.Pad(AccountBadge(e), 2)
		subjCS = withBadge(subjCS, accBadge, AccountColor(e.AccountIndex), highlight)
	}
	return subjCS
}

// withBadge puts badge, in fg, and a space ahead of subj, on the highlight
// background when the row is selected.
func withBadge(subj ColoredString, badge string, fg ColorID, highlight bool) ColoredString {
	bg, spaceFg := ColorDefault, ColorDefault
	if highlight {
		bg, spaceFg = ColorHighlightBg, ColorHighlightFg
	}
	return joinCols(Plain(badge).WithFg(fg).WithBg(bg), Plain(" ").WithFg(spaceFg).WithBg(bg), subj)
}

// listBadgeText is a row's mailing-list tag, "[label]" (email.ListBadge), or
// "" for a message from no list -- and for one whose subject already carries
// the tag, as most lists put it there themselves. It sits inside the subject
// column, which is truncated to its width, so the columns before it do not
// move.
func listBadgeText(e email.Email) string {
	label := email.ListBadge(e.ListID)
	if label == "" {
		return ""
	}
	badge := "[" + label + "]"
	if strings.Contains(strings.ToLower(e.Subject), strings.ToLower(badge)) {
		return ""
	}
	return badge
}

// AccountBadge is the tag a row shows for its account: the configured badge,
// or else the first letter of the account name, upper-cased. The colour, not
// the letter, is what tells two accounts with the same initial apart.
func AccountBadge(e email.Email) string {
	if e.AccountBadge != "" {
		return e.AccountBadge
	}
	for _, r := range e.Account {
		return strings.ToUpper(string(r))
	}
	return ""
}

// The index row follows mutt's index_format column order:
//
//	counter  hidden  flags  icons  date  sender  (size)  subject
//
// hidden is how many messages a collapsed thread hides (mutt's %2M), flags
// are mutt's %Z letters, and the size is mutt's (%4c).
const (
	hiddenWidth = 2
	flagsWidth  = 4
	iconsWidth  = 4
	sizeWidth   = 4
	// sizeColumnWidth is the size with its parentheses.
	sizeColumnWidth = sizeWidth + 2
	// indexHeaderWidth is every column before the subject, each followed by
	// its separator: one space inside the counter-to-icons block, two after.
	indexHeaderWidth = 4 + 1 + hiddenWidth + 1 + flagsWidth + 1 + iconsWidth + 1 +
		8 + 2 + 20 + 2 + sizeColumnWidth + 2
	// minSubjectWidth is the least a row leaves its subject before it gives
	// up the size column instead.
	minSubjectWidth = 16
)

// sizeFits reports whether a row totalWidth cells wide has room for the size
// column and still a usable subject. A narrow pane -- the attachment split,
// or the folder menu on a small terminal -- drops the size rather than
// overflowing into its neighbour.
func sizeFits(totalWidth int) bool {
	return totalWidth-indexHeaderWidth >= minSubjectWidth
}

// IndexHeaderWidth is the number of cells a row totalWidth cells wide spends
// before its subject. It is ClassicView's header, kept as a thin wrapper for
// callers that draw the classic view; the TUI asks its current view instead.
func IndexHeaderWidth(totalWidth int) int {
	return ClassicView().HeaderWidth(totalWidth)
}

// RowStyle is how a row is drawn, beyond the message it shows.
type RowStyle struct {
	Highlight bool
	Ghosted   bool
	Tagged    bool
	// senderEllipsis cuts an over-wide sender with an ellipsis. Callers
	// never set it: View.drawRow sets it for every view but classic, so
	// the classic view's rows stay byte for byte what they were.
	senderEllipsis bool
}

// FormatSize renders a byte count in at most four cells, as mutt's index
// does: 834, 1.2K, 34K, 5.6M, 120M.
func FormatSize(n int64) string {
	const k, m, g = 1024, 1024 * 1024, 1024 * 1024 * 1024
	switch {
	case n < 0:
		return "?"
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 10*k:
		return fmt.Sprintf("%.1fK", float64(n)/k)
	case n < 1000*k:
		return fmt.Sprintf("%dK", (n+k/2)/k)
	case n < 10*m:
		return fmt.Sprintf("%.1fM", float64(n)/m)
	case n < 1000*m:
		return fmt.Sprintf("%dM", (n+m/2)/m)
	default:
		return fmt.Sprintf("%.1fG", float64(n)/g)
	}
}

// cell is text in fg, or in the highlight colours on the cursor row. It keeps
// a segment even for empty text, so padding it takes the row's colours.
func cell(text string, fg ColorID, highlight bool) ColoredString {
	if highlight {
		return ColoredString{Segments: []Segment{{Text: text, Fg: ColorHighlightFg, Bg: ColorHighlightBg}}}
	}
	return ColoredString{Segments: []Segment{{Text: text, Fg: fg, Bg: ColorDefault}}}
}

// renderSize is "(34K)", right-aligned. A message whose size is unknown --
// not yet downloaded -- shows nothing rather than a false "(0)".
func renderSize(e email.Email, highlight bool) ColoredString {
	text := ""
	if e.Size > 0 {
		text = "(" + FormatSize(e.Size) + ")"
	}
	return cell(text, ColorDim, highlight).PadLeft(sizeColumnWidth)
}

// renderHidden is how many messages a collapsed thread holds, the row itself
// included -- a thread of four shows 4, not the three mutt's %M counts as
// hidden behind it, which read as a miscount; ">>" past two digits.
func renderHidden(e email.Email, highlight bool) ColoredString {
	return renderHiddenWidth(e, highlight, hiddenWidth)
}

// renderHiddenWidth is renderHidden at width cells: the count right-aligned
// in the column, or ">" repeated to fill it once the count no longer fits.
func renderHiddenWidth(e email.Email, highlight bool, width int) ColoredString {
	text := ""
	if e.ThreadHasReplies && e.ThreadCollapsed {
		text = hiddenCountText(e.ThreadRepliesCount+1, width)
	}
	return cell(text, ColorBorder, highlight).PadLeft(width)
}

// hiddenCountText is total right-aligned in width cells, or ">" to the
// column's width when total's digits would overflow it, as ">>" did at two.
func hiddenCountText(total, width int) string {
	if digits := fmt.Sprintf("%d", total); len(digits) > width {
		return strings.Repeat(">", max(width, 0))
	}
	return fmt.Sprintf("%*d", width, total)
}

// renderFlags is mutt's flag letters, each in a cell of its own so none hides
// another: N for an unread message, or n for a collapsed thread whose hidden
// messages include an unread one; r for replied; * for tagged by the
// user in this session; ★ for flagged (starred) on the server. The
// star is one cell in terminal.Cells -- the measure every column here
// is held to -- which is what keeps a flagged row's subject in the
// same column as every other row's.
func renderFlags(e email.Email, highlight, tagged bool) ColoredString {
	read := " "
	switch {
	case !e.IsRead:
		read = "N"
	case e.ThreadHiddenUnread:
		read = "n"
	}
	replied, tag, flagged := " ", " ", " "
	if e.IsReplied {
		replied = "r"
	}
	if tagged {
		tag = "*"
	}
	if e.Flagged {
		flagged = "★"
	}
	return joinCols(
		cell(read, ColorDate, highlight),
		cell(replied, ColorHighlightFg, highlight),
		cell(tag, ColorHighlightFg, highlight),
		cell(flagged, ColorHighlightFg, highlight),
	)
}

// renderIcons is the calendar-invitation and attachment icons, two cells each.
func renderIcons(e email.Email, highlight bool) ColoredString {
	var icons []ColoredString
	if e.HasICS {
		icons = append(icons, cell("⏰", ColorHighlightFg, highlight))
	}
	if e.HasAttachment {
		icons = append(icons, cell("📎", ColorHighlightFg, highlight))
	}
	if e.ThreadDetached {
		icons = append(icons, cell("🧩", ColorHighlightFg, highlight))
	}
	return joinCols(icons...).TruncateRight(iconsWidth).PadRight(iconsWidth)
}

// EmailRow renders one message-list row without the tagged marker; it is
// EmailRowTagged with tagged false. It is a thin wrapper over the classic
// view; the TUI passes its current view to View.Row instead.
func EmailRow(e email.Email, totalWidth, subjWidth, idx int, t *Theme, highlight bool, ghosted bool) ColoredString {
	return EmailRowTagged(e, totalWidth, subjWidth, idx, t, highlight, ghosted, false)
}

// EmailRowTagged renders one message-list row. The theme argument is unused:
// colours are resolved when the result is rendered. It is a thin wrapper
// over the classic view; the TUI passes its current view to View.Row instead.
func EmailRowTagged(e email.Email, totalWidth, subjWidth, idx int, _ *Theme, highlight, ghosted, tagged bool) ColoredString {
	return EmailRowStyled(e, totalWidth, subjWidth, idx, RowStyle{
		Highlight: highlight, Ghosted: ghosted, Tagged: tagged,
	})
}

// EmailRowStyled renders one message-list row in mutt's column order --
// counter, hidden count, flags, icons, date, sender, size and subject --
// padding it to totalWidth when highlighted and striking it through when
// ghosted. It is a thin wrapper over ClassicView, keeping subjWidth for
// the callers that pass it separately: the subject is cut to subjWidth,
// while the narrow-pane drop still follows totalWidth. The TUI passes its
// current view to View.Row instead, which derives subjWidth from
// totalWidth and the view's header.
func EmailRowStyled(e email.Email, totalWidth, subjWidth, idx int, st RowStyle) ColoredString {
	return ClassicView().drawRow(e, totalWidth, subjWidth, idx, st)
}

func getBadgeText(e email.Email) string {
	if e.IsBlacklisted {
		return "[BLACKLIST]"
	}
	if e.IsPolitical {
		return "[POLI]"
	}
	if e.IsSpam {
		return "[SPAM]"
	}
	return ""
}

func getBadgeFg(e email.Email) ColorID {
	if e.IsBlacklisted {
		return ColorSpam
	}
	if e.IsPolitical {
		return ColorPoli
	}
	if e.IsSpam {
		return ColorSpam
	}
	return ColorSubject
}

// EndOfMsgGreen returns the centred "End of message" bar, width cells wide, on
// the message-end background.
func EndOfMsgGreen(width int, t *Theme) string {
	if width <= 0 {
		return ""
	}
	const label = " < End of message > "
	b := newStyBuilder()
	if width <= len(label) {
		b.PushSegment(label[:width], ColorDefault, ColorMsgEndBg)
		return b.Build().Render(t)
	}
	pad := (width - len(label)) / 2
	rightPad := width - len(label) - pad
	b.PushSegment(strings.Repeat(" ", pad), ColorDefault, ColorMsgEndBg)
	b.PushSegment(label, ColorDefault, ColorMsgEndBg)
	b.PushSegment(strings.Repeat(" ", rightPad), ColorDefault, ColorMsgEndBg)
	return b.Build().Render(t)
}

// labelCountText is a tree node's count suffix: "(…)" when its counts
// are a partial sum, "(unread/total)" or "(total)" otherwise, and ""
// for no node.
func labelCountText(n *label.TreeNode) string {
	switch {
	case n == nil:
		return ""
	case n.CountsUnknown:
		return " (…)"
	case n.MessagesUnread > 0:
		return fmt.Sprintf(" (%d/%d)", n.MessagesUnread, n.MessagesTotal)
	}
	return fmt.Sprintf(" (%d)", n.MessagesTotal)
}

// MakeLabelLine renders one folder-tree row with its frame, expand arrow, name
// and message counts, highlighting and padding it when it is the cursor row.
func MakeLabelLine(e label.TreeEntry, isCursor bool, t *Theme, width int) string {
	var segs []Segment
	if isCursor {
		segs = append(segs, Segment{Text: "  ", Fg: ColorHighlightFg, Bg: ColorHighlightBg})
	} else {
		segs = append(segs, Segment{Text: "  ", Fg: ColorDefault, Bg: ColorDefault})
	}
	frame := e.Prefix
	if frame != "" {
		var fg, bg ColorID = ColorBorder, ColorDefault
		if isCursor {
			fg, bg = ColorHighlightFg, ColorHighlightBg
		}
		segs = append(segs, Segment{Text: frame, Fg: fg, Bg: bg})
	}
	var arrow string
	if e.Node != nil && len(e.Node.Children) > 0 {
		if e.Node.Expanded {
			arrow = "[-] "
		} else {
			arrow = "[+] "
		}
	}
	if arrow != "" {
		if isCursor {
			segs = append(segs, Segment{Text: arrow, Fg: ColorHighlightFg, Bg: ColorHighlightBg})
		} else {
			segs = append(segs, Segment{Text: arrow, Fg: ColorDefault, Bg: ColorDefault})
		}
	}
	var suffix string
	if e.Node != nil && len(e.Node.Children) > 0 {
		suffix = fmt.Sprintf(" [%d]", label.CountAllDescendants(e.Node))
	}
	count := labelCountText(e.Node)
	// The name is cut to what the prefix, the descendant suffix and the
	// counts leave of the width: uncut, a name wider than the pane drew
	// past its edge and wrapped the tree panel, pushing rows off it.
	nameW := terminal.Cells(e.Text)
	if width > 0 {
		prefixW := terminal.Cells("  ") + terminal.Cells(frame) + terminal.Cells(arrow)
		nameW = width - prefixW - terminal.Cells(suffix) - terminal.Cells(count)
	}
	folderText := terminal.Truncate(e.Text, nameW) + suffix
	if isCursor {
		segs = append(segs, Segment{Text: folderText, Fg: ColorHighlightFg, Bg: ColorHighlightBg})
	} else {
		segs = append(segs, Segment{Text: folderText, Fg: ColorDefault, Bg: ColorDefault})
	}
	if count != "" {
		if isCursor {
			segs = append(segs, Segment{Text: count, Fg: ColorHighlightFg, Bg: ColorHighlightBg})
		} else {
			segs = append(segs, Segment{Text: count, Fg: ColorSubject, Bg: ColorDefault})
		}
	}
	row := ColoredString{Segments: segs}
	if isCursor {
		row = row.PadRight(max(0, width-2))
	}
	return row.Render(t)
}
