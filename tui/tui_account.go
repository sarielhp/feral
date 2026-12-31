package tui

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/llm"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func (m *tuiModel) getAccounts() []cfg_acc.AccountConfig {
	if m.Config() != nil && len(m.Config().Accounts) > 0 {
		return m.Config().Accounts
	}
	if m.cfg != nil && len(m.cfg.Accounts) > 0 {
		return m.cfg.Accounts
	}
	return nil
}

func (m *tuiModel) currentAccountIndex() int {
	accounts := m.getAccounts()
	if len(accounts) == 0 {
		return 0
	}
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	for i, a := range accounts {
		if cfg.IsSelected(a) {
			return i
		}
	}
	return 0
}

// currentAccountLabel names the current account for a message, or "This
// account" when there is none to name.
func (m *tuiModel) currentAccountLabel() string {
	accounts := m.getAccounts()
	if idx := m.currentAccountIndex(); idx >= 0 && idx < len(accounts) {
		return accounts[idx].GetDisplayName()
	}
	return "This account"
}

// activeAccountName is the name of the account on screen, which a reply that
// may land after a switch carries so that it is not shown under another one.
func (m *tuiModel) activeAccountName() string {
	if cfg := m.Config(); cfg != nil {
		return string(cfg.SelectedAccount)
	}
	return ""
}

func (m *tuiModel) openAccountOverlay() {
	accounts := m.getAccounts()
	if len(accounts) == 0 {
		return
	}
	m.accountOverlayOpen = true
	m.closeTree()
	m.closeHelp()
	m.showDiag = false
	m.showError = false
	m.accountCursor = m.initialAccountCursor()
}

// activeAccountIndex is the account the overlay should mark and start on:
// the sending account while composing, the browsed one otherwise.
func (m *tuiModel) activeAccountIndex() int {
	if m.mode == modeCompose && m.compose != nil {
		return m.compose.AccountIndex
	}
	return m.currentAccountIndex()
}

func (m *tuiModel) switchAccountByIndex(idx int) (tea.Model, tea.Cmd) {
	accounts := m.getAccounts()
	if len(accounts) == 0 {
		m.accountOverlayOpen = false
		return m, nil
	}
	if idx < 0 || idx >= len(accounts) {
		m.accountOverlayOpen = false
		return m, nil
	}
	m.accountOverlayOpen = false
	if m.mode == modeCompose && m.compose != nil {
		return m.switchComposeAccountTo(idx)
	}
	return m.switchAccount(accounts[idx])
}

func (m *tuiModel) resolveClientForSwitch(acc cfg_acc.AccountConfig) (mailclient.MailClient, error) {
	var cfgToUse *cfg_g.Config
	if m.cfg != nil {
		cfgToUse = m.cfg
	} else if m.Config() != nil {
		cfgToUse = m.Config()
	}
	if m.bk == nil || cfgToUse == nil {
		return nil, nil
	}
	cfgCopy := *cfgToUse
	cfgCopy.SelectedAccount = cfg_g.NameOf(acc)
	return m.bk.clients().ForAccount(&cfgCopy, acc)
}

func (m *tuiModel) initReadStateForAccount() {
	if m.client != nil && m.client.Config() != nil {
		m.isRead = cache.LoadReadState(m.client.Config().AccountCache)
		m.isReplied = cache.LoadRepliedState(m.client.Config().AccountCache)
	}
	if m.isRead == nil {
		m.isRead = make(map[email.ID]bool)
	}
	if m.isReplied == nil {
		m.isReplied = make(map[email.ID]bool)
	}
}

func (m *tuiModel) resetStateForAccountSwitch() {
	m.endListFilter()
	m.endDetailFilter()
	m.clearHistory()
	m.pendingEmails = make(map[email.ID]pendingOpType)
	m.expandedThreads = make(map[threadKey]bool)
	m.rawEmails = nil
	m.emails = nil
	m.eIdx = 0
	m.selectedID = ""
	m.taggedIDs = nil // the next account may have a folder of the same name
	m.indexStart = 0
	m.showList()
	m.detail = ""
	m.clearDetailHeaders()
	m.detailCrypto = nil
	m.attachments = nil
	m.rightVpAttFilename = ""
	m.icsEvents = nil
	m.icsEvent = nil
	m.icsEventIdx = 0
	m.attachmentDrawer = false
	m.summaryQueue = nil
	m.summaryCache = make(map[email.ID]string)
	m.summaryParsedCache = make(map[email.ID]llm.ParsedSummary)
	m.waitingUserSummaryID = ""
	m.currentSummarizingID = ""
	m.summaryInFlight = false
	m.folderSearch = ""
	m.inFolderSearch = false
	m.closeTree()
	m.accountOverlayOpen = false
	m.closeHelp()
	m.showError = false
	m.err = nil
	m.showDiag = false
	m.menuOpen = false
}

