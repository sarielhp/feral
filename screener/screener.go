// Package screener decides which senders feral already knows, so the
// watcher can hold mail from a new sender out of the inbox until the user
// approves it. This package is the known-sender set
// and the folder screened mail waits in; the watcher step that uses
// them is watcher/screen.go.
//
// A sender is known when its bare address, lower-cased with any display
// name dropped and any +tag kept as written, is one the user has dealt
// with before: their own addresses, the account's aliases that are
// addresses, the contacts book, the contacts history, the white and black
// lists, a routing rule, or the screener's own approved senders. Mail with
// a List-Id is never screened. The set is built once per account per poll
// (knownSet), never per message; a contacts or history file that cannot be
// read makes every sender known -- fail open, so unreadable lists never
// hide mail.
package screener

import (
	"errors"
	"net/mail"
	"strings"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/email"
)

// Sources is what a knownSet is built from: the run's configuration, the
// account being polled, and the contacts book and history as loaded for
// this poll. Either book may be nil, for a caller that has not loaded it.
type Sources struct {
	Config  *cfg_g.Config
	Account cfg_acc.AccountConfig
	Book    *contacts.Book
	History *contacts.HistoryBook
}

// knownSet is the senders one account already knows, built once and asked
// per message. addrs holds exact, lower-cased bare addresses; the lists
// are kept whole because their @domain entries are not addresses, and the
// rules because a subject rule needs the message's subject.
type knownSet struct {
	addrs     map[string]bool
	whitelist []string
	blacklist []string
	rules     []cfg_acc.Rule
	failOpen  bool
}

// KnownSet is knownSet under the name a caller outside this package holds
// it by; the set itself stays opaque, built by NewKnownSet or
// LoadKnownSet and asked through its Known methods.
type KnownSet = knownSet

// NewKnownSet builds the set from sources already in memory.
func NewKnownSet(s Sources) *KnownSet {
	set := &knownSet{
		addrs:     map[string]bool{},
		whitelist: s.Account.Whitelist,
		blacklist: s.Account.Blacklist,
		rules:     s.Account.Rules,
	}
	set.addOwn(s)
	set.addApproved(s.Account.ApprovedSenders)
	set.addBook(s.Book)
	set.addHistory(s.History)
	return set
}

// LoadKnownSet builds the set for one poll of acc in cfg, loading the
// contacts book, the history and the approved senders from disk. A file
// that cannot be read is an error the caller reports, and the set it
// returns then fails open: every sender is known, so nothing is screened
// on the strength of a list nobody could read.
func LoadKnownSet(cfg *cfg_g.Config, acc cfg_acc.AccountConfig) (*KnownSet, error) {
	var errs []error
	book, err := contacts.LoadBook(contacts.DefaultPath(cfg))
	if err != nil {
		errs = append(errs, err)
	}
	history, err := contacts.LoadHistory(contacts.DefaultHistoryPath(cfg))
	if err != nil {
		errs = append(errs, err)
	}
	approved, err := loadApprovedFor(cfg, acc)
	if err != nil {
		errs = append(errs, err)
	}
	acc.ApprovedSenders = approved
	set := NewKnownSet(Sources{Config: cfg, Account: acc, Book: book, History: history})
	set.failOpen = len(errs) > 0
	return set, errors.Join(errs...)
}

// loadApprovedFor is acc's approved senders as loaded from its file,
// joined with any the account already carries: the config load folds the
// file in, so the two are normally the same list, and a hand-built
// account keeps what it was given.
func loadApprovedFor(cfg *cfg_g.Config, acc cfg_acc.AccountConfig) ([]string, error) {
	if cfg == nil || cfg.ConfigDir == "" {
		return acc.ApprovedSenders, nil
	}
	path := cfg_g.ApprovedSendersPath(cfg.ConfigDir, acc.Name)
	onDisk, err := LoadApproved(path)
	if err != nil {
		return acc.ApprovedSenders, err
	}
	out := append([]string{}, onDisk...)
	for _, addr := range acc.ApprovedSenders {
		if !containsFold(out, addr) {
			out = append(out, addr)
		}
	}
	return out, nil
}

