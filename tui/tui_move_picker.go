package tui

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
)

// The ;a move prompt's folder picker: while the prompt is open, up to
// movePickerLimit destinations are drawn directly above its bottom line,
// covering the message list's bottom rows (see coverWithMovePicker). The
// folders are listed when the prompt opens, in a tea.Cmd, for every
// configured account; the results live on the model only for the prompt's
// life. Picking one never changes how the move itself runs: Tab and Enter
// hand the existing parser (parseMoveTarget) exactly the text a person
// could have typed.

const movePickerLimit = 8

// moveCandidate is one destination the picker offers, as the text it puts
// in the prompt: a bare folder for the account the tagged messages are
// in, or account:folder for any configured account.
type moveCandidate struct {
	account string
	folder  string
	text    string
}

// movePickerLoadedMsg carries one prompt's folder listing back from its
// loading command. gen is the prompt's generation at load time, so a
// listing that lands after the prompt closed or reopened is told apart
// from the current one and dropped.
type movePickerLoadedMsg struct {
	gen         uint64
	candidates  []moveCandidate
	unavailable []string
}

// beginMovePicker starts the prompt's folder listing and returns the
// command that runs it. Call it on the Update goroutine when the prompt
// opens; the listing itself -- client resolution and each account's
// folder call -- runs off it. Any listing a previous prompt left behind
// is superseded by the generation bump.
func (m *tuiModel) beginMovePicker() tea.Cmd {
	m.clearMovePicker()
	m.movePickerGen++
	gen := m.movePickerGen
	m.movePickerLoading = true
	accounts := m.getAccounts()
	active := m.client
	bare := m.moveBareAccount()
	return func() tea.Msg {
		candidates, unavailable := m.fetchMoveCandidates(accounts, active, bare)
		return movePickerLoadedMsg{gen: gen, candidates: candidates, unavailable: unavailable}
	}
}

// clearMovePicker drops the picker's state and supersedes any listing
// still in flight. The prompt's closing paths all call it, so no picker
// state outlives the prompt (screen.go holds that invariant).
func (m *tuiModel) clearMovePicker() {
	m.movePickerGen++
	m.moveCandidates = nil
	m.moveUnavailable = nil
	m.movePickerLoading = false
	m.movePickerHighlight = -1
}

// handleMovePickerLoaded stores a finished listing, unless it is stale:
// from a prompt that has closed or reopened since it started.
func (m *tuiModel) handleMovePickerLoaded(msg movePickerLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.movePickerGen || !m.inMovePrompt {
		return m, nil
	}
	m.movePickerLoading = false
	m.moveCandidates = msg.candidates
	m.moveUnavailable = msg.unavailable
	m.movePickerHighlight = -1
	return m, nil
}

// fetchMoveCandidates lists every account's folders for the picker. It
// runs in the loading command, never on the Update goroutine. Accounts
// are offered in config order, the bare account's folders first; an
// account whose listing fails contributes its name to unavailable and
// none of its folders, and does not stop the others. An mbox account is
// single-folder, so it offers only its INBOX and its client is never
// called for it.
func (m *tuiModel) fetchMoveCandidates(accounts []cfg_acc.AccountConfig, active mailclient.MailClient, bare string) ([]moveCandidate, []string) {
	byAccount := make([][]moveCandidate, len(accounts))
	var unavailable []string
	for i, acc := range accounts {
		folders, err := m.moveAccountFolders(acc, active)
		if err != nil {
			unavailable = append(unavailable, acc.Name)
			continue
		}
		for _, folder := range folders {
			if folder == "" {
				continue
			}
			byAccount[i] = append(byAccount[i], moveCandidate{account: acc.Name, folder: folder, text: acc.Name + ":" + folder})
		}
	}
	var bareCandidates []moveCandidate
	for i, acc := range accounts {
		if !strings.EqualFold(acc.Name, bare) {
			continue
		}
		for _, c := range byAccount[i] {
			bareCandidates = append(bareCandidates, bareMoveCandidate(acc.Name, c.folder))
		}
	}
	var out []moveCandidate
	seen := make(map[string]bool)
	add := func(c moveCandidate) {
		if c.text == "" || seen[c.text] {
			return
		}
		seen[c.text] = true
		out = append(out, c)
	}
	for _, c := range bareCandidates {
		add(c)
	}
	for _, group := range byAccount {
		for _, c := range group {
			add(c)
		}
	}
	return out, unavailable
}

