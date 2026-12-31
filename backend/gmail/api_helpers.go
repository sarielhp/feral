package gmail

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"

	"path/filepath"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/report"

	"sync"

	"github.com/sarielhp/feral/cache/msg"

	gmailapi "google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"
)

// IsInsufficientScopeError reports whether err indicates an insufficient OAuth
// scope.
func IsInsufficientScopeError(err error) bool {
	if err == nil {
		return false
	}
	var gErr *googleapi.Error
	if errors.As(err, &gErr) {
		for _, e := range gErr.Errors {
			if e.Reason == "insufficientPermissions" {
				return true
			}
		}
	}
	return false
}

// HandleScopeError preserves credentials. Only an explicit login replaces them.
func HandleScopeError(_ report.Reporter, _ *Config, err error) error {
	if IsInsufficientScopeError(err) {
		return fmt.Errorf("insufficient authentication scopes for Gmail filters, run 'feral account login': %w", err)
	}
	return err
}

// GetTokenPath computes the OAuth token file path, supporting account-specific
// tokens.
func GetTokenPath(config *Config) string {
	configDir := config.ConfigDir
	if configDir == "" {
		configDir, _ = cfg_g.UserConfigDir()
	}
	tokenName := "token.json"
	if config.SelectedAccount != "" {
		names := TokenFileNames(string(config.SelectedAccount))
		tokenName = names[0]
	}
	return filepath.Join(configDir, tokenName)
}

// TokenFileNames are the names, in the configuration directory, the account
// accName's token may be under: the current one first, then the one from
// before H4's sanitizer. Computing them changes nothing on disk.
func TokenFileNames(accName string) []string {
	return []string{
		fmt.Sprintf("token_%s.json", cfg_g.SanitizeLabelForCache(accName)),
		fmt.Sprintf("token_%s.json", cfg_g.LegacySanitizeLabelForCache(accName)),
	}
}

// DecodeGmailRaw decodes Gmail's raw message Base64 string, retrying with the
// URL and standard alphabets after stripping whitespace.
func DecodeGmailRaw(rawStr string) ([]byte, error) {
	dec, err := base64.RawURLEncoding.DecodeString(rawStr)
	if err == nil {
		return dec, nil
	}

	cleaned := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, rawStr)

	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.StdEncoding} {
		dec, err = enc.DecodeString(cleaned)
		if err == nil {
			return dec, nil
		}
	}

	return nil, fmt.Errorf("failed to decode base64 after %d attempts", len(rawStr))
}

// systemLabelID resolves a spelling of a Gmail system folder -- the API's own
// label name, or the IMAP path a config or folder index carries -- to the
// label's ID. It is the one table of those spellings. Gmail lets a client
// create a user label named "[Gmail]/Spam" or "[Gmail]/Drafts", so a spelling
// missing here files mail under a look-alike. A plain "Junk" is not in it:
// Gmail reserves the other plain names but lets a user have that label.
func systemLabelID(name string) (string, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	base, isPath := cutGmailPrefix(name)
	switch base {
	case "inbox":
		return "INBOX", true
	case "spam":
		return "SPAM", true
	case "junk":
		return "SPAM", isPath
	case "trash", "bin":
		return "TRASH", true
	case "draft", "drafts":
		return "DRAFT", true
	case "sent", "sent mail":
		return "SENT", true
	case "starred":
		return "STARRED", true
	case "important":
		return "IMPORTANT", true
	}
	return "", false
}

// cutGmailPrefix takes the IMAP namespace off a lowercase name, reporting
// whether it was there.
func cutGmailPrefix(name string) (string, bool) {
	for _, prefix := range []string{"[gmail]/", "[google mail]/"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			return rest, true
		}
	}
	return name, false
}

