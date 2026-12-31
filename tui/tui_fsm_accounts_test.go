package tui

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"

	tea "github.com/charmbracelet/bubbletea"
)

// The two accounts of a walk. Their messages are m0, m1, ... and w0, w1, ...,
// so an ID says which server it belongs to.
const (
	fsmAccount     = "fsm"
	fsmWorkAccount = "work"
)

var (
	fsmOwnID  = regexp.MustCompile(`^m\d+$`)
	fsmWorkID = regexp.MustCompile(`^w\d+$`)
)

// fsmSecondAccount is the work account's mail, and its current backend.
type fsmSecondAccount struct {
	raws   map[email.ID][]byte
	inbox  []email.ID
	client *mailclient.MockMailClient
}

// addSecondAccount gives the mailbox a work account with an inbox of its own.
func (b *fsmMailbox) addSecondAccount(t *testing.T) {
	t.Helper()
	b.second = &fsmSecondAccount{raws: map[email.ID][]byte{}}
	account := cachedir.ForAccount(b.dir, fsmWorkAccount)
	for i := range 12 {
		id := email.ID(fmt.Sprintf("w%d", i))
		raw := fsmRaw(100+i, fmt.Sprintf("Work item %d", i), "", "Content-Type: text/plain\r\n\r\nWork.\r\n")
		if err := msg.Store(account, id, raw, time.Now()); err != nil {
			t.Fatal(err)
		}
		b.second.raws[id] = raw
		b.second.inbox = append(b.second.inbox, id)
	}
	if err := folderindex.ReplaceAll(account, "INBOX", b.second.inbox); err != nil {
		t.Fatal(err)
	}
}

// join adds the account to cfg with a fresh backend, and is how the program
// then reaches either account.
func (s *fsmSecondAccount) join(cfg *cfg_g.Config, own *mailclient.MockMailClient) ClientProvider {
	cfg.SelectedAccount = fsmAccount
	cfg.Accounts = append(cfg.Accounts, cfg_acc.AccountConfig{Name: fsmWorkAccount, Type: "jmap", Username: "me@work.example"})
	workCfg := *cfg
	workCfg.SelectedAccount = fsmWorkAccount
	workCfg.AccountCache = cachedir.ForAccount(cfg.CacheRoot, fsmWorkAccount)
	raws := make(map[email.ID][]byte, len(s.raws))
	for id, raw := range s.raws {
		raws[id] = raw
	}
	s.client = &mailclient.MockMailClient{RawMessages: raws, Cfg: &workCfg, InboxFolderVal: "INBOX",
		DownloadedIDs: map[string][]email.ID{"INBOX": append([]email.ID(nil), s.inbox...)},
		Labels:        []string{"INBOX", "Archive", "Spam", "Trash", "Drafts"}}
	return stubClients{
		ForSelectedFn: func(*cfg_g.Config) (mailclient.MailClient, error) { return own, nil },
		ForAccountFn: func(_ *cfg_g.Config, acc cfg_acc.AccountConfig) (mailclient.MailClient, error) {
			if acc.Name == fsmWorkAccount {
				return s.client, nil
			}
			return own, nil
		},
	}
}

// fsmActingKeys are the walk's keys with those that move through the list and
// change mail three times in four: uniformly random keys changed next to nothing.
var fsmActingKeys = func() []string {
	acting := []string{"E", "d", "y", "y", "S", "u", "z", "!", "t", "t", ";", "up", "up", "down", "enter", "esc", "N", "M", "H", "B"}
	keys := slices.Clone(fsmKeys)
	for len(keys) < 4*len(fsmKeys) {
		keys = append(keys, acting...)
	}
	return keys
}()

// changedIDs are the messages a mock was asked to change.
func changedIDs(c *mailclient.MockMailClient) []email.ID {
	ids := slices.Concat(c.DeletedMessages, c.MovedToInbox, c.MarkedUnread)
	for _, r := range c.MovedEmails {
		ids = append(ids, r.MessageIDs...)
	}
	for _, r := range c.CopiedEmails {
		ids = append(ids, r.MessageIDs...)
	}
	for _, r := range c.FlaggedEmails {
		ids = append(ids, r.MessageIDs...)
	}
	return ids
}

// checkAccounts records a problem when a server was asked to change a message
// of the other account.
func (d *fsmDriver) checkAccounts() {
	if d.box.second == nil {
		return
	}
	own, work := changedIDs(d.box.client), changedIDs(d.box.second.client)
	for i, n := range [2]int{len(own), len(work)} {
		d.changes[i] += n - d.counted[i]
		d.counted[i] = n
	}
	for _, id := range own {
		if fsmWorkID.MatchString(string(id)) {
			d.record("the first account's server was asked to change a message of the work account")
		}
	}
	for _, id := range work {
		if fsmOwnID.MatchString(string(id)) {
			d.record("the work account's server was asked to change a message of the first account")
		}
	}
}

// releaseHeld delivers about half of the answers held back, oldest first.
func (d *fsmDriver) releaseHeld() {
	waiting := d.held
	d.held = nil
	for _, message := range waiting {
		if d.late.IntN(2) == 0 {
			d.held = append(d.held, message)
			continue
		}
		d.lateAnswers++
		d.deliver(message)
	}
}

// Over two accounts, from the unified inbox, with answers that arrive after
// later keys: no change ever goes to the wrong server, and every state is one
// the model can be in.
func TestFSM_RandomWalkTwoAccountsLateAnswers(t *testing.T) {
	fsmIsolate(t)
	var mu sync.Mutex
	var drivers []*fsmDriver
	walkFromEveryScreen(t, 150, func(rng *rand.Rand) *fsmDriver {
		box := newFSMMailbox(t)
		box.addSecondAccount(t)
		d := newFSMDriver(t, box)
		d.late, d.keys, d.restart = rng, fsmActingKeys, 25
		mu.Lock()
		defer mu.Unlock()
		drivers = append(drivers, d)
		return d
	})
	// A walk that changes nothing on one of them has checked nothing.
	var own, work, late int
	for _, d := range drivers {
		own += d.changes[0]
		work += d.changes[1]
		late += d.lateAnswers
	}
	t.Logf("messages changed: %d in the first account, %d in the work account; %d late answers", own, work, late)
	if own == 0 || work == 0 || late == 0 {
		t.Error("the walks did not reach both accounts with late answers")
	}
}

// The checks the walks rest on do fail: a command that panics, and a change
// sent to the wrong server.
func TestFSM_DriverSeesFailures(t *testing.T) {
	fsmIsolate(t)
	box := newFSMMailbox(t)
	box.addSecondAccount(t)
	d := newFSMDriver(t, box)
	d.run(func() tea.Msg { panic("in a command") }, 0)
	_ = box.client.DeleteMessages([]email.ID{"w1"}, label.FromServer("INBOX"))
	d.checkAccounts()
	if len(d.seen) != 2 {
		t.Errorf("problems recorded: %v; want the panic and the wrong server", d.seen)
	}
}
