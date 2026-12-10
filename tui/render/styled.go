package render

import (
	"strconv"
	"strings"

	"github.com/sarielhp/feral/terminal"
)

// Segment is one run of text together with the colours and strikethrough it is
// drawn with.
type Segment struct {
	Text   string
	Fg     ColorID
	Bg     ColorID
	Strike bool
}

// ColoredString is text split into styled segments; it renders to ANSI escapes
// or flattens to plain text.
type ColoredString struct {
	Segments []Segment
}

// Render returns the string with ANSI colour and strikethrough escapes applied;
// an empty ColoredString renders as "".
func (c ColoredString) Render(t *Theme) string {
	if len(c.Segments) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, seg := range c.Segments {
		writeSegment(&sb, seg, t)
	}
	return sb.String()
}

func writeSegment(sb *strings.Builder, seg Segment, t *Theme) {
	if seg.Fg >= 0 || seg.Bg >= 0 {
		sb.WriteString("\x1b[")
		if seg.Fg >= 0 {
			writeColorCode(sb, t.Get(seg.Fg), "38")
		}
		if seg.Bg >= 0 {
			if seg.Fg >= 0 {
				sb.WriteByte(';')
			}
			writeColorCode(sb, t.Get(seg.Bg), "48")
		}
		sb.WriteByte('m')
	}
	if seg.Strike {
		sb.WriteString("\x1b[9m")
	}
	sb.WriteString(seg.Text)
	if seg.Strike {
		sb.WriteString("\x1b[29m")
	}
	if seg.Fg >= 0 || seg.Bg >= 0 {
		sb.WriteString("\x1b[0m")
	}
}

// writeColorCode formats color as an SGR parameter, using the truecolour form
// for a #rrggbb value and the 256-colour form otherwise. sel is the SGR
// selector: "38" for a foreground, "48" for a background.
func writeColorCode(sb *strings.Builder, color, sel string) {
	if len(color) == 7 && color[0] == '#' {
		r, rOK := parseHexByte(color[1], color[2])
		g, gOK := parseHexByte(color[3], color[4])
		b, bOK := parseHexByte(color[5], color[6])
		if rOK && gOK && bOK {
			sb.WriteString(sel)
			sb.WriteString(";2;")
			sb.WriteString(strconv.Itoa(r))
			sb.WriteByte(';')
			sb.WriteString(strconv.Itoa(g))
			sb.WriteByte(';')
			sb.WriteString(strconv.Itoa(b))
			return
		}
	}
	sb.WriteString(sel)
	sb.WriteString(";5;")
	sb.WriteString(color)
}

func parseHexByte(hi, lo byte) (int, bool) {
	h, ok1 := hexNibble(hi)
	l, ok2 := hexNibble(lo)
	return (h << 4) | l, ok1 && ok2
}

func hexNibble(b byte) (int, bool) {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0'), true
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10, true
	case b >= 'A' && b <= 'F':
		return int(b-'A') + 10, true
	default:
		return 0, false
	}
}

// Plain returns the segment text with all styling removed.
func (c ColoredString) Plain() string {
	var sb strings.Builder
	for _, seg := range c.Segments {
		sb.WriteString(seg.Text)
	}
	return sb.String()
}

// Width returns the display width in terminal cells, counting wide and
// combining runes correctly.
func (c ColoredString) Width() int {
	w := 0
	for _, seg := range c.Segments {
		w += terminal.Cells(seg.Text)
	}
	return w
}

// TruncateTo shortens the whole string to at most width display cells,
// dropping runes from the end of the first segment that crosses the limit and
// emptying the segments after it; a non-positive width empties the segments.
// The receiver is a value but its Segments slice is shared: the caller's
// segments are shortened too, so keep the result and drop the original.
func (c ColoredString) TruncateTo(width int) ColoredString {
	if width <= 0 {
		for i := range c.Segments {
			c.Segments[i].Text = ""
		}
		return c
	}
	_, limit := c.terminateAt(width)
	for i := range c.Segments {
		if i > limit {
			c.Segments[i].Text = ""
		}
	}
	return c
}

// terminateAt is TruncateTo's walk: it reports how much width was consumed
// and which segment last received text, having shortened that segment in
// place.
func (c ColoredString) terminateAt(width int) (used, limit int) {
	for i := range c.Segments {
		w := terminal.Cells(c.Segments[i].Text)
		if used+w <= width {
			used += w
			continue
		}
		c.Segments[i].Text = truncateRightToWidth(c.Segments[i].Text, width-used)
		used += terminal.Cells(c.Segments[i].Text)
		return used, i
	}
	return used, len(c.Segments) - 1
}

