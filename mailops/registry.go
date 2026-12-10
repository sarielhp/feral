package mailops

import (
	"maps"
	"slices"
	"strings"

	"github.com/sarielhp/feral/backend/gmail"
	"github.com/sarielhp/feral/backend/imap"
	"github.com/sarielhp/feral/backend/jmap"
	"github.com/sarielhp/feral/backend/mbox"
	"github.com/sarielhp/feral/backend/outlook"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// backendSpec is everything the factory needs to know about one backend type:
// how to build its client and, for a backend with an OAuth token, where that
// token lives. A nil tokenPath means the backend has no OAuth token and a nil
// tokenNames means it has no token files.
type backendSpec struct {
	newClient  func(acc cfg_acc.AccountConfig, localCfg *cfg_g.Config, rep report.Reporter) (mailclient.MailClient, error)
	tokenPath  func(configDir string, acc cfg_acc.AccountConfig) (string, error)
	tokenNames func(accountName string) []string
}

// backends is the one registry of backend types, keyed by the lower-case type
// name an account carries. Adding a backend is one entry here; the factory
// functions below it look their type up rather than switching on it.
var backends = map[string]backendSpec{
	"gmail": {
		newClient:  newGmailClient,
		tokenPath:  gmailTokenPath,
		tokenNames: gmail.TokenFileNames,
	},
	"imap": {
		newClient: newIMAPClient,
	},
	"jmap": {
		newClient: newJmapClient,
	},
	"mbox": {
		newClient: newMboxClient,
	},
	"outlook": {
		newClient:  newOutlookClient,
		tokenPath:  outlookTokenPath,
		tokenNames: outlook.TokenFileNames,
	},
}

// lookupBackend finds the spec registered for accType, matching
// case-insensitively ("GMAIL" is gmail). The second result is false for a
// type no entry is registered for.
func lookupBackend(accType string) (backendSpec, bool) {
	spec, ok := backends[strings.ToLower(accType)]
	return spec, ok
}

// BackendTypes returns the registered backend type names, sorted.
func BackendTypes() []string {
	return slices.Sorted(maps.Keys(backends))
}

func newGmailClient(acc cfg_acc.AccountConfig, localCfg *cfg_g.Config, rep report.Reporter) (mailclient.MailClient, error) {
	return gmail.NewClient(acc, localCfg, rep), nil
}

func newIMAPClient(acc cfg_acc.AccountConfig, localCfg *cfg_g.Config, rep report.Reporter) (mailclient.MailClient, error) {
	return imap.NewClient(acc, localCfg, rep), nil
}

func newJmapClient(acc cfg_acc.AccountConfig, localCfg *cfg_g.Config, rep report.Reporter) (mailclient.MailClient, error) {
	return jmap.NewClient(acc, localCfg, rep), nil
}

func newOutlookClient(acc cfg_acc.AccountConfig, localCfg *cfg_g.Config, rep report.Reporter) (mailclient.MailClient, error) {
	return outlook.NewClient(acc, localCfg, rep), nil
}

func newMboxClient(acc cfg_acc.AccountConfig, localCfg *cfg_g.Config, _ report.Reporter) (mailclient.MailClient, error) {
	path, err := acc.MboxPath()
	if err != nil {
		return nil, err
	}
	return mbox.NewClient(acc, localCfg, path), nil
}

func gmailTokenPath(configDir string, acc cfg_acc.AccountConfig) (string, error) {
	return gmail.GetTokenPath(&cfg_g.Config{
		SelectedAccount: cfg_g.NameOf(acc),
		Paths:           cfg_g.Paths{ConfigDir: configDir},
	}), nil
}

func outlookTokenPath(configDir string, acc cfg_acc.AccountConfig) (string, error) {
	return outlook.GetTokenPath(&cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: configDir}}, acc.Name)
}
