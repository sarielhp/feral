package cfg_acc

import (
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"strings"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// AccountConfig stores configuration for an individual mail account.
type AccountConfig struct {
	// Format is account.json's file format (see fileformat); absent means 1.
	Format         int      `json:"format,omitempty"`
	Name           string   `json:"name"`
	DisplayName    string   `json:"display_name,omitempty"`
	UserName       string   `json:"user_name,omitempty"`
	UserEmail      string   `json:"user_email,omitempty"`
	Type           string   `json:"type"`
	Username       string   `json:"username"`
	Password       string   `json:"password"`
	IMAPHost       string   `json:"imap_host,omitempty"`
	SessionURL     string   `json:"jmap_session_url,omitempty"`
	SpamFolder     string   `json:"spam_folder,omitempty"`
	ReceivedFolder string   `json:"received_folder,omitempty"`
	SpamLearn      string   `json:"spam_learn,omitempty"`
	UnspamLearn    string   `json:"unspam_learn,omitempty"`
	Aliases        []string `json:"aliases,omitempty"`
	Whitelist      []string `json:"whitelist,omitempty"`
	Blacklist      []string `json:"blacklist,omitempty"`
	Rules          []Rule   `json:"rules,omitempty"`
	// ApprovedSenders are the senders the user has approved in the
	// new-sender screener. Like the whitelist above they have a file of
	// their own (approved_senders.json, which cfg_g loads, saves and
	// syncs); unlike it they buy no bypass of the spam checks, and only
	// the screener reads them.
	ApprovedSenders []string `json:"approved_senders,omitempty"`
	// Screener turns on the new-sender screener for this account: mail
	// from a sender feral does not know waits in the Screener folder for
	// review instead of landing in the inbox.
	Screener        bool     `json:"screener,omitempty"`
	CalendarManager bool     `json:"calendar_manager,omitempty"`
	AccountType     string   `json:"account_type,omitempty"`
	ReadOnly        bool     `json:"read_only,omitempty"`
	ReadOnlyFolders []string `json:"read_only_folders,omitempty"`
	SaveSentCopy    *bool    `json:"save_sent_copy,omitempty"`
	// PgpKeyID names the key to sign with when the command line does not name
	// one. Empty means "whatever gpg considers the default key".
	PgpKeyID string `json:"pgp_key_id,omitempty"`
	// Badge is the short tag (an emoji or a letter or two) that marks this
	// account's rows where several accounts are listed together. Empty means
	// the first letter of Name.
	Badge string `json:"badge,omitempty"`
	// InboxMaxAge marks a relay account: one whose inbox something else
	// empties on a schedule, such as a fetcher moving its mail into another
	// account. Mail older than this (a Go duration, e.g. "15m") left in the
	// inbox means that fetcher has stopped, and the watcher, the TUI and
	// `account stale` say so. Empty turns the check off.
	InboxMaxAge string `json:"inbox_max_age,omitempty"`
	// Path is the mbox file an account of type "mbox" reads: one file, one
	// INBOX. A leading ~/ is the user's home directory. Other types ignore it.
	Path string `json:"path,omitempty"`
	// SendAs are the additional addresses this account may send from,
	// verified by `feral account send-as add` or listed by the server
	// and copied in by `account send-as import`. The primary send
	// address (GetSendAddress) is not listed here.
	SendAs []SendAsAddress `json:"send_as,omitempty"`

	// IsDefault marks the account config.json's default_account names, the
	// one a command that names no account acts on. It is set when the config
	// is loaded and never stored here: which account is the default is a fact
	// about the whole configuration, so it lives in config.json alone.
	IsDefault bool `json:"-"`
}

// SendAsAddress is one additional From address of an account. Address is
// stored lower-cased, trimmed and bare (no display name); Verified is
// RFC 3339 UTC, when the check that proved the server honours the address
// passed, or empty for an address the server lists that `account send-as
// import` copied in without test-sending it.
type SendAsAddress struct {
	Address  string `json:"address"`
	Name     string `json:"name,omitempty"`
	Verified string `json:"verified"`
}

// IsMbox reports whether the account is a local mbox file rather than a
// server.
func (acc AccountConfig) IsMbox() bool {
	return strings.EqualFold(acc.Type, "mbox")
}

// RefusesChanges reports whether this account refuses server changes: its
// own read_only is set, or its type is read-only by construction (imap).
// It is the one definition of that rule; the factory mirrors it into the
// per-account config and the read-only decorator, and every config-side
// refusal check -- a session that has no client to ask, a watcher that
// must not archive, the doctor diagnostic that builds its own service --
// asks it here instead of spelling the rule out again.
func (acc AccountConfig) RefusesChanges() bool {
	return acc.ReadOnly || strings.EqualFold(acc.Type, "imap")
}

// MboxPath is the account's mbox file as an absolute path, with a leading ~/
// expanded. It refuses an account with no path.
func (acc AccountConfig) MboxPath() (string, error) {
	p := strings.TrimSpace(acc.Path)
	if p == "" {
		return "", fmt.Errorf("account %s: path is missing (the mbox file this account reads)", acc.Name)
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("account %s: expand %q: %w", acc.Name, p, err)
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return filepath.Abs(p)
}

// FolderDefaults is where an account of type accType keeps spam and where
// `feral` files what it has read, as `account new` sets them. ok is false
// for a type it does not know.
func FolderDefaults(accType string) (spam, received string, ok bool) {
	switch strings.ToLower(accType) {
	case "gmail":
		return "[Gmail]/Spam", "received", true
	case "jmap":
		return "Spam", "Archive", true
	case "outlook":
		return "Junk Email", "Archive", true
	}
	return "", "", false
}

// IsFolderReadOnly returns whether folder is marked read-only for this account.
func (acc AccountConfig) IsFolderReadOnly(folder string) bool {
	if acc.ReadOnly {
		return true
	}
	for _, f := range acc.ReadOnlyFolders {
		if strings.EqualFold(f, folder) {
			return true
		}
	}
	return false
}

// IsSaveSentCopyEnabled returns whether saving a sent copy is enabled for this account, falling back to global default.
func (acc AccountConfig) IsSaveSentCopyEnabled(globalDefault bool) bool {
	if acc.SaveSentCopy != nil {
		return *acc.SaveSentCopy
	}
	return globalDefault
}

// GetDisplayName returns the display name if configured, otherwise falls back to the internal name.
func (acc AccountConfig) GetDisplayName() string {
	if acc.DisplayName != "" {
		return acc.DisplayName
	}
	return acc.Name
}

// GetSenderName returns the name to put in the From header of outgoing mail.
//
// It is the person's name (UserName), not the account's label. DisplayName
// names the account in listings and the TUI switcher; reading it as the sender
// is how a message went out as "FastMail" instead of its author. An empty
// result means no name is known, and the caller decides the fallback.
func (acc AccountConfig) GetSenderName() string {
	return acc.UserName
}

// GetSendAddress returns the address outgoing mail is sent from: the configured
// user email if set, otherwise the account's login username.
//
// UserEmail exists for the case the login is not the address to write from --
// Fastmail, for instance, authenticates as sarielhp@sarielhp.org while the user
// sends as an alias such as sariel@sarielhp.org. Username stays the credential;
// only the From header and the submission envelope use this.
func (acc AccountConfig) GetSendAddress() string {
	if acc.UserEmail != "" {
		return acc.UserEmail
	}
	return acc.Username
}

// CheckSendAddress refuses an account whose send address is not an email
// address: no user_email, and a username that is not an address (a login
// such as "sarielhp", say). Such an account used to be sent from anyway
// and refused by the server -- Graph answered 403 ErrorSendAsDenied --
// after feral had made the request; refusing here, where the From address
// is resolved for every backend, names the fix instead.
func (acc AccountConfig) CheckSendAddress() error {
	addr := strings.TrimSpace(acc.GetSendAddress())
	if addr == "" {
		return fmt.Errorf("account %s has no email address to send from: set one with `feral account user-email %s <addr>`", acc.Name, acc.Name)
	}
	if parsed, err := mail.ParseAddress(addr); err != nil || parsed.Address != addr {
		return fmt.Errorf("account %s: send address %q is not an email address: set one with `feral account user-email %s <addr>`", acc.Name, addr, acc.Name)
	}
	return nil
}

// MatchesName returns true if name matches the account's Name, DisplayName, Type, or any of its Aliases (case-insensitive).
func (acc AccountConfig) MatchesName(name string) bool {
	if strings.EqualFold(acc.Name, name) {
		return true
	}
	if acc.DisplayName != "" && strings.EqualFold(acc.DisplayName, name) {
		return true
	}
	if acc.Type != "" && strings.EqualFold(acc.Type, name) {
		return true
	}
	for _, alias := range acc.Aliases {
		if strings.EqualFold(alias, name) {
			return true
		}
	}
	return false
}

// Item is an alias for label.Item.
type Item = label.Item

// MessageFolderRef is an alias for label.MessageFolderRef.
type MessageFolderRef = label.MessageFolderRef

// Rule defines a custom labeling and routing rule. Exactly one criterion is
// set: Sender, Subject, or List (a mailing list's List-Id, stored in the
// normalized form email.ParseListID returns).
type Rule struct {
	Sender   string `json:"sender,omitempty"`
	Subject  string `json:"subject,omitempty"`
	List     string `json:"list,omitempty"`
	Label    string `json:"label"`
	Exported bool   `json:"exported"`
	Internal bool   `json:"internal,omitempty"`
}

// RuleInput is a message as MatchRules sees it: the three things a rule can
// match on. ListID is the message's List-Id, as written or as already parsed.
type RuleInput struct {
	Sender, Subject, ListID string
}

// NormalizeListID is a List-Id as matching compares it: email.ParseListID of
// the value (the bracketed identifier, lower-cased), so a phrase and brackets
// and letter case never matter. A value ParseListID refuses -- one with no dot,
// say, in a hand-edited rule -- falls back to its trimmed, lower-cased form,
// so it can still match only itself, never everything.
func NormalizeListID(value string) string {
	if id := email.ParseListID(value); id != "" {
		return id
	}
	return strings.ToLower(strings.TrimSpace(value))
}

// MatchRules searches a slice of rules for a match against the given message,
// returning a pointer to the matching rule or nil if none match. Rules are
// tried in order, first match wins. Within a rule the criterion is its
// subject when it has one, else its list, else its sender: a list rule
// matches only a message whose List-Id is exactly the rule's, and a message
// with no List-Id never matches one.
func MatchRules(rules []Rule, m RuleInput) *Rule {
	cleanSender := strings.ToLower(strings.TrimSpace(m.Sender))
	cleanSubject := strings.ToLower(strings.TrimSpace(m.Subject))
	cleanList := NormalizeListID(m.ListID)

	for i := range rules {
		r := &rules[i]
		ruleSubject := strings.ToLower(strings.TrimSpace(r.Subject))
		ruleSender := strings.ToLower(strings.TrimSpace(r.Sender))
		if ruleSubject != "" {
			if strings.HasPrefix(cleanSubject, ruleSubject) {
				return r
			}
		} else if ruleList := NormalizeListID(r.List); ruleList != "" {
			if cleanList != "" && cleanList == ruleList {
				return r
			}
		} else if ruleSender != "" {
			cleanRuleSender := ruleSender
			if strings.EqualFold(cleanSender, cleanRuleSender) {
				return r
			}
			domain := cleanRuleSender
			domain = strings.TrimPrefix(domain, "*")
			if strings.HasPrefix(domain, "@") {
				if strings.HasSuffix(cleanSender, domain) {
					return r
				}
			} else if domain != "" && !strings.Contains(domain, "@") {
				if strings.HasSuffix(cleanSender, "@"+domain) || strings.HasSuffix(cleanSender, "."+domain) {
					return r
				}
			}
		}
	}
	return nil
}