func (m *tuiModel) loadAccountFolderCache() {
	// Through the store, not around it. This used to open
	// <account cache>/labels_cache.json and unmarshal it by hand -- the same file
	// name and the same format as DiskCacheStore.GetLabelItems, written out a
	// second time. Two statements of one fact drift, and this one would have
	// drifted silently: a changed file name or format leaves the TUI reading
	// nothing and showing an empty folder list, with no error to explain it.
	var cachedFolders []label.Item
	if m.client != nil && m.client.Config() != nil {
		if dir := m.client.Config().AccountCache; !dir.IsZero() {
			store := &cache.DiskCacheStore{Dir: dir}
			if items, err := store.GetLabelItems(); err == nil {
				cachedFolders = items
			}
		}
	}

	targetFolder := "INBOX"
	if m.client != nil {
		targetFolder = m.client.InboxFolder().String()
	}

	if len(cachedFolders) == 0 {
		m.globalFolders = nil
		m.globalTree = nil
		m.folders = nil
		m.tree = nil
		m.entries = nil
		m.setCurrentFolder(targetFolder)
		return
	}

	m.globalFolders = cachedFolders
	m.globalTree = label.BuildLabelTree(cachedFolders)
	m.folders = cachedFolders
	m.tree = label.BuildLabelTree(cachedFolders)
	m.buildEntries()
	m.setCurrentFolder(label.ResolveFolder(cachedFolders, targetFolder, "INBOX"))
}

func (m *tuiModel) switchAccount(acc cfg_acc.AccountConfig) (tea.Model, tea.Cmd) {
	slog.Info("switchAccount called", slog.String("accountName", acc.Name), slog.String("displayName", acc.GetDisplayName()))

	newClient, err := m.resolveClientForSwitch(acc)
	if err != nil {
		m.err = err
		m.showError = true
		return m, nil
	}

	// Keyed by the account being left, so before the client changes.
	m.rememberPosition()
	m.recordVisit(m.currentF, "")
	if newClient != nil {
		m.client = newClient
	} else if m.Config() != nil {
		m.Config().SelectedAccount = cfg_g.NameOf(acc)
	}
	if m.cfg != nil {
		m.cfg.SelectedAccount = cfg_g.NameOf(acc)
	}

	m.initReadStateForAccount()
	m.resetStateForAccountSwitch()
	m.foldersFetching = false
	m.foldersFetchPending = false
	m.foldersFetchGen++
	m.loadAccountFolderCache()
	m.loadCachedEmailsForFolder(m.currentF)

	var cmds []tea.Cmd
	if m.client != nil {
		cmds = append(cmds, m.bgFetchFoldersCmd())
		if m.currentF != "" {
			if len(m.emails) == 0 {
				m.showLoad = "Downloading..."
			} else {
				m.showLoad = ""
			}
			cmds = append(cmds, m.loadEmailsCmd(m.currentF))
		}
	}
	cmds = append(cmds, tea.ClearScreen)

	return m, tea.Batch(cmds...)
}

func (m *tuiModel) kAccountOverlay(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := m.accountRows()
	s := k.String()
	switch {
	case s == "esc" || s == "q" || s == "a" || s == "A":
		m.accountOverlayOpen = false
		return m, nil
	case s == "up" || s == "k":
		if len(rows) > 0 {
			m.accountCursor--
			if m.accountCursor < 0 {
				m.accountCursor = len(rows) - 1
			}
		}
	case s == "down" || s == "j" || s == "tab":
		if len(rows) > 0 {
			m.accountCursor++
			if m.accountCursor >= len(rows) {
				m.accountCursor = 0
			}
		}
	case s == "enter" || s == " ":
		return m.switchAccountRow(m.accountCursor)
	case s == "l" || s == "L":
		if row, ok := m.accountRowAt(m.accountCursor); ok {
			targetAcc := m.getAccounts()[row.account]
			return m, m.loginAccountCmd(targetAcc)
		}
	case len(s) == 1 && s[0] >= '1' && s[0] <= '9':
		// A digit names an account (its [n] badge), which sends as its
		// primary address even in compose.
		num := int(s[0] - '0')
		if rowIdx, ok := m.primaryRowForAccount(num - 1); ok {
			return m.switchAccountRow(rowIdx)
		}
	}
	return m, nil
}

type accountLoginFinishedMsg struct {
	acc cfg_acc.AccountConfig
	err error
}

func (m *tuiModel) loginAccountCmd(acc cfg_acc.AccountConfig) tea.Cmd {
	// os.Args[0] is no fallback: started as a link, it names the link, whose
	// preset would then be put in front of the login arguments.
	bin, err := os.Executable()
	if err != nil || bin == "" {
		if bin, err = exec.LookPath(cfg_g.AppName); err != nil {
			bin = cfg_g.AppName
		}
	}
	c := exec.Command(bin, m.loginArgs(acc.Name)...)
	return runProgram(c, func(execErr error) tea.Msg {
		return accountLoginFinishedMsg{
			acc: acc,
			err: execErr,
		}
	})
}

