package tui

import (
	"time"

	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"os"
	"sync"
	"testing"
)

// The tests drive real key handlers, and some of those hand files to the
// desktop. No test may start a program on the developer's machine, so the
// whole package runs with the opener replaced by a recorder.
var (
	openedFilesMu sync.Mutex
	openedFiles   []string

	openedBrowserFilesMu sync.Mutex
	openedBrowserFiles   []string
)

func recordOpenedFile(path string) {
	openedFilesMu.Lock()
	defer openedFilesMu.Unlock()
	openedFiles = append(openedFiles, path)
}

func recordOpenedBrowserFile(path string, _ string) error {
	openedBrowserFilesMu.Lock()
	defer openedBrowserFilesMu.Unlock()
	openedBrowserFiles = append(openedBrowserFiles, path)
	return nil
}

// HOME is redirected as well: anything that still derives a path from it,
// such as the drafts fallback or the signature file, lands in a scratch
// directory rather than the developer's.
func TestMain(m *testing.M) {
	openSystemFile = recordOpenedFile
	noticeExpiry = func(time.Duration) tea.Cmd { return func() tea.Msg { return noticeExpiredMsg{} } }
	unspamMinDuration = 0
	openBrowserFile = recordOpenedBrowserFile
	home, err := os.MkdirTemp(testTempRoot(), "feral_tui_home_")
	if err != nil {
		// Running on without the redirect would reach the real HOME.
		fmt.Fprintln(os.Stderr, "cannot create a scratch HOME:", err)
		os.Exit(1)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	if home != "" {
		os.RemoveAll(home)
	}
	os.Exit(code)
}

// onlyNoticeExpiry reports whether cmd is nothing but a notice expiry --
// what a refused key returns now that a notice schedules its own redraw:
// no action was dispatched. nil also counts (nothing at all happened).
func onlyNoticeExpiry(cmd tea.Cmd) bool {
	if cmd == nil {
		return true
	}
	_, ok := cmd().(noticeExpiredMsg)
	return ok
}