// TruncateLeft shortens every segment to at most width display cells by
// dropping whole characters from its front; a non-positive width empties the
// segments. Like TruncateTo, it shortens the caller's shared segments in
// place.
func (c ColoredString) TruncateLeft(width int) ColoredString {
	return c.truncateSegments(width, truncateLeftToWidth)
}

// TruncateRight shortens every segment to at most width display cells by
// dropping whole characters from its end; a non-positive width empties the
// segments.
func (c ColoredString) TruncateRight(width int) ColoredString {
	return c.truncateSegments(width, truncateRightToWidth)
}

func (c ColoredString) truncateSegments(width int, trim func(string, int) string) ColoredString {
	if width <= 0 {
		for i := range c.Segments {
			c.Segments[i].Text = ""
		}
		return c
	}
	for i := range c.Segments {
		if terminal.Cells(c.Segments[i].Text) > width {
			c.Segments[i].Text = trim(c.Segments[i].Text, width)
		}
	}
	return c
}

// truncateRightToWidth is s cut to limit cells, through terminal.Cut, which
// never cuts inside a character: a rune-at-a-time loop left half a flag (one
// regional indicator) and orphaned combining marks. A first character wider
// than the room goes to the cut alone in Cut, so that it advances a wrapper;
// here it does not fit and is dropped whole.
func truncateRightToWidth(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	head, _ := terminal.Cut(s, limit)
	if terminal.Cells(head) > limit {
		return ""
	}
	return head
}

func truncateLeftToWidth(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	_, rest := terminal.CutLeft(s, limit)
	return rest
}

// PadLeft prepends spaces, in the first segment's colours, to bring the string
// up to width cells; it is returned unchanged when already that wide.
func (c ColoredString) PadLeft(width int) ColoredString {
	curW := c.Width()
	if curW >= width {
		return c
	}
	count := width - curW
	var firstFG, firstBG ColorID
	if len(c.Segments) > 0 {
		first := c.Segments[0]
		firstFG = first.Fg
		firstBG = first.Bg
	}
	c.Segments = append([]Segment{{Text: strings.Repeat(" ", count), Fg: firstFG, Bg: firstBG}}, c.Segments...)
	return c
}

// PadRight appends spaces, in the last segment's colours, to bring the string
// up to width cells; it is returned unchanged when already that wide.
func (c ColoredString) PadRight(width int) ColoredString {
	curW := c.Width()
	if curW >= width {
		return c
	}
	count := width - curW
	var lastFG, lastBG ColorID
	if len(c.Segments) > 0 {
		last := c.Segments[len(c.Segments)-1]
		lastFG = last.Fg
		lastBG = last.Bg
	}
	c.Segments = append(c.Segments, Segment{Text: strings.Repeat(" ", count), Fg: lastFG, Bg: lastBG})
	return c
}

// Plain wraps s in a single default-coloured segment; an empty s yields an
// empty ColoredString.
func Plain(s string) ColoredString {
	if s == "" {
		return ColoredString{}
	}
	return ColoredString{Segments: []Segment{{Text: s, Fg: ColorDefault, Bg: ColorDefault}}}
}

// WithFg gives fg to the segments that have no foreground colour of their own,
// leaving explicitly coloured segments untouched.
func (c ColoredString) WithFg(fg ColorID) ColoredString {
	for i := range c.Segments {
		if c.Segments[i].Fg == ColorDefault {
			c.Segments[i].Fg = fg
		}
	}
	return c
}

// WithBg gives bg to the segments that have no background colour of their own,
// leaving explicitly coloured segments untouched.
func (c ColoredString) WithBg(bg ColorID) ColoredString {
	for i := range c.Segments {
		if c.Segments[i].Bg == ColorDefault {
			c.Segments[i].Bg = bg
		}
	}
	return c
}

// WithBgAll gives bg to the segments that have no background colour of their
// own; it performs the same operation as WithBg.
func (c ColoredString) WithBgAll(bg ColorID) ColoredString {
	for i := range c.Segments {
		if c.Segments[i].Bg == ColorDefault {
			c.Segments[i].Bg = bg
		}
	}
	return c
}

// Len returns the total byte length of the segment text, not its display width;
// use Width for terminal cells.
func (c ColoredString) Len() int {
	var w int
	for _, s := range c.Segments {
		w += len(s.Text)
	}
	return w
}