func containsFold(list []string, want string) bool {
	for _, s := range list {
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}

// Known reports whether addr, on a message with the given subject, is a
// sender this account already knows. The subject takes part only through
// the account's rules.
func (s *knownSet) Known(addr, subject string) bool {
	return s.known(cfg_acc.RuleInput{Sender: addr, Subject: subject})
}

// known is Known for a whole message: it also passes the message's List-Id
// to the rules, so a list rule can make its sender known. A caller with no
// list (Known) passes "".
func (s *knownSet) known(in cfg_acc.RuleInput) bool {
	if s == nil || s.failOpen {
		return true
	}
	bare := normalizeAddress(in.Sender)
	if bare == "" {
		return false
	}
	if s.addrs[bare] {
		return true
	}
	if cfg_g.IsWhitelisted(bare, s.whitelist) || cfg_g.IsBlacklisted(bare, s.blacklist) {
		return true
	}
	in.Sender = bare
	return cfg_acc.MatchRules(s.rules, in) != nil
}

// KnownMessage reports whether e's sender is known. Mail with a List-Id
// is never screened, so it is known by definition here: bulk mail is the
// rules' and the political filter's job, not the screener's.
func (s *knownSet) KnownMessage(e *email.Email) bool {
	if s == nil || e == nil {
		return true
	}
	if strings.TrimSpace(e.ListID) != "" {
		return true
	}
	return s.known(cfg_acc.RuleInput{Sender: e.FromEmail, Subject: e.Subject, ListID: e.ListID})
}

// Known is Known for a caller with sources in memory but no set built:
// the set is built, asked, and dropped. A poll builds one set and asks it
// per message instead.
func Known(s Sources, addr, subject string) bool {
	return NewKnownSet(s).Known(addr, subject)
}

// addOwn adds the user's own addresses: every address cfg_g counts as
// theirs, this account's send and login addresses, and any alias of the
// account that is itself an address. Mail from oneself is never screened.
func (s *knownSet) addOwn(src Sources) {
	if src.Config != nil {
		for addr := range src.Config.OwnAddresses() {
			s.add(addr)
		}
	}
	acc := src.Account
	s.add(acc.UserEmail)
	s.add(acc.Username)
	s.add(acc.GetSendAddress())
	for _, alias := range acc.Aliases {
		s.add(alias)
	}
}

func (s *knownSet) addApproved(list []string) {
	for _, addr := range list {
		s.add(addr)
	}
}

// addBook adds every address every contact in the book carries, primary
// and extra alike.
func (s *knownSet) addBook(book *contacts.Book) {
	if book == nil {
		return
	}
	for _, c := range book.Contacts {
		for _, addr := range c.Emails {
			s.add(addr)
		}
	}
}

// addHistory adds every address every history entry carries: the history
// is built from mail the user sent or filed, so it is also the record of
// senders the user has answered or kept.
func (s *knownSet) addHistory(history *contacts.HistoryBook) {
	if history == nil {
		return
	}
	for _, e := range history.Entries {
		for _, addr := range e.Emails {
			s.add(addr)
		}
	}
}

func (s *knownSet) add(addr string) {
	if bare := normalizeAddress(addr); bare != "" {
		s.addrs[bare] = true
	}
}

// normalizeAddress is addr as the set compares it: the bare address
// mail.ParseAddress finds in it, lower-cased, display name ignored, any
// +tag kept as written. What is not an address at all -- an account
// nickname in the aliases, a @domain list entry, an empty sender --
// normalizes to "", which no sender matches.
func normalizeAddress(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	parsed, err := mail.ParseAddress(addr)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(parsed.Address))
}

// FailOpen reports whether s could not be built whole and so treats every
// sender as known.
func (s *knownSet) FailOpen() bool {
	return s != nil && s.failOpen
}
