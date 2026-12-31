package tui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/filebrowser"
	"github.com/sarielhp/feral/terminal"
)

// noticeTTL is how long a done or info notice stays on screen, drawn
// over the bottom line or the last content row so nothing shifts.
const noticeTTL = 2 * time.Second

// simulatedNoticeTTL is how long a "Simulated: would ..." notice stays:
// a refusal the user may be reading, a little longer than a confirmation.
const simulatedNoticeTTL = 3 * time.Second

// saveStatusTTL is how long a status set directly on saveStatus stays when a
// screen draws it as its transient status line.
const saveStatusTTL = 4 * time.Second

// undoSpamTTL is how long the undo-spam banner stays.
const undoSpamTTL = 3 * time.Second

// noticeKind says what a notice means, and so how it is coloured and how
// long it stays. noticeDone is the zero value, for a notice set directly.
type noticeKind int

const (
	noticeDone noticeKind = iota
	noticeInfo
	noticeSimulated
)

// ttl is how long a notice of this kind stays on screen.
func (k noticeKind) ttl() time.Duration {
	if k == noticeSimulated {
		return simulatedNoticeTTL
	}
	return noticeTTL
}

// messageReadyToSaveMsg carries a message F2 fetched, to be saved where the
// user chooses.
type messageReadyToSaveMsg struct {
	owner email.ID
	name  string
	raw   []byte
	err   error
}

// noticeExpiredMsg redraws the screen once a notice has timed out.
type noticeExpiredMsg struct{}

// saveDirPattern is the configured attachment save directory.
func (m *tuiModel) saveDirPattern() string {
	if cfg := m.Config(); cfg != nil {
		return cfg.AttachmentSaveDir
	}
	if m.cfg != nil {
		return m.cfg.AttachmentSaveDir
	}
	return ""
}

// saveCurrentMessage fetches the selected message for F2 -- in the
// background, because it may have to be downloaded first -- and then asks
// where to save it.
//
// Writing a file the user asked for is not a server mutation, so this is
// allowed under --read-only.
func (m *tuiModel) saveCurrentMessage() (tea.Model, tea.Cmd) {
	return m.startSaveMessageToDisk(m.currentEmailID())
}

// handleMessageReadyToSave opens the save dialog -- the one the attachment
// drawer uses -- in the directory the program was started from. F2 used to
// write straight into the attachment save directory, which from inside the
// TUI looked like a file going somewhere arbitrary.
func (m *tuiModel) handleMessageReadyToSave(msg messageReadyToSaveMsg) (tea.Model, tea.Cmd) {
	if msg.owner != "" && (!m.savingMessageToDisk || msg.owner != m.ownerKey(m.savingMessageID)) {
		return m, nil
	}
	if msg.err != nil {
		m.savingMessageToDisk = false
		m.savingMessageID = ""
		m.err = fmt.Errorf("saving message: %w", msg.err)
		m.showError = true
		return m, nil
	}
	dir, err := os.Getwd()
	if err != nil {
		dir, _ = os.UserHomeDir()
	}
	m.openSaveDialog(dir, email.Attachment{Filename: msg.name, Data: msg.raw})
	m.savingMessageToDisk = true
	return m, nil
}

// openAttachmentSaveDialog opens the save dialog for an attachment in the
// directory feral was started from; the configured attachment directory
// is one key away, as a jump. The dialog used to open in the configured
// directory, a dated path that was never where the user was working.
func (m *tuiModel) openAttachmentSaveDialog(att email.Attachment) {
	m.openSaveDialog(m.saveStartDir(), att)
}

// saveStartDir is where a save dialog opens: the working directory feral
// was started from, or home when it cannot be read.
func (m *tuiModel) saveStartDir() string {
	if dir, err := os.Getwd(); err == nil {
		return dir
	}
	home, _ := os.UserHomeDir()
	return home
}

// saveLocations are the directories the save dialog's digit keys jump to:
// the start directory, the configured attachment directory for today, the
// directory the last save in this session went to, and the configured
// save_locations (Downloads and home unless the config says otherwise), each
// expanded like attachment_save_dir. SetLocations drops the duplicates.
func (m *tuiModel) saveLocations() []filebrowser.Location {
	locs := []filebrowser.Location{{Path: m.saveStartDir()}}
	if pattern := m.saveDirPattern(); pattern != "" {
		if dir, err := cfg_g.ExpandSavePath(pattern, time.Now()); err == nil {
			locs = append(locs, filebrowser.Location{Path: dir})
		}
	}
	if m.lastSaveDir != "" {
		locs = append(locs, filebrowser.Location{Path: m.lastSaveDir})
	}
	for _, pattern := range m.configuredSaveLocations() {
		if dir, err := cfg_g.ExpandSavePath(pattern, time.Now()); err == nil {
			locs = append(locs, filebrowser.Location{Path: dir})
		}
	}
	return locs
}

