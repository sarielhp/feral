package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
)

// movePickerFixture is a tagged set in the "Work" gmail account, beside
// an mbox account "Local" and a gmail "Home". The picker calls are
// counted per account, and a transfer records its calls. Work is the
// active client, so its folders are the bare candidates.
func movePickerFixture(t *testing.T, homeFail bool) (*tuiModel, *map[string]int, *[]acrossCall) {
	t.Helper()
	accounts := []cfg_acc.AccountConfig{
		{Name: "Work", Type: "gmail"},
		{Name: "Local", Type: "mbox", Path: "/nonexistent"},
		{Name: "Home", Type: "gmail"},
	}
	work := &mailclient.MockMailClient{BackendTypeVal: "gmail", InboxFolderVal: "INBOX",
		Labels: []string{"INBOX", "Archive"},
		Cfg:    &cfg_g.Config{SelectedAccount: "Work", Accounts: accounts, AccountCache: cachedir.At(t.TempDir())}}
	home := &mailclient.MockMailClient{BackendTypeVal: "gmail", InboxFolderVal: "INBOX",
		Labels: []string{"INBOX", "Receipts"},
		Cfg:    &cfg_g.Config{SelectedAccount: "Home", Accounts: accounts, AccountCache: cachedir.At(t.TempDir())}}
	if homeFail {
		home.FailOn = map[string]error{"GetMatchingLabels": errors.New("folders boom")}
	}
	local := &mailclient.MockMailClient{BackendTypeVal: "mbox", InboxFolderVal: "INBOX",
		Labels: []string{"INBOX", "ShouldNotAppear"},
		Cfg:    &cfg_g.Config{SelectedAccount: "Local", Accounts: accounts, AccountCache: cachedir.At(t.TempDir())}}
	counts := &map[string]int{}
	calls := new([]acrossCall)
	bk := &Backend{
		Clients: stubClients{ForAccountFn: func(_ *cfg_g.Config, acc cfg_acc.AccountConfig) (mailclient.MailClient, error) {
			(*counts)[acc.Name]++
			switch acc.Name {
			case "Work":
				return work, nil
			case "Home":
				return home, nil
			case "Local":
				return local, nil
			}
			return nil, errors.New("unexpected account " + acc.Name)
		}},
		Transfer: stubTransfer{MoveAcrossFn: func(s, d mailclient.MailClient, source label.Folder, ids []email.ID, dest label.Folder) ([]email.ID, error) {
			*calls = append(*calls, acrossCall{src: string(s.Config().SelectedAccount), dst: string(d.Config().SelectedAccount),
				source: source.String(), dest: dest.String(), ids: ids})
			return ids, nil
		}},
	}
	m := newTuiModel(work, "INBOX", bk)
	m.cfg = work.Cfg
	m.width, m.height = 100, 40
	m.mode = modeIndex
	m.emails = []email.Email{{ID: "m1", Subject: "one"}, {ID: "m2", Subject: "two"}}
	m.rawEmails = m.emails
	m.selectedID = "m1"
	m.taggedIDs = map[email.ID]bool{"m1": true, "m2": true}
	return m, counts, calls
}

// openMovePicker opens ;a and delivers its folder listing.
func openMovePicker(t *testing.T, m *tuiModel) {
	t.Helper()
	press(m, ";")
	cmd := press(m, "a")
	if !m.inMovePrompt {
		t.Fatal(";a did not open the move prompt")
	}
	drain(t, m, cmd)
	if m.movePickerLoading {
		t.Fatal("the folder listing did not finish")
	}
}

