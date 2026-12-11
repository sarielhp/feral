package cfg_g

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// User list views (plans/list_views.md, "Built-in views" and "Config and
// sync"): config.json's optional "list_views", an ordered list of named
// column layouts for the TUI's message list. A view's identity is its name:
// sync merges the list by name with each view taken whole, as a link is
// merged by its name in cfg_g/pull.go and cfg_g/merge3.go. The view in use
// is this machine's tui_state.json, never synced.
//
// This package does not import tui/render, so the column kinds and their
// width ranges are declared twice -- here for validation, and in
// tui/render for drawing. TestListViewColumnRangesInCfgAgreeWithRender
// (in tui/render) fails when the two tables drift apart, which is how the
// duplication stays honest.

// ListViewColumn is one column of a user list view, as written in
// config.json. Kind is a column kind ("sender", "date", ...); an unknown
// kind is kept here and skipped when drawn. Width 0 (omitted) means the
// kind's default; a width outside the kind's range is clamped when drawn.
// Form is a sender column's form ("name", "short" or "address"); other
// kinds ignore it. Extra holds keys this build does not know, so a save
// keeps what a newer build, or a hand edit, put on the column.
type ListViewColumn struct {
	Kind  string `json:"kind"`
	Width int    `json:"width,omitempty"`
	Form  string `json:"form,omitempty"`

	Extra map[string]json.RawMessage `json:"-"`
}

// ListView is one entry of config.json's "list_views": a name and its
// columns, in drawing order. Extra holds unknown keys, as a column's does.
type ListView struct {
	Name    string           `json:"name"`
	Columns []ListViewColumn `json:"columns"`

	Extra map[string]json.RawMessage `json:"-"`
}

// UnmarshalJSON reads a column, keeping the keys this build does not know.
func (c *ListViewColumn) UnmarshalJSON(data []byte) error {
	type alias ListViewColumn
	var known alias
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}
	extra, err := unknownJSONFields(data, "kind", "width", "form")
	if err != nil {
		return err
	}
	*c = ListViewColumn(known)
	c.Extra = extra
	return nil
}

// MarshalJSON writes a column with its unknown keys restored.
func (c ListViewColumn) MarshalJSON() ([]byte, error) {
	type alias ListViewColumn
	return marshalWithExtra(alias(c), c.Extra)
}

// UnmarshalJSON reads a view, keeping the keys this build does not know.
func (v *ListView) UnmarshalJSON(data []byte) error {
	type alias ListView
	var known alias
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}
	extra, err := unknownJSONFields(data, "name", "columns")
	if err != nil {
		return err
	}
	*v = ListView(known)
	v.Extra = extra
	return nil
}

// MarshalJSON writes a view with its unknown keys restored.
func (v ListView) MarshalJSON() ([]byte, error) {
	type alias ListView
	return marshalWithExtra(alias(v), v.Extra)
}

// unknownJSONFields is data as an object with the known keys removed: what
// this build does not know, kept byte for byte.
func unknownJSONFields(data []byte, known ...string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for _, k := range known {
		delete(fields, k)
	}
	if len(fields) == 0 {
		return nil, nil
	}
	return fields, nil
}