// bareMoveCandidate is a folder offered without its account prefix. A
// folder containing a colon is never offered bare: parseMoveTarget
// splits on the first colon, so the bare text would be read back as a
// different account's folder. A leading sigil is likewise not offered
// bare, because the prompt's text drops one as the label sigil. The
// account-qualified form, which the caller also offers, round-trips
// through that split untouched in both cases.
func bareMoveCandidate(account, folder string) moveCandidate {
	if strings.Contains(folder, ":") || strings.HasPrefix(folder, cfg_g.LabelSigil) {
		return moveCandidate{}
	}
	return moveCandidate{account: account, folder: folder, text: folder}
}

// moveAccountFolders is one account's folder names for the picker: the
// mbox account's single INBOX, read from its config so no client is
// built for it, and every other account's listing through its client.
// CheckingMailClient's GetMatchingLabels("") already answers from a
// fresh local cache when one holds a match, so this is the cheaper call
// where one exists and the backend's listing otherwise.
func (m *tuiModel) moveAccountFolders(acc cfg_acc.AccountConfig, active mailclient.MailClient) ([]string, error) {
	if acc.IsMbox() {
		return []string{"INBOX"}, nil
	}
	cl, err := m.clientForAccountName(active, acc.Name)
	if err != nil {
		return nil, err
	}
	if cl == nil {
		return nil, errNoClientForAccount(acc.Name)
	}
	return cl.GetMatchingLabels("")
}

func errNoClientForAccount(name string) error {
	return errMoveAccountClient{account: name}
}

// errMoveAccountClient reports an account the picker could not get a
// client for; the account is shown as unavailable rather than guessed at.
type errMoveAccountClient struct{ account string }

func (e errMoveAccountClient) Error() string { return "account " + e.account + ": no client" }

// moveBareAccount is the account whose folders are also offered bare:
// the one the tagged messages are in, read off their rows in a unified
// inbox, else the active account. A set spanning several accounts has
// no one bare account -- a bare folder would be filed within each
// message's own account, which may not hold it -- so it gets none and
// only qualified candidates.
func (m *tuiModel) moveBareAccount() string {
	found := ""
	for _, id := range m.getTaggedIDs() {
		if em := m.findEmailByID(id); em != nil && em.Account != "" {
			if found == "" {
				found = em.Account
			}
			if !strings.EqualFold(found, em.Account) {
				return ""
			}
		}
	}
	if found != "" {
		return m.canonicalAccountName(found)
	}
	if m.client != nil && m.client.Config() != nil && m.client.Config().SelectedAccount != "" {
		return m.canonicalAccountName(string(m.client.Config().SelectedAccount))
	}
	accounts := m.getAccounts()
	if idx := m.currentAccountIndex(); idx >= 0 && idx < len(accounts) {
		return accounts[idx].Name
	}
	return ""
}

// canonicalAccountName is the configured spelling of the account ident
// names, or ident itself when no configured account matches it.
func (m *tuiModel) canonicalAccountName(ident string) string {
	for _, acc := range m.getAccounts() {
		if strings.EqualFold(acc.Name, ident) {
			return acc.Name
		}
	}
	return ident
}

// filteredMoveCandidates is the picker's candidates for the prompt's
// current text, ranked as filterMoveCandidates ranks them.
func (m *tuiModel) filteredMoveCandidates() []moveCandidate {
	return filterMoveCandidates(m.moveCandidates, m.getAccounts(), m.moveQuery)
}