func moveCandidateTexts(candidates []moveCandidate) []string {
	texts := make([]string, len(candidates))
	for i, c := range candidates {
		texts[i] = c.text
	}
	return texts
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Candidates come from every account in config order with the active
// account's bare folders first, and an mbox account offers only its
// INBOX without its client ever being called for it.
func TestMovePicker_CandidatesFromAccountsAndMbox(t *testing.T) {
	m, counts, _ := movePickerFixture(t, false)
	press(m, ";")
	cmd := press(m, "a")
	if !m.inMovePrompt {
		t.Fatal(";a did not open the move prompt")
	}
	if screen := screenText(m); !strings.Contains(screen, "Loading folders…") {
		t.Errorf("while loading, the picker does not say so:\n%s", screen)
	}
	drain(t, m, cmd)
	want := []string{"INBOX", "Archive", "Work:INBOX", "Work:Archive", "Local:INBOX", "Home:INBOX", "Home:Receipts"}
	if got := moveCandidateTexts(m.moveCandidates); !equalStrings(got, want) {
		t.Errorf("candidates = %v, want %v", got, want)
	}
	if (*counts)["Local"] != 0 {
		t.Errorf("the mbox account's client was called %d times; it offers only INBOX from its config", (*counts)["Local"])
	}
	for _, c := range m.moveCandidates {
		if strings.Contains(c.text, "ShouldNotAppear") {
			t.Errorf("the mbox client's folders were offered: %v", moveCandidateTexts(m.moveCandidates))
		}
	}
	if len(m.moveUnavailable) != 0 {
		t.Errorf("unavailable = %v, want none", m.moveUnavailable)
	}
}

// Filtering: every word must occur, an account prefix restricts, prefix
// matches rank before substring matches then shorter then alphabetical,
// and a screen with more matches than rows names the rest.
func TestMovePicker_Filtering(t *testing.T) {
	accounts := []cfg_acc.AccountConfig{{Name: "Work"}, {Name: "Home"}}
	candidates := []moveCandidate{
		{account: "Work", folder: "INBOX", text: "INBOX"},
		{account: "Work", folder: "Archive", text: "Work:Archive"},
		{account: "Home", folder: "Archive", text: "Home:Archive"},
		{account: "Home", folder: "INBOX", text: "Home:INBOX"},
		{account: "Home", folder: "IN", text: "Home:IN"},
		{account: "Work", folder: "IN", text: "Work:IN"},
	}
	if got := moveCandidateTexts(filterMoveCandidates(candidates, accounts, "work arch")); !equalStrings(got, []string{"Work:Archive"}) {
		t.Errorf("multi-word filter = %v, want [Work:Archive]", got)
	}
	if got := moveCandidateTexts(filterMoveCandidates(candidates, accounts, "HOME:")); !equalStrings(got, []string{"Home:IN", "Home:INBOX", "Home:Archive"}) {
		t.Errorf("account-prefixed filter = %v, want only Home, ranked", got)
	}
	if got := moveCandidateTexts(filterMoveCandidates(candidates, accounts, "in")); !equalStrings(got, []string{"INBOX", "Home:IN", "Work:IN", "Home:INBOX"}) {
		t.Errorf("ranking for \"in\" = %v, want prefix, then shorter, then alphabetical", got)
	}
	if got := filterMoveCandidates(candidates, accounts, ""); len(got) != len(candidates) || got[0].text != "INBOX" {
		t.Errorf("empty filter = %v, want the offered order", moveCandidateTexts(got))
	}

	m, _, _ := movePickerFixture(t, false)
	openMovePicker(t, m)
	m.moveCandidates = nil
	for i := 1; i <= 31; i++ {
		m.moveCandidates = append(m.moveCandidates, moveCandidate{account: "Home", folder: fmt.Sprintf("Folder%02d", i), text: fmt.Sprintf("Home:Folder%02d", i)})
	}
	m.moveQuery = "folder"
	if screen := screenText(m); !strings.Contains(screen, "…and 23 more") {
		t.Errorf("31 matches do not name the rest:\n%s", screen)
	}
	if lines := m.movePickerRows(); len(lines) != movePickerLimit+1 {
		t.Errorf("drawn rows = %d, want %d candidates plus the count", len(lines)-1, movePickerLimit)
	}
	if m.bannerLines() != 1 {
		t.Errorf("bannerLines = %d with the picker drawn, want the prompt row alone", m.bannerLines())
	}
}

// Down highlights a candidate and Enter moves to it -- the destination
// that reaches the transfer is the highlighted one, not the typed text.
func TestMovePicker_DownEnterMovesToHighlighted(t *testing.T) {
	m, calls, _ := accountMoveFixture(t)
	press(m, ";")
	drain(t, m, press(m, "a"))
	m.moveQuery = "Home:r"
	m.Update(fsmKey("down"))
	if m.movePickerHighlight != 0 {
		t.Fatalf("highlight = %d, want the first filtered candidate", m.movePickerHighlight)
	}
	cmd := press(m, "enter")
	if cmd == nil {
		t.Fatal("Enter on a highlight started no move")
	}
	_, _ = m.Update(cmd())
	if len(*calls) != 1 || (*calls)[0].dest != "receipts" || (*calls)[0].dst != "Home" {
		t.Fatalf("transfer calls = %+v, want one to Home receipts", *calls)
	}
	if m.inMovePrompt || len(m.moveCandidates) != 0 || m.movePickerHighlight != -1 {
		t.Errorf("after the move: prompt %v, %d candidates, highlight %d; want the picker gone",
			m.inMovePrompt, len(m.moveCandidates), m.movePickerHighlight)
	}
}

// Tab completes the highlighted candidate, or the first when none is
// highlighted, into the prompt text and keeps the prompt open.
func TestMovePicker_TabFillsAndKeepsPrompt(t *testing.T) {
	m, _, _ := accountMoveFixture(t)
	press(m, ";")
	drain(t, m, press(m, "a"))
	m.moveQuery = "Home:r"
	m.Update(fsmKey("tab"))
	if !m.inMovePrompt || m.moveQuery != "Home:receipts" {
		t.Fatalf("Tab with no highlight: prompt %v, text %q; want Home:receipts kept open", m.inMovePrompt, m.moveQuery)
	}
	m.moveQuery = ""
	m.Update(fsmKey("down"))
	m.Update(fsmKey("down"))
	m.Update(fsmKey("tab"))
	if !m.inMovePrompt || m.moveQuery != "Local:INBOX" || m.movePickerHighlight != -1 {
		t.Fatalf("Tab on the second candidate: prompt %v, text %q, highlight %d; want Local:INBOX kept open, none highlighted",
			m.inMovePrompt, m.moveQuery, m.movePickerHighlight)
	}
}

// Typing clears the highlight, and Enter with none highlighted behaves
// exactly as typed text always has -- including saying so on empty.
func TestMovePicker_TypingClearsHighlightAndEnterWithoutOneIsTyped(t *testing.T) {
	m, calls, _ := accountMoveFixture(t)
	press(m, ";")
	drain(t, m, press(m, "a"))
	m.moveQuery = "Home:r"
	m.Update(fsmKey("down"))
	press(m, "x")
	if m.movePickerHighlight != -1 || m.moveQuery != "Home:rx" {
		t.Fatalf("typing: highlight %d, text %q; want none and the typed x", m.movePickerHighlight, m.moveQuery)
	}
	m.moveQuery = "Home:receipts"
	cmd := press(m, "enter")
	_, _ = m.Update(cmd())
	if len(*calls) != 1 || (*calls)[0].dest != "receipts" {
		t.Fatalf("typed Enter transfers = %+v, want one to receipts", *calls)
	}

	m, calls, _ = accountMoveFixture(t)
	press(m, ";")
	drain(t, m, press(m, "a"))
	m.moveQuery = ""
	press(m, "enter")
	if len(*calls) != 0 || !m.inMovePrompt || !strings.Contains(screenText(m), "No destination given") {
		t.Errorf("empty Enter with candidates loaded: transfers %+v, prompt %v, want no move, the prompt kept, and the message",
			*calls, m.inMovePrompt)
	}
}

// An account whose listing fails shows its unavailable row, and the
// other accounts' folders still list.
func TestMovePicker_FailingAccountShowsUnavailable(t *testing.T) {
	m, _, _ := movePickerFixture(t, true)
	openMovePicker(t, m)
	if len(m.moveUnavailable) != 1 || m.moveUnavailable[0] != "Home" {
		t.Fatalf("unavailable = %v, want [Home]", m.moveUnavailable)
	}
	screen := screenText(m)
	if !strings.Contains(screen, "Home: folders unavailable") {
		t.Errorf("no unavailable row:\n%s", screen)
	}
	if !strings.Contains(screen, "Work:Archive") {
		t.Errorf("the working account's folders are missing:\n%s", screen)
	}
	for _, c := range m.moveCandidates {
		if c.account == "Home" {
			t.Errorf("the failed account offered %q", c.text)
		}
	}
	m.moveQuery = "home:"
	screen = screenText(m)
	if !strings.Contains(screen, "Home: folders unavailable") || strings.Contains(screen, "Work:Archive") {
		t.Errorf("typing the failed account does not restrict to its row:\n%s", screen)
	}
}

// A folder whose name contains a colon is offered only
// account-qualified, where the parser's first-colon split reads it
// back as the same folder.
func TestMovePicker_ColonFolderOfferedQualifiedOnly(t *testing.T) {
	m, _, _ := movePickerFixture(t, false)
	m.client.(*mailclient.MockMailClient).Labels = []string{"INBOX", "Re: something"}
	openMovePicker(t, m)
	texts := moveCandidateTexts(m.moveCandidates)
	found := false
	for _, text := range texts {
		if text == "Re: something" {
			t.Errorf("a colon folder was offered bare: %v", texts)
		}
		if text == "Work:Re: something" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the qualified colon folder is missing: %v", texts)
	}
	target, err := m.parseMoveTarget("Work:Re: something")
	if err != nil || target.account != "Work" || target.folder != "Re: something" {
		t.Errorf("parseMoveTarget = %+v, %v; want Work / %q", target, err, "Re: something")
	}
}

// A long Hebrew folder name is fitted with the width helpers: at 60
// and 80 columns no drawn line is wider than the screen.
func TestMovePicker_LongHebrewFolderFitsWidth(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("תיקייה ארוכה מאוד ", 10))
	for _, width := range []int{60, 80} {
		m, _, _ := movePickerFixture(t, false)
		m.client.(*mailclient.MockMailClient).Labels = []string{long}
		m.width, m.height = width, 24
		openMovePicker(t, m)
		screen := screenText(m)
		for _, line := range strings.Split(screen, "\n") {
			if cells := terminal.Cells(line); cells > width {
				t.Errorf("width %d: a line of %d cells: %q", width, cells, line)
			}
		}
		if !strings.Contains(screen, "תיקייה") {
			t.Errorf("width %d: the long folder is not drawn at all:\n%s", width, screen)
		}
		if m.bannerLines() != 1 {
			t.Errorf("width %d: bannerLines = %d, want the prompt row alone", width, m.bannerLines())
		}
	}
}