// refuseGmailNamespace refuses to create a label inside "[Gmail]": that is
// where IMAP shows the system folders, and a user label there only looks like
// one. A label already there is still found, renamed and deleted by name.
func refuseGmailNamespace(name string) error {
	lower := strings.ToLower(strings.TrimSpace(name))
	if _, isPath := cutGmailPrefix(lower + "/"); !isPath {
		return nil
	}
	return fmt.Errorf("refusing to create the label %q: [Gmail] holds Gmail's own folders, and a label there would only look like one", name)
}

// resolveLabelIDByName resolves a label name to its corresponding Gmail Label ID.
func resolveLabelIDByName(srv *gmailapi.Service, config *Config, labelName string) (string, error) {
	return resolveLabelIDByNameContext(context.Background(), srv, config, labelName)
}

// resolveLabelIDByNameContext resolves a label name to its corresponding Gmail Label ID respecting ctx.
func resolveLabelIDByNameContext(ctx context.Context, srv *gmailapi.Service, _ *Config, labelName string) (string, error) {
	if id, ok := systemLabelID(labelName); ok {
		return id, nil
	}
	labelsRes, err := srv.Users.Labels.List("me").Context(ctx).Do()
	if err != nil {
		return "", fmt.Errorf("failed to list Gmail labels: %w", err)
	}
	for _, l := range labelsRes.Labels {
		if strings.EqualFold(l.Name, labelName) {
			return l.Id, nil
		}
	}
	return "", fmt.Errorf("label %q: %w", labelName, errLabelNotFound)
}

// errLabelNotFound is a label list that succeeded and did not name the label,
// as distinct from a list that failed: only the first says the label is not
// there.
var errLabelNotFound = errors.New("label not found on Gmail")

// downloadMissingSpamEmails fetches and caches missing emails concurrently from Gmail Spam folder.
func downloadMissingSpamEmails(rep report.Reporter, srv *gmailapi.Service, config *Config, missingIDs []string, purpose string) error {
	return downloadMissingSpamEmailsWithContext(context.Background(), rep, srv, config, missingIDs, purpose)
}

// downloadMissingSpamEmailsWithContext fetches and caches missing emails concurrently with context support.
func downloadMissingSpamEmailsWithContext(ctx context.Context, rep report.Reporter, srv *gmailapi.Service, config *Config, missingIDs []string, purpose string) error {
	if len(missingIDs) == 0 {
		return nil
	}

	rep.Infof("Downloading %d missing spam emails for %s...\n", len(missingIDs), purpose)

	sem := make(chan struct{}, 8)
	errChan := make(chan error, len(missingIDs))
	var wg sync.WaitGroup

	var mu sync.Mutex
	count := 0
	total := len(missingIDs)

	for i, id := range missingIDs {
		wg.Add(1)
		go func(msgID string, _ int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			// Check context before starting each download
			select {
			case <-ctx.Done():
				errChan <- ctx.Err()
				return
			default:
			}

			resMsg, err := srv.Users.Messages.Get("me", msgID).Format("raw").Context(ctx).Do()
			if err != nil {
				errChan <- fmt.Errorf("failed to download message %s: %w", msgID, err)
				return
			}

			rawBytes, err := DecodeGmailRaw(resMsg.Raw)
			if err != nil {
				errChan <- fmt.Errorf("failed to decode message %s: %w", msgID, err)
				return
			}

			if err := msg.Store(config.AccountCache, email.ID(msgID), rawBytes, time.Now()); err != nil {
				errChan <- fmt.Errorf("failed to store message %s to cache: %w", msgID, err)
				return
			}

			mu.Lock()
			count++
			current := count
			mu.Unlock()

			if config.Verbose {
				rep.Successf("    Cached spam email ID %s locally\n", msgID)
			} else {
				rep.Progress(current, total, "Downloading spam emails")
			}
		}(id, i)
	}

	wg.Wait()
	close(errChan)

	for err := range errChan {
		if err != nil {
			return err
		}
	}
	if !config.Verbose {
		rep.Printf("\n")
	}
	return nil
}