// configuredSaveLocations is the save_locations list, or its default.
func (m *tuiModel) configuredSaveLocations() []string {
	if cfg := m.Config(); cfg != nil {
		return cfg.SaveLocationsOrDefault()
	}
	if m.cfg != nil {
		return m.cfg.SaveLocationsOrDefault()
	}
	return cfg_g.DefaultSaveLocations
}

// openSaveDialog is the one way the save dialog opens, so no earlier save
// can leave state behind for the next.
func (m *tuiModel) openSaveDialog(dir string, att email.Attachment) {
	m.fileBrowser = filebrowser.New(dir, att.Filename, m.width, m.height)
	m.fileBrowser.SetLocations(m.saveLocations())
	m.fileBrowserOpen = true
	m.pendingSaveAtt = att
	m.saveStatus = ""
}

// messageFileName names a saved message by its date and short ID
// (email.MessageFileStem), never its subject; writeNewFile adds _2, _3 when
// the name is taken.
func messageFileName(id email.ID, raw []byte) string {
	var date time.Time
	if em := email.ParseReader(bytes.NewReader(raw), id, ""); em != nil {
		date = em.EmailDate
	}
	return email.MessageFileStem(id, date) + ".eml"
}

// writeNewFile creates name in dir, or name_2, name_3 and so on before the
// extension when that exists: a save never overwrites an earlier file.
func writeNewFile(dir, name string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("creating %s: %w", dir, err)
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 1; n < 1000; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s_%d%s", stem, n, ext)
		}
		path := filepath.Join(dir, candidate)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return "", fmt.Errorf("writing %s: %w", path, werr)
		}
		return path, nil
	}
	return "", fmt.Errorf("too many files named %s in %s", name, dir)
}

// showNoticeKind puts a notice of kind k up and schedules the redraw
// that takes it down at its expiry, so the line it covers comes back
// without a key press.
func (m *tuiModel) showNoticeKind(text string, k noticeKind) tea.Cmd {
	m.notice = text
	m.noticeKind = k
	m.noticeTime = time.Now()
	return noticeExpiry(k.ttl())
}

// noticeExpiry is the redraw at a notice's expiry. Tests replace it with
// one that answers at once, so a refusal's tick can be run and checked to
// be nothing but that redraw.
var noticeExpiry = func(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return noticeExpiredMsg{} })
}

// showNotice puts a transient confirmation of something done up.
func (m *tuiModel) showNotice(text string) tea.Cmd {
	return m.showNoticeKind(text, noticeDone)
}

// showInfoNotice puts a transient piece of information up, for callers
// that report something rather than confirm an action.
func (m *tuiModel) showInfoNotice(text string) tea.Cmd {
	return m.showNoticeKind(text, noticeInfo)
}

// noticeVisible reports whether a notice is still on screen.
func (m *tuiModel) noticeVisible() bool {
	return m.notice != "" && time.Since(m.noticeTime) < m.noticeKind.ttl()
}

// saveStatusFresh reports whether saveStatus holds a status still within its
// TTL: screens that draw it themselves, and the list/message transient line
// that falls back to it, show it only while fresh.
func (m *tuiModel) saveStatusFresh() bool {
	return m.saveStatus != "" && time.Since(m.saveStatusTime) < saveStatusTTL
}

// noticeColours are a kind's background and foreground. render.Theme has
// named colour slots, but nothing a user can change them through --
// `feral utils color` only tests the terminal -- so the kinds keep
// constants here beside their rendering, as the undo-spam banner does.
func noticeColours(k noticeKind) (bg, fg string) {
	switch k {
	case noticeInfo:
		return "#1565c0", "#ffffff"
	case noticeSimulated:
		return "#ff8f00", "#000000"
	default:
		return "#2e7d32", "#ffffff"
	}
}

// renderNotice draws the notice full width with a one-space margin, cut
// to the width before styling so it is never wider than the screen and
// never wraps onto a second row.
func renderNotice(m *tuiModel) string {
	return renderNoticeText(m, m.notice, m.noticeKind)
}

// renderNoticeText draws text as a notice of kind k, cut to the screen width.
func renderNoticeText(m *tuiModel, text string, k noticeKind) string {
	bg, fg := noticeColours(k)
	if k == noticeDone {
		text = " ✔ " + text + " "
	} else {
		text = " " + text + " "
	}
	if m.width > 0 {
		text = terminal.Truncate(text, m.width)
	}
	return lipgloss.NewStyle().
		Width(m.width).
		MaxWidth(m.width).
		MaxHeight(1).
		Background(lipgloss.Color(bg)).
		Foreground(lipgloss.Color(fg)).
		Bold(true).
		Render(text)
}
