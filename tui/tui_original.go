package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/email"
)

// loadFetchingOriginal is the busy notice while the message being replied to
// or forwarded is fetched.
const loadFetchingOriginal = "Fetching the message..."

// originalFetchedMsg carries the message a reply or a forward is made from:
// open goes on to the editor.
type originalFetchedMsg struct {
	seq  uint64
	id   email.ID
	open func() tea.Cmd
	err  error
}

// fetchOriginal runs fetch in the background and then what it returns on the
// update loop. The fetch used to run on that loop, so replying to a message
// that was not downloaded yet froze the screen until the server answered.
func (m *tuiModel) fetchOriginal(id email.ID, fetch func() (func() tea.Cmd, error)) tea.Cmd {
	m.originalSeq++
	seq := m.originalSeq
	m.originalWait = seq
	m.showLoad = loadFetchingOriginal
	m.loadEscNoted = false
	return func() tea.Msg {
		open, err := fetch()
		return originalFetchedMsg{seq: seq, id: id, open: open, err: err}
	}
}

// forgetOriginal gives up on a message being fetched for a reply or a
// forward: one that arrives later opens nothing.
func (m *tuiModel) forgetOriginal() {
	m.originalWait = 0
	if m.showLoad == loadFetchingOriginal {
		m.showLoad = ""
	}
}

// handleOriginalFetched opens the editor, unless the user has dismissed the
// wait, begun something else, or -- when another load took the notice down --
// moved to another message since.
func (m *tuiModel) handleOriginalFetched(msg originalFetchedMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.originalWait {
		return m, nil
	}
	covered := m.showLoad == loadFetchingOriginal
	m.forgetOriginal()
	if m.mode == modeCompose || (!covered && m.currentEmailID() != msg.id) {
		return m, nil
	}
	if msg.err != nil {
		return m, func() tea.Msg { return composeEditorFinishedMsg{err: msg.err} }
	}
	return m, msg.open()
}