// marshalWithExtra is v marshalled with extra's keys restored over it.
func marshalWithExtra(v any, extra map[string]json.RawMessage) ([]byte, error) {
	if len(extra) == 0 {
		return json.Marshal(v)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for k, raw := range extra {
		fields[k] = raw
	}
	return json.Marshal(fields)
}

// builtinListViewNames are the views tui/render always provides, which a
// user view may not take: a name that matches one would shadow it.
var builtinListViewNames = []string{"classic", "compact", "senders"}

// ListViewColumnRange is one column kind's width table, as drawn:
// Def is the width when none is written, Min and Max bound a written
// width (Max 0 is unbounded, the subject taking the rest), and Fixed
// kinds ignore a written width altogether.
type ListViewColumnRange struct {
	Def, Min, Max int
	Fixed         bool
}

// listViewColumnRanges is the kinds of plans/list_views.md ("The model"),
// mirrored from tui/render's columnSpecs -- see the file comment. The
// agreement test fails if the two part company.
var listViewColumnRanges = map[string]ListViewColumnRange{
	"number":  {Def: 4, Min: 3, Max: 6},
	"thread":  {Def: 2, Min: 1, Max: 3},
	"flags":   {Def: 4, Min: 4, Max: 4, Fixed: true},
	"icons":   {Def: 4, Min: 4, Max: 4, Fixed: true},
	"date":    {Def: 8, Min: 5, Max: 10},
	"sender":  {Def: 20, Min: 8, Max: 40},
	"size":    {Def: 6, Min: 6, Max: 6, Fixed: true},
	"subject": {Def: 0, Min: 16, Max: 0},
}

// ListViewColumnRangeFor is kind's width range, and whether kind is one
// the list draws.
func ListViewColumnRangeFor(kind string) (ListViewColumnRange, bool) {
	r, ok := listViewColumnRanges[kind]
	return r, ok
}

// ListViewColumnKinds are the column kinds the list draws, sorted.
func ListViewColumnKinds() []string {
	kinds := make([]string, 0, len(listViewColumnRanges))
	for kind := range listViewColumnRanges {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	return kinds
}

// CheckListViews reports what is wrong with views, one warning per
// problem: a name a view cannot carry, a built-in's or a repeated name, an
// unknown column kind, a width outside its kind's range, an unknown
// sender form, or no subject column. It never fails a load -- the TUI and
// `config check` both report these and carry on, skipping or repairing as
// ValidListViews describes.
func CheckListViews(views []ListView) []string {
	_, warnings := analyseListViews(views)
	return warnings
}

// ValidListViews is views as drawn: a view with an empty or malformed
// name, a built-in's name or a repeated name is dropped (the first of a
// name stands), an unknown column kind is dropped, an unknown sender form
// becomes "name", and a view with no subject column gains one at the end.
// Widths are left as written: tui/render clamps them when drawn. The
// views it returns are copies; views as written are untouched.
func ValidListViews(views []ListView) []ListView {
	valid, _ := analyseListViews(views)
	return valid
}

// analyseListViews is the one pass behind CheckListViews and
// ValidListViews, so the warnings and the skipping always agree.
func analyseListViews(views []ListView) ([]ListView, []string) {
	seen := map[string]bool{}
	var valid []ListView
	var warnings []string
	for i, view := range views {
		if problem := listViewNameProblem(i, view.Name, seen); problem != "" {
			warnings = append(warnings, problem)
			continue
		}
		seen[strings.ToLower(view.Name)] = true
		cleaned, viewWarnings := cleanListView(view)
		warnings = append(warnings, viewWarnings...)
		valid = append(valid, cleaned)
	}
	return valid, warnings
}

// listViewNameProblem is why the view at index named name is skipped, or
// "" when it may stand: seen holds the lower-cased names already taken.
func listViewNameProblem(index int, name string, seen map[string]bool) string {
	switch {
	case name == "":
		return fmt.Sprintf("list_views[%d]: name is empty; view skipped", index)
	case !validListViewName(name):
		return fmt.Sprintf("list view %q: name may hold only letters, digits, '-' and '_'; view skipped", name)
	case isBuiltinListViewName(name):
		return fmt.Sprintf("list view %q: a built-in view has that name; view skipped", name)
	case seen[strings.ToLower(name)]:
		return fmt.Sprintf("list view %q: repeated name; view skipped", name)
	}
	return ""
}

func validListViewName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if !isListViewNameRune(r) {
			return false
		}
	}
	return true
}

func isListViewNameRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return r == '-' || r == '_'
}

func isBuiltinListViewName(name string) bool {
	return slices.ContainsFunc(builtinListViewNames, func(b string) bool {
		return strings.EqualFold(b, name)
	})
}

// cleanListView is view with its unusable columns dropped and a subject
// appended when it has none, and the warnings that produced it.
func cleanListView(view ListView) (ListView, []string) {
	cols := make([]ListViewColumn, 0, len(view.Columns))
	var warnings []string
	hasSubject := false
	for _, col := range view.Columns {
		rng, known := ListViewColumnRangeFor(col.Kind)
		if !known {
			warnings = append(warnings, fmt.Sprintf("list view %q: unknown column kind %q; column skipped", view.Name, col.Kind))
			continue
		}
		if col.Kind == "subject" {
			hasSubject = true
		}
		if col.Width != 0 && widthOutsideRange(col.Width, rng) {
			warnings = append(warnings, fmt.Sprintf("list view %q: %s column width %d is outside its %s; clamped when drawn", view.Name, col.Kind, col.Width, widthRangeText(rng)))
		}
		if col.Kind == "sender" && !validSenderForm(col.Form) {
			warnings = append(warnings, fmt.Sprintf("list view %q: sender column form %q is unknown; treated as \"name\"", view.Name, col.Form))
			col.Form = "name"
		}
		cols = append(cols, col)
	}
	if !hasSubject {
		warnings = append(warnings, fmt.Sprintf("list view %q: no subject column; a subject column is added when drawn", view.Name))
		cols = append(cols, ListViewColumn{Kind: "subject"})
	}
	cleaned := view
	cleaned.Columns = cols
	return cleaned, warnings
}

// widthOutsideRange reports whether w is outside r's range: below its
// minimum, or above its maximum when it has one. A fixed kind's minimum
// and maximum are its one width.
func widthOutsideRange(w int, r ListViewColumnRange) bool {
	if w < r.Min {
		return true
	}
	return r.Max > 0 && w > r.Max
}

func widthRangeText(r ListViewColumnRange) string {
	switch {
	case r.Fixed:
		return fmt.Sprintf("fixed width %d", r.Def)
	case r.Max == 0:
		return fmt.Sprintf("at least %d", r.Min)
	}
	return fmt.Sprintf("%d-%d", r.Min, r.Max)
}

func validSenderForm(form string) bool {
	switch form {
	case "", "name", "short", "address":
		return true
	}
	return false
}
