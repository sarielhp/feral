package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/tui/render"
)

// MakeLabelLine takes the pane width and pads a cursor row to width-2, but
// never truncates: a folder name wider than the pane (an ordinary long
// Japanese name at a narrow terminal) draws cells past the edge, wrapping
// the tree panel and pushing rows off it. A row must fit the width it was
// given, as EmailRowStyled fits totalWidth.
func TestLabelLineWidth(t *testing.T) {
	name := strings.Repeat("日本語フォルダ", 8)
	node := &label.TreeNode{Name: name, FullName: name, MessagesTotal: 3, MessagesUnread: 1}
	entry := label.TreeEntry{Text: name, Node: node}
	for _, cursor := range []bool{false, true} {
		plain := ansi.Strip(render.MakeLabelLine(entry, cursor, render.NewDefaultTheme(), 40))
		if w := ansi.StringWidth(plain); w > 40 {
			t.Errorf("cursor=%v: label line is %d cells at width 40: %q", cursor, w, plain)
		}
		if !strings.Contains(plain, "日本語") {
			t.Errorf("cursor=%v: label line lost the folder name: %q", cursor, plain)
		}
	}
}
