package cfg_acc

import (
	"slices"
	"strings"
)

// BlockToSpam blocks sender on the account: it goes on the black list, and its
// rule files its mail in the spam training folder, else the spam folder. The
// TUI's block and `msg block` share it.
func (acc *AccountConfig) BlockToSpam(sender string) {
	if !slices.ContainsFunc(acc.Blacklist, func(b string) bool { return strings.EqualFold(b, sender) }) {
		acc.Blacklist = append(acc.Blacklist, sender)
	}
	acc.SetSenderRule(sender, acc.BlockSpamFolder())
}

// BlockSpamFolder is where a blocked sender's mail is filed.
func (acc *AccountConfig) BlockSpamFolder() string {
	for _, folder := range []string{acc.SpamLearn, acc.SpamFolder} {
		if folder != "" {
			return folder
		}
	}
	return "Spam"
}

// BlockToFolder files sender's mail in folder, the trash, instead: a rule and
// no black-list entry, which would send it to spam.
func (acc *AccountConfig) BlockToFolder(sender, folder string) {
	acc.Blacklist = slices.DeleteFunc(acc.Blacklist, func(b string) bool { return strings.EqualFold(b, sender) })
	acc.SetSenderRule(sender, folder)
}

// SetSenderRule files sender's mail in folder. A rule the sender already has is
// pointed there, since left as it was it would go on deciding; one that changes
// has to be exported again.
func (acc *AccountConfig) SetSenderRule(sender, folder string) {
	for i, r := range acc.Rules {
		if r.Sender == "" || !strings.EqualFold(r.Sender, sender) {
			continue
		}
		if r.Label != folder {
			acc.Rules[i].Label = folder
			acc.Rules[i].Exported = false
		}
		return
	}
	acc.Rules = append(acc.Rules, Rule{Sender: sender, Label: folder})
}