// filterMoveCandidates narrows candidates to what query finds. Matching
// is case-insensitive, and every whitespace-separated word of the query
// must occur in the candidate text, so "work arch" finds
// "work:Archive". Typing "acct:" restricts the list to that account.
// Ranking puts prefix matches before substring matches, then shorter
// candidates first, then alphabetical. An empty query matches
// everything in the offered order, so the list opens on the bare
// account's folders and the accounts in config order.
func filterMoveCandidates(candidates []moveCandidate, accounts []cfg_acc.AccountConfig, query string) []moveCandidate {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return append([]moveCandidate(nil), candidates...)
	}
	lowerQuery := strings.ToLower(trimmed)
	words := strings.Fields(lowerQuery)
	restrict := moveAccountRestriction(trimmed, accounts)
	var out []moveCandidate
	for _, c := range candidates {
		if restrict != "" && !moveAccountMatches(c.account, restrict) {
			continue
		}
		lowerText := strings.ToLower(c.text)
		if !moveWordsMatch(lowerText, words) {
			continue
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return moveCandidateLess(out[i], out[j], lowerQuery)
	})
	return out
}

func moveWordsMatch(lowerText string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(lowerText, w) {
			return false
		}
	}
	return true
}

// moveAccountRestriction is the account a query's "acct:" prefix names:
// the text before the first colon, when it opens the query and starts
// with a letter -- the same shape parseMoveTarget would read as an
// account. "" restricts nothing. A prefix naming no account still
// restricts, to accounts whose names begin with it, so a half-typed
// account shows its folders as soon as its colon lands.
func moveAccountRestriction(query string, accounts []cfg_acc.AccountConfig) string {
	idx := strings.Index(query, ":")
	if idx <= 0 {
		return ""
	}
	prefix := query[:idx]
	if strings.ContainsAny(prefix, " \t") {
		return ""
	}
	if r := []rune(prefix)[0]; !unicode.IsLetter(r) {
		return ""
	}
	for _, acc := range accounts {
		if strings.EqualFold(acc.Name, prefix) {
			return acc.Name
		}
	}
	return prefix
}

func moveAccountMatches(account, restrict string) bool {
	return strings.EqualFold(account, restrict) || strings.HasPrefix(strings.ToLower(account), strings.ToLower(restrict))
}

// moveCandidateLess is the picker's ranking: a candidate the whole query
// prefixes beats one it merely occurs in, then shorter (in terminal
// cells) beats longer, then alphabetical, case-insensitively.
func moveCandidateLess(a, b moveCandidate, lowerQuery string) bool {
	aPrefix := strings.HasPrefix(strings.ToLower(a.text), lowerQuery)
	bPrefix := strings.HasPrefix(strings.ToLower(b.text), lowerQuery)
	if aPrefix != bPrefix {
		return aPrefix
	}
	if wa, wb := terminal.Cells(a.text), terminal.Cells(b.text); wa != wb {
		return wa < wb
	}
	if la, lb := strings.ToLower(a.text), strings.ToLower(b.text); la != lb {
		return la < lb
	}
	return a.text < b.text
}

// visibleMoveUnavailable is the failed accounts' rows for the current
// text: an account typed as "acct:" shows its row, and a word the row
// holds ("unavailable", the account's own name) finds it too.
func (m *tuiModel) visibleMoveUnavailable() []string {
	if m.movePickerLoading {
		return nil
	}
	trimmed := strings.TrimSpace(m.moveQuery)
	words := strings.Fields(strings.ToLower(trimmed))
	restrict := moveAccountRestriction(trimmed, m.getAccounts())
	var out []string
	for _, name := range m.moveUnavailable {
		if restrict != "" && !moveAccountMatches(name, restrict) {
			continue
		}
		row := name + ": folders unavailable"
		if moveWordsMatch(strings.ToLower(row), words) {
			out = append(out, name)
		}
	}
	return out
}

// highlightedMoveCandidate is the candidate under the highlight, when
// one is set and still names a filtered candidate.
func (m *tuiModel) highlightedMoveCandidate() (string, bool) {
	if m.movePickerHighlight < 0 {
		return "", false
	}
	filtered := m.filteredMoveCandidates()
	if m.movePickerHighlight >= len(filtered) {
		return "", false
	}
	return filtered[m.movePickerHighlight].text, true
}

