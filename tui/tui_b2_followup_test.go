package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// The folder tree's key bar wraps at narrow widths. The tree must count the
// rows that bar takes, so the error banner under it still fits instead of
// being dropped off the bottom, and the bar's hints stay whole.
func TestFolderTree_ErrorBannerAndKeyBarAtEverySize(t *testing.T) {
	errText := "invented folder failure"
	for _, size := range []struct {
		name string
		w, h int
	}{
		{"120x40", 120, 40},
		{"80x24", 80, 24},
		{"60x20", 60, 20},
		{"40x15", 40, 15},
	} {
		t.Run(size.name, func(t *testing.T) {
			m := folderBarModel(t)
			m.width, m.height = size.w, size.h
			m.err, m.showError = errors.New(errText), true

			screen := screenText(m)
			lines := strings.Split(screen, "\n")
			if len(lines) != size.h {
				t.Errorf("view has %d lines, want %d:\n%s", len(lines), size.h, screen)
			}
			if len(lines) == 0 || !strings.Contains(lines[0], "[Folders]") {
				t.Errorf("line 0 is not the tree's title row: %q", firstLine(lines))
			}
			if !strings.Contains(screen, errText) {
				t.Errorf("error banner missing from the tree:\n%s", screen)
			}
			for _, line := range tooWide(screen, size.w) {
				t.Errorf("line is wider than %d cells: %q", size.w, line)
			}
			for _, hint := range []string{"F:Close", "/:Search", "Tab:Subtree", "Enter:Select", "j/k:Nav", "q:Close"} {
				if !strings.Contains(screen, hint) {
					t.Errorf("key bar lacks the whole hint %q:\n%s", hint, screen)
				}
			}
			if strings.Contains(screen, "q:Quit") {
				t.Errorf("key bar still says q:Quit:\n%s", screen)
			}
		})
	}
}

// Every screen the FSM can reach keeps its own rows within the terminal and
// leaves room for the error banner, so a failure under a screen is never
// clipped off the bottom.
func TestAllScreens_ErrorBannerFitsAt60x20(t *testing.T) {
	fsmIsolate(t)
	// A screen that deliberately draws no banners belongs here with the
	// reason: none does now -- even the full-screen overlays reserve the row.
	hidden := map[screen]string{}
	errText := "invented screen failure"
	targets := sortedFSMTargets()
	type bannerOutcome struct {
		target screen
		got    screen
		screen string
		lines  int
		height int
		hasErr bool
	}
	outcomes := make([]bannerOutcome, len(targets))
	runFSMTargets(targets, func(idx int, target screen) {
		d := newFSMDriver(t, newFSMMailbox(t))
		d.m.width, d.m.height = 60, 20
		d.deliver(tea.WindowSizeMsg{Width: 60, Height: 20})
		for _, k := range fsmPaths[target] {
			d.press(k)
		}
		got := d.m.keyScreen()
		if got != target {
			outcomes[idx] = bannerOutcome{target: target, got: got}
			return
		}
		if _, deliberate := hidden[target]; deliberate {
			outcomes[idx] = bannerOutcome{target: target, got: got}
			return
		}
		d.m.err, d.m.showError = errors.New(errText), true
		view := screenText(d.m)
		outcomes[idx] = bannerOutcome{
			target: target,
			got:    got,
			screen: view,
			lines:  len(strings.Split(view, "\n")),
			height: d.m.height,
			hasErr: strings.Contains(view, errText),
		}
	})
	for _, o := range outcomes {
		if o.got != o.target {
			t.Errorf("%s: keys %q reached %s, want %s", o.target, fsmPaths[o.target], o.got, o.target)
			continue
		}
		if reason, deliberate := hidden[o.target]; deliberate {
			t.Logf("%s hides the banner deliberately: %s", o.target, reason)
			continue
		}
		if o.lines > o.height {
			t.Errorf("%s: view has %d lines, want at most %d:\n%s", o.target, o.lines, o.height, o.screen)
		}
		if !o.hasErr {
			t.Errorf("error banner missing from %s:\n%s", o.target, o.screen)
		}
	}
}
