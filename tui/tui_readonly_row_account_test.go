package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mute"

	tea "github.com/charmbracelet/bubbletea"
)

// workStubClients serves Personal and Work through the stub client
// provider, as a unified inbox over those two accounts needs.
func workStubClients(personal, work mailclient.MailClient) stubClients {
	return stubClients{ForAccountFn: func(_ *cfg_g.Config, acc cfg_acc.AccountConfig) (mailclient.MailClient, error) {
		switch acc.Name {
		case "Work":
			return work, nil
		case "Personal":
			return personal, nil
		}
		return nil, errors.New("no credentials")
	}}
}

// fixEWorkRO is unifiedFixture with Work served by a refusing
// (read-only decorator) client and marked read-only in the config, as
// the factory builds it. Personal stays writable and active.
func fixEWorkRO(t *testing.T) (*tuiModel, *mailclient.MockMailClient, *mailclient.MockMailClient) {
	t.Helper()
	m, personal, workBackend := unifiedFixture()
	personal.Labels = []string{"INBOX", "Archive"}
	workBackend.Labels = []string{"Inbox", "Archive"}
	workRO := mailclient.NewCheckingMailClient(
		mailclient.NewReadOnlyMailClient(workBackend, "Work"), "Work", nil)
	for i := range m.cfg.Accounts {
		if m.cfg.Accounts[i].Name == "Work" {
			m.cfg.Accounts[i].ReadOnly = true
		}
	}
	m.bk.Clients = workStubClients(personal, workRO)
	return m, personal, workBackend
}

// Item 1 (acctmove_ro_unified): the ;a move prompt's within-account arm
// called MoveEmail on a refusing client without asking Refuses first,
// so the decorator's simulated success was counted as moved, the rows
// dropped and an undo recorded for a change the server never made.
func TestAccountMoveRefusesReadOnlyBatch(t *testing.T) {
	m, personal, workBackend := fixEWorkRO(t)
	ids := []email.ID{"w1", "p1"}
	plan := m.planAction(ids, UnifiedInboxFolder)

	moved, _, err := m.dispatchAccountMove(plan, ids, moveTarget{folder: "Archive"})

	if !errors.Is(err, mailclient.ErrReadOnlyOperationBlocked) {
		t.Fatalf("err = %v, want ErrReadOnlyOperationBlocked naming the refusing batch", err)
	}
	if !strings.Contains(err.Error(), "Work") {
		t.Errorf("err = %v, want it to name Work", err)
	}
	if len(workBackend.MovedEmails) != 0 {
		t.Errorf("the read-only Work backend was moved from: %+v", workBackend.MovedEmails)
	}
	if len(moved) != 1 || !sameIDs(moved[0].ids, []email.ID{"p1"}) {
		t.Errorf("moved batches = %+v, want only Personal's p1 (w1's simulated move must not count)", moved)
	}
	if len(personal.MovedEmails) != 1 {
		t.Errorf("personal moves = %+v, want p1 filed (one refusing account must not stop the others)", personal.MovedEmails)
	}
}

// Item 2 (mute_ro_unified): M checked only the session's
// ReadOnly/DryRun, so muting a read-only account's thread (from the
// unified inbox, active account writable) wrote muted_threads.json
// for a watcher that will never archive it. A mute is refused;
// unmuting stays allowed, as AGENTS.md sets out.
func TestMuteRefusedForRefusingAccount(t *testing.T) {
	cases := []struct {
		name  string
		apply func(m *tuiModel)
	}{
		{"account marked read-only", func(m *tuiModel) {
			m.cfg.Accounts[0].ReadOnly = true
		}},
		{"account client refuses", func(m *tuiModel) {
			m.client = mailclient.NewReadOnlyMailClient(m.client, "work")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := muteModel(t)
			tc.apply(m)
			m.Update(runeKey("M"))
			if m.showError || m.err != nil || !strings.Contains(m.notice, "Simulated: would mute") {
				t.Errorf("M on a refusing account: notice %q, err %v; want the read-only would notice", m.notice, m.err)
			}
			if got := mutedRoots(t, m); len(got) != 0 {
				t.Errorf("a refused mute wrote %v", got)
			}
		})
	}

	// Unmute stays allowed under read-only: it records nothing that
	// did not happen.
	m := muteModel(t)
	m.Update(runeKey("M"))
	if got := mutedRoots(t, m); len(got) != 1 {
		t.Fatalf("setup mute = %v, want one muted thread", got)
	}
	m.cfg.Accounts[0].ReadOnly = true
	m.showError, m.err, m.notice = false, nil, ""
	m.Update(runeKey("M"))
	if m.showError {
		t.Errorf("unmuting under read-only was refused: %v", m.err)
	}
	if got := mutedRoots(t, m); len(got) != 0 {
		path, _ := mute.Path(m.cfg.ConfigDir, "work")
		t.Errorf("unmute under read-only left %v in %s", got, path)
	}
}

