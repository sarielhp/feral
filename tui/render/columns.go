package render

import (
	"strings"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

// ColumnKind names one kind of message-list column. The kinds are the ones
// the list has always drawn, in mutt's index_format order.
type ColumnKind string

// The column kinds, in mutt's index_format order.
const (
	ColNumber  ColumnKind = "number"
	ColThread  ColumnKind = "thread"
	ColFlags   ColumnKind = "flags"
	ColIcons   ColumnKind = "icons"
	ColDate    ColumnKind = "date"
	ColSender  ColumnKind = "sender"
	ColSize    ColumnKind = "size"
	ColSubject ColumnKind = "subject"
)

// Column is one column of a View: its kind and, optionally, its width in
// terminal cells. Width 0 means the kind's default width (see
// columnSpecs); a width outside the kind's range is clamped by
// EffectiveWidth, and a fixed kind ignores Width altogether.
type Column struct {
	Kind  ColumnKind
	Width int
	// Form is a sender column's form ("name", "short" or "address"; ""
	// means "name"). Other kinds ignore it.
	Form string
}

// View is a named, ordered list of columns: one message-list layout. The
// subject column takes whatever width the columns before it leave.
type View struct {
	Name    string
	Columns []Column
}

// classicViewName is ClassicView's name. The classic view is pinned
// byte-for-byte, narrow-pane behaviour included, so it is the one view
// whose HeaderWidth drops only the size column, exactly as
// IndexHeaderWidth always did; every other view drops size, then number,
// then thread while its subject is below minSubjectWidth.
const classicViewName = "classic"

// columnSpec is one kind's default width, width range, fixedness and the
// separator drawn after it: one space after number, thread, flags and
// icons, two after date, sender and size, and none after the subject,
// which ends the row. A zero max is unlimited (the subject takes the rest).
type columnSpec struct {
	def, min, max int
	sep           int
	fixed         bool
	// hideWhenEmpty drops the column from a resolved view when its
	// renderer would produce only blanks for every message listed.
	hideWhenEmpty bool
}

// columnSpecs is the width table of plans/list_views.md ("The model"),
// anchored to the widths the list draws today: the thread column is
// hiddenWidth, flags and icons are their fixed widths, the size column is
// sizeColumnWidth (its parentheses included), and the subject's minimum is
// minSubjectWidth.
var columnSpecs = map[ColumnKind]columnSpec{
	ColNumber:  {def: 4, min: 3, max: 6, sep: 1},
	ColThread:  {def: hiddenWidth, min: 1, max: 3, sep: 1, hideWhenEmpty: true},
	ColFlags:   {def: flagsWidth, min: flagsWidth, max: flagsWidth, sep: 1, fixed: true, hideWhenEmpty: true},
	ColIcons:   {def: iconsWidth, min: iconsWidth, max: iconsWidth, sep: 1, fixed: true, hideWhenEmpty: true},
	ColDate:    {def: 8, min: 5, max: 10, sep: 2},
	ColSender:  {def: 20, min: 8, max: 40, sep: 2},
	ColSize:    {def: sizeColumnWidth, min: sizeColumnWidth, max: sizeColumnWidth, sep: 2, fixed: true},
	ColSubject: {def: 0, min: minSubjectWidth, max: 0, sep: 0},
}

// EffectiveWidth is the column's width in cells: Width, or the kind's
// default when Width is 0, clamped to the kind's range. A fixed kind
// always returns its fixed width. The subject is the rest, so it has no
// fixed width and returns 0; its minimum (minSubjectWidth) is enforced by
// the narrow-pane column drops, not here. An unknown kind returns 0.
func (c Column) EffectiveWidth() int {
	spec, ok := columnSpecs[c.Kind]
	if !ok {
		return 0
	}
	if c.Kind == ColSubject {
		return 0
	}
	if spec.fixed {
		return spec.def
	}
	w := c.Width
	if w == 0 {
		w = spec.def
	}
	if w < spec.min {
		return spec.min
	}
	if spec.max > 0 && w > spec.max {
		return spec.max
	}
	return w
}

// separatorWidth is the cells drawn after a column of this kind.
func (k ColumnKind) separatorWidth() int {
	return columnSpecs[k].sep
}

// ClassicView is today's layout, in today's order: counter, hidden count,
// flags, icons, date, sender, size and subject, at today's widths.
func ClassicView() View {
	return View{
		Name: classicViewName,
		Columns: []Column{
			{Kind: ColNumber},
			{Kind: ColThread},
			{Kind: ColFlags},
			{Kind: ColIcons},
			{Kind: ColDate},
			{Kind: ColSender},
			{Kind: ColSize},
			{Kind: ColSubject},
		},
	}
}

// BuiltinViews are the views that always exist, in cycling order: classic,
// compact (a short sender form and a narrow date, no number or size) and
// senders (the full address, no thread, number or size).
func BuiltinViews() []View {
	return []View{
		ClassicView(),
		{
			Name: "compact",
			Columns: []Column{
				{Kind: ColThread},
				{Kind: ColFlags},
				{Kind: ColIcons},
				{Kind: ColDate, Width: 6},
				{Kind: ColSender, Width: 14, Form: "short"},
				{Kind: ColSubject},
			},
		},
		{
			Name: "senders",
			Columns: []Column{
				{Kind: ColFlags},
				{Kind: ColIcons},
				{Kind: ColDate, Width: 8},
				{Kind: ColSender, Width: 32, Form: "address"},
				{Kind: ColSubject},
			},
		},
	}
}

// ViewFromConfig is the render.View a config.json list view draws as: its
// columns as written, with a subject appended at the end when it has none
// (cfg_g.CheckListViews warns about that, and ValidListViews has usually
// appended it already, so this never adds a second). An unknown kind is
// kept here and skipped by layout, a width is clamped by EffectiveWidth,
// and an unknown sender form falls back to the name form in
// SenderColumnForm, as cfg_g treats it.
func ViewFromConfig(lv cfg_g.ListView) View {
	cols := make([]Column, 0, len(lv.Columns)+1)
	hasSubject := false
	for _, c := range lv.Columns {
		if c.Kind == "subject" {
			hasSubject = true
		}
		cols = append(cols, Column{Kind: ColumnKind(c.Kind), Width: c.Width, Form: c.Form})
	}
	if !hasSubject {
		cols = append(cols, Column{Kind: ColSubject})
	}
	return View{Name: lv.Name, Columns: cols}
}

// BuiltinView is the built-in view named name, and whether there is one.
func BuiltinView(name string) (View, bool) {
	for _, v := range BuiltinViews() {
		if v.Name == name {
			return v, true
		}
	}
	return View{}, false
}

// Resolve is v with every hide-when-empty column dropped whose renderer
// would produce only blanks for every message in listing -- the whole
// listing on screen, not only the visible rows, so a column cannot jump
// while scrolling. Listing is normally a few thousand rows at most, and
// each dropped column stops at the first message that has anything to
// show, so resolving once per draw is cheap. The classic view is never
// resolved: it draws every column exactly as it always has.
func (v View) Resolve(listing []email.Email, tagged func(email.ID) bool) View {
	if v.Name == classicViewName {
		return v
	}
	cols := make([]Column, 0, len(v.Columns))
	for _, c := range v.Columns {
		if columnSpecs[c.Kind].hideWhenEmpty && !columnHasContent(c, listing, tagged) {
			continue
		}
		cols = append(cols, c)
	}
	return View{Name: v.Name, Columns: cols}
}

// columnHasContent reports whether c's renderer produces non-space text
// for some message in listing, with tagged saying which messages the user
// has tagged this session (the flags column's "*" mark).
func columnHasContent(c Column, listing []email.Email, tagged func(email.ID) bool) bool {
	for _, e := range listing {
		st := RowStyle{}
		if tagged != nil {
			st.Tagged = tagged(e.ID)
		}
		if cell, ok := c.renderCell(e, 0, 0, st); ok && strings.TrimSpace(cell.Plain()) != "" {
			return true
		}
	}
	return false
}

// HeaderWidth is the cells spent before the subject in a row totalWidth
// cells wide. While the subject would get less than minSubjectWidth cells,
// optional columns drop out in a fixed order -- size, then number, then
// thread -- sparing the subject rather than overflowing into its
// neighbour. The classic view drops only the size, as IndexHeaderWidth
// did, so its header is today's at every width; the further drops begin
// only below the width where that already leaves the subject under its
// minimum, and they apply to every other view.
func (v View) HeaderWidth(totalWidth int) int {
	_, header := v.layout(totalWidth)
	return header
}

// layout resolves v's columns at totalWidth: the known columns that
// survive the narrow-pane drops, in order, and the header width they
// leave the subject. An unknown kind is skipped, as it is when drawn.
func (v View) layout(totalWidth int) ([]Column, int) {
	cols := make([]Column, 0, len(v.Columns))
	for _, c := range v.Columns {
		if _, ok := columnSpecs[c.Kind]; ok {
			cols = append(cols, c)
		}
	}
	dropped := make(map[ColumnKind]bool)
	header := headerCells(cols, dropped)
	for _, kind := range v.narrowDropOrder() {
		if totalWidth-header >= minSubjectWidth {
			break
		}
		if !hasColumnKind(cols, kind) {
			continue
		}
		dropped[kind] = true
		header = headerCells(cols, dropped)
	}
	effective := make([]Column, 0, len(cols))
	for _, c := range cols {
		if !dropped[c.Kind] {
			effective = append(effective, c)
		}
	}
	return effective, header
}

// narrowDropOrder is the order columns give up their cells in a narrow
// pane. Classic drops only size, its behaviour before the column model;
// a general view drops size, then number, then thread.
func (v View) narrowDropOrder() []ColumnKind {
	if v.Name == classicViewName {
		return []ColumnKind{ColSize}
	}
	return []ColumnKind{ColSize, ColNumber, ColThread}
}

// headerCells is the cells before the subject: every surviving column
// before the first subject column, at its effective width plus the
// separator drawn after it.
func headerCells(cols []Column, dropped map[ColumnKind]bool) int {
	header := 0
	for _, c := range cols {
		if c.Kind == ColSubject {
			break
		}
		if dropped[c.Kind] {
			continue
		}
		header += c.EffectiveWidth() + c.Kind.separatorWidth()
	}
	return header
}

func hasColumnKind(cols []Column, kind ColumnKind) bool {
	for _, c := range cols {
		if c.Kind == kind {
			return true
		}
	}
	return false
}

// Row draws one message-list row from the view's columns at totalWidth
// cells: the subject takes what the header leaves, the row is struck
// through when ghosted, padded to totalWidth when highlighted, and never
// drawn wider than totalWidth. It is EmailRowStyled with ClassicView.
func (v View) Row(e email.Email, totalWidth, idx int, st RowStyle) ColoredString {
	return v.drawRow(e, totalWidth, totalWidth-v.HeaderWidth(totalWidth), idx, st)
}

// drawRow is Row with the subject width given, as EmailRowStyled's
// callers pass it: the narrow-pane drops still follow totalWidth, and
// only the subject's own truncation follows subjWidth.
func (v View) drawRow(e email.Email, totalWidth, subjWidth, idx int, st RowStyle) ColoredString {
	// Only a non-classic view marks a cut sender with an ellipsis: the
	// classic view draws byte for byte as it always has.
	st.senderEllipsis = v.Name != classicViewName
	cols, _ := v.layout(totalWidth)
	parts := make([]ColoredString, 0, len(cols)*2)
	for _, col := range cols {
		drawn, ok := col.renderCell(e, subjWidth, idx, st)
		if !ok {
			continue
		}
		parts = append(parts, drawn)
		if sep := col.Kind.separatorWidth(); sep > 0 {
			parts = append(parts, cell(strings.Repeat(" ", sep), ColorDefault, st.Highlight))
		}
	}
	row := joinCols(parts...)
	if st.Ghosted {
		for i := range row.Segments {
			row.Segments[i].Strike = true
			row.Segments[i].Fg = ColorDim
		}
	}
	if st.Highlight {
		row = row.PadRight(totalWidth)
	}
	return row.TruncateTo(totalWidth)
}

// renderCell draws one column of e in the row's style, reporting false for
// a kind with no renderer (an unknown kind, skipped when drawn).
func (c Column) renderCell(e email.Email, subjWidth, idx int, st RowStyle) (ColoredString, bool) {
	switch c.Kind {
	case ColNumber:
		return renderCounterWidth(idx, st.Highlight, c.EffectiveWidth()), true
	case ColThread:
		return renderHiddenWidth(e, st.Highlight, c.EffectiveWidth()), true
	case ColFlags:
		return renderFlags(e, st.Highlight, st.Tagged), true
	case ColIcons:
		return renderIcons(e, st.Highlight), true
	case ColDate:
		return renderDateCell(e, st.Highlight, c.EffectiveWidth()), true
	case ColSender:
		if st.senderEllipsis {
			return renderSenderWithEllipsis(e, st.Highlight, c.EffectiveWidth(), c.Form), true
		}
		return renderSenderForm(e, st.Highlight, c.EffectiveWidth(), c.Form), true
	case ColSize:
		return renderSize(e, st.Highlight), true
	case ColSubject:
		return renderSubject(e, subjWidth, st.Highlight), true
	default:
		return ColoredString{}, false
	}
}