// stepMovePickerHighlight moves the highlight by delta through the
// filtered candidates, clamped at both ends. From no highlight, Down
// takes the first candidate and Up the last, as a person reaching for
// either end would expect.
func (m *tuiModel) stepMovePickerHighlight(delta int) {
	filtered := m.filteredMoveCandidates()
	if len(filtered) == 0 {
		m.movePickerHighlight = -1
		return
	}
	if m.movePickerHighlight < 0 {
		m.movePickerHighlight = 0
		if delta < 0 {
			m.movePickerHighlight = len(filtered) - 1
		}
		return
	}
	m.movePickerHighlight = max(0, min(len(filtered)-1, m.movePickerHighlight+delta))
}

// completeMovePrompt puts the highlighted candidate -- or, with none
// highlighted, the first -- into the prompt text. The prompt stays open
// and the highlight clears, as typing the same text would.
func (m *tuiModel) completeMovePrompt() {
	filtered := m.filteredMoveCandidates()
	if len(filtered) == 0 {
		return
	}
	pick := 0
	if m.movePickerHighlight >= 0 && m.movePickerHighlight < len(filtered) {
		pick = m.movePickerHighlight
	}
	m.moveQuery = filtered[pick].text
	m.movePickerHighlight = -1
}

// movePickerRow is one drawn picker line before styling: its text and
// whether it is the highlighted candidate.
type movePickerRow struct {
	text        string
	highlighted bool
}

// movePickerRows is what the picker draws now: the loading line, or up
// to movePickerLimit candidates with the "…and N more" count when more
// match, then each visible unavailable account's row. The window follows
// the highlight when it moves past what is shown.
func (m *tuiModel) movePickerRows() []movePickerRow {
	if m.movePickerLoading {
		return []movePickerRow{{text: "Loading folders…"}}
	}
	filtered := m.filteredMoveCandidates()
	start := 0
	if m.movePickerHighlight >= movePickerLimit {
		start = m.movePickerHighlight - movePickerLimit + 1
	}
	end := min(len(filtered), start+movePickerLimit)
	var rows []movePickerRow
	for i := start; i < end; i++ {
		rows = append(rows, movePickerRow{text: filtered[i].text, highlighted: i == m.movePickerHighlight})
	}
	if len(filtered) > movePickerLimit {
		rows = append(rows, movePickerRow{text: andMoreText(len(filtered) - movePickerLimit)})
	}
	for _, name := range m.visibleMoveUnavailable() {
		rows = append(rows, movePickerRow{text: name + ": folders unavailable"})
	}
	return rows
}

func andMoreText(hidden int) string {
	return fmt.Sprintf("…and %d more", hidden)
}

// renderMovePickerLines draws the picker rows fitted to the screen
// width: plain text is sanitized and cut with the width helpers first,
// then styled to the full width, so a Hebrew or wide folder name can
// never break the row.
func (m *tuiModel) renderMovePickerLines() []string {
	if m.width < 1 {
		return nil
	}
	rows := m.movePickerRows()
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		marker := "  "
		if row.highlighted {
			marker = "> "
		}
		plain := terminal.Truncate(marker+email.SanitizeLine(row.text), m.width)
		style := lipgloss.NewStyle().Width(m.width).MaxWidth(m.width).MaxHeight(1).
			Foreground(lipgloss.Color("#dddddd")).Background(lipgloss.Color("#221133"))
		if row.highlighted {
			style = style.Foreground(lipgloss.Color("#ffd700")).Background(lipgloss.Color("#554411")).Bold(true)
		}
		lines = append(lines, style.Render(plain))
	}
	return lines
}

// coverWithMovePicker draws the picker over the bottom rows of the list
// body content, so the rows sit directly above the prompt line the
// banners append below the body. The content keeps its line count, so
// nothing shifts: bannerLines is untouched and the list loses exactly
// the rows the picker covers.
func (m *tuiModel) coverWithMovePicker(content string) string {
	lines := m.renderMovePickerLines()
	if len(lines) == 0 {
		return content
	}
	contentLines := strings.Split(content, "\n")
	if len(lines) > len(contentLines) {
		lines = lines[len(lines)-len(contentLines):]
	}
	copy(contentLines[len(contentLines)-len(lines):], lines)
	return strings.Join(contentLines, "\n")
}