// Item 3 (subject_llm_ro): the LLM subject suggestion (F4, editor
// return, send) had no --read-only/--dry-run gate, so the message
// went to the LLM endpoint in a session that sends nothing anywhere
// -- unlike the thread summary and reply draft, which refuse.
func TestSubjectSuggestionRefusedUnderReadOnly(t *testing.T) {
	modes := []struct {
		name  string
		apply func(m *tuiModel)
	}{
		{"session read-only", func(m *tuiModel) { m.cfg.ReadOnly = true }},
		{"dry-run", func(m *tuiModel) { m.cfg.DryRun = true }},
		{"account read-only", func(m *tuiModel) { m.cfg.Accounts[0].ReadOnly = true }},
	}
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			server, userMsg := subjectLLM(t, `"generated subject"`, 0)
			m, _ := composeWithoutSubject(t, server.URL)
			mode.apply(m)
			if m.canSuggestSubject() {
				t.Errorf("canSuggestSubject under %s = true, want false", mode.name)
			}
			m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyF4})
			if cmd != nil {
				t.Errorf("F4 under %s started a suggestion command", mode.name)
			}
			if *userMsg != "" {
				t.Errorf("F4 under %s sent the message to the LLM: %q", mode.name, *userMsg)
			}
			if !strings.Contains(m2.saveStatus, "read-only") && !strings.Contains(m2.saveStatus, "dry-run") {
				t.Errorf("F4 under %s: status %q, want the refusal named", mode.name, m2.saveStatus)
			}

			// A send with an empty subject must not ask the model
			// either: the subject is guessed here, which sends nothing
			// anywhere, and the send waits for its confirmation. F4 above
			// filled the subject, so the send starts from a fresh draft.
			m, _ = composeWithoutSubject(t, server.URL)
			mode.apply(m)
			m3, _ := m.sendComposeEmailCmd()
			sent := m3.(*tuiModel).compose
			if sent.suggestingSubject {
				t.Errorf("send under %s started a suggestion", mode.name)
			}
			if sent.Subject != "q3_budget.xlsx" || !sent.subjectGuessed || !sent.SendConfirm {
				t.Errorf("send under %s: subject=%q guessed=%v confirm=%v; want the guess, awaiting confirmation",
					mode.name, sent.Subject, sent.subjectGuessed, sent.SendConfirm)
			}
			if *userMsg != "" {
				t.Errorf("send under %s sent the message to the LLM: %q", mode.name, *userMsg)
			}
		})
	}
}

// Item 4 (savefolder_ro_unified): saving a message to a folder gated
// on the active account only and copied through the active client, so
// a read-only account's row in the unified inbox was copied with the
// wrong client and no refusal. It must refuse by the row's own
// account, and copy through that account's client.
func TestSaveToFolderRefusesReadOnlyRowAccount(t *testing.T) {
	m, personal, workBackend := fixEWorkRO(t)

	_, cmd := m.saveEmailToFolder("w1", "INBOX", "Archive")
	if !onlyNoticeExpiry(cmd) {
		t.Fatalf("save of Work's w1 dispatched a copy command")
	}
	if m.showError || m.err != nil || m.notice != "Simulated: would copy 1 to Archive — nothing changed" {
		t.Errorf("save of a read-only row: err %v, notice %q, want the would-copy notice", m.err, m.notice)
	}
	if len(personal.CopiedEmails) != 0 || len(workBackend.CopiedEmails) != 0 {
		t.Errorf("a refused save still copied (personal %+v, work %+v)", personal.CopiedEmails, workBackend.CopiedEmails)
	}

	// The writable row's own account still saves, through its client.
	m.showError, m.err = false, nil
	_, cmd = m.saveEmailToFolder("p1", "INBOX", "Archive")
	if cmd == nil {
		t.Fatal("save of Personal's p1 dispatched no command")
	}
	done, ok := cmd().(saveEmailDoneMsg)
	if !ok || done.err != nil {
		t.Fatalf("save of p1: done = %+v (%T), want a clean saveEmailDoneMsg", done, cmd())
	}
	if len(personal.CopiedEmails) != 1 || len(workBackend.CopiedEmails) != 0 {
		t.Errorf("copies: personal %+v, work %+v; want p1 copied by Personal alone", personal.CopiedEmails, workBackend.CopiedEmails)
	}
}