func renderAccountOverlay(m *tuiModel) string {
	t := m.theme.Theme()
	accounts := m.getAccounts()
	curIdx := m.activeAccountIndex()
	title := "       SWITCH ACCOUNT"
	if m.mode == modeCompose && m.compose != nil {
		title = "       SEND FROM ACCOUNT"
	}

	var lines []string
	headerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg)))

	lines = append(lines, headerStyle.Render(title))
	lines = append(lines, "")

	if len(accounts) == 0 {
		lines = append(lines, "  No configured accounts found.")
	} else {
		for rowIdx, pickerRow := range m.accountRows() {
			i := pickerRow.account
			acc := accounts[i]

			var prefix string
			var rowStyle lipgloss.Style
			if rowIdx == m.accountCursor {
				prefix = "> "
				rowStyle = lipgloss.NewStyle().
					Bold(true).
					Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg)))
			} else {
				prefix = "  "
				rowStyle = lipgloss.NewStyle().
					Foreground(lipgloss.Color(t.Get(render.ColorFg)))
			}

			// In compose, an account's send-as addresses are
			// rows of their own under it.
			if pickerRow.sendAs != nil {
				row := prefix + rowStyle.Render("  as "+pickerRow.sendAs.Address)
				lines = append(lines, rowZone(frameAccount, rowIdx, 0, row))
				continue
			}

			numStr := fmt.Sprintf("[%d]", i+1)
			name := acc.GetDisplayName()
			accType := strings.ToUpper(acc.Type)
			if accType == "" {
				accType = "MAIL"
			}
			user := acc.Username

			typeBadge := lipgloss.NewStyle().
				Foreground(lipgloss.Color(t.Get(render.ColorDate))).
				Render(fmt.Sprintf("[%s]", accType))

			roBadge := ""
			if acc.ReadOnly || (m.Config() != nil && m.Config().ReadOnly) || (m.cfg != nil && m.cfg.ReadOnly) {
				roBadge = " " + lipgloss.NewStyle().
					Foreground(lipgloss.Color(t.Get(render.ColorDate))).
					Render("[RO]")
			}

			activeBullet := ""
			if i == curIdx {
				activeBullet = " " + lipgloss.NewStyle().
					Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg))).
					Render("●")
			}

			var desc string
			if user != "" && user != name {
				desc = fmt.Sprintf("%-4s %s %s%s  (%s)%s", numStr, terminal.Pad(name, 14), typeBadge, roBadge, user, activeBullet)
			} else {
				desc = fmt.Sprintf("%-4s %s %s%s%s", numStr, terminal.Pad(name, 14), typeBadge, roBadge, activeBullet)
			}

			row := prefix + rowStyle.Render(desc)
			lines = append(lines, rowZone(frameAccount, rowIdx, 0, row))
		}
	}

	lines = append(lines, "")
	dialogWidth := min(72, max(20, m.width-4))
	if m.width > 0 && dialogWidth > m.width {
		dialogWidth = m.width
	}
	innerWidth := max(10, dialogWidth-4) // accounting for Padding(1, 2)

	helpLeft := "Enter/1-9: Select  │  l: Login  │  j/k: Nav  │  Esc: Cancel"
	helpRight := "●=active"
	if innerWidth < len(helpLeft)+len(helpRight)+2 {
		helpLeft = "1-9: Select  │  l: Login  │  Esc: Cancel"
	}
	if innerWidth < len(helpLeft)+len(helpRight)+2 {
		helpLeft = "Enter: Select  │  l: Login  │  Esc: Cancel"
	}

	var footer string
	if gap := innerWidth - len(helpLeft) - len(helpRight); gap > 0 {
		footer = helpLeft + strings.Repeat(" ", gap) + helpRight
	} else {
		footer = helpLeft + "  " + helpRight
	}

	helpStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(t.Get(render.ColorDate)))
	lines = append(lines, helpStyle.Render(markHints(footer,
		hint{"Enter/1-9: Select", "enter"}, hint{"Enter: Select", "enter"}, hint{"l: Login", "l"}, hint{"Esc: Cancel", "esc"})))

	content := strings.Join(lines, "\n")
	dialog := lipgloss.NewStyle().
		Width(dialogWidth).
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(t.Get(render.ColorBorder))).
		Padding(1, 2).
		Render(content)

	return lipgloss.NewStyle().
		Width(m.width).
		Height(max(10, m.height-m.errorBannerRows())).
		Align(lipgloss.Center, lipgloss.Center).
		Render(dialog)
}

// loginArgs is the command line of the sign-in the TUI hands the terminal to.
// It carries --read-only and --dry-run on: without them the child loaded the
// configuration as a writer and could rewrite config.json while the session
// that started it promised not to.
func (m *tuiModel) loginArgs(account string) []string {
	var args []string
	if cfg := m.cfg; cfg != nil && cfg.DryRun {
		args = append(args, "--dry-run")
	} else if m.isAccountReadOnly() {
		args = append(args, "--read-only")
	}
	return append(args, "account", "login", account)
}
