package organize

import (
	"errors"
	"fmt"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"strings"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// All archives every folder matching sourcePrefix into target, moving each
// folder's messages on the server and in the local index. A source folder equal
// to target is skipped, and under ReadOnly it reports the moves it would make
// without performing any.
func All(rep report.Reporter, config *cfg_g.Config, client interface {
	mailclient.LabelReader
	mailclient.EmailFetcher
	mailclient.EmailWriter
	mailclient.ConfigProvider
}, sourcePrefix string, target label.Folder) error {
	// Archiving fans out over a subtree, so it asks for every folder under the
	// prefix rather than for one folder. Routing it through the single-folder
	// resolver made `archive all test` fail as ambiguous when `test/newsletter`
	// and `test/other` both existed -- which is the whole point of the command.
	matchedLabels, err := mailclient.ResolveAll(client, sourcePrefix)
	if err != nil {
		return err
	}

	for _, matchedLabel := range matchedLabels {
		if strings.EqualFold(matchedLabel.String(), target.String()) {
			if config.Verbose {
				rep.Infof("Skipping source label %s because it matches target archive folder %s.\n", matchedLabel, target)
			}
			continue
		}
		cacheDirName := cfg_g.SanitizeLabelForCache(matchedLabel.String())
		messageIDs, err := client.FetchAndDownloadEmails(matchedLabel, cacheDirName)
		if err != nil {
			return err
		}
		if len(messageIDs) == 0 {
			rep.Infof("No messages found in label %s.\n", matchedLabel)
			continue
		}
		if config.ReadOnly || mailclient.ClientRefuses(client) {
			rep.Printf("[DRY-RUN] Would archive %d message(s) to %s\n", len(messageIDs), target)
			continue
		}
		rep.Infof("Moving %d message(s) from %s to %s on server...\n", len(messageIDs), matchedLabel, target)
		if err := client.MoveEmail(messageIDs, matchedLabel, target); err != nil {
			return fmt.Errorf("failed to move messages from %s: %w", matchedLabel, err)
		}
		rep.Successf("Successfully archived %d message(s) from %s to %s.\n", len(messageIDs), matchedLabel, target)
	}
	return nil
}

// ArchiveByID moves the message named by targetID from the folder the cache
// says holds it into target, updating the server and the local folder index. It
// errors when the ID is not in the cache, and under ReadOnly it reports the move
// without making it.
func ArchiveByID(rep report.Reporter, config *cfg_g.Config, client interface {
	mailclient.EmailWriter
	mailclient.ConfigProvider
}, target label.Folder, targetID string) error {
	msgID, folderName, err := cache.FindCachedEmailByID(client.Config().AccountCache, targetID)
	if err != nil {
		return err
	}

	if config.ReadOnly || mailclient.ClientRefuses(client) {
		rep.Printf("[DRY-RUN] Would archive message %s to %s\n", targetID, target)
		return nil
	}

	// The cache found the message under its folder-index key; the server
	// knows the folder by its own spelling.
	folderName = folderindex.SourceName(client, folderName)
	rep.Infof("Moving message %s (%s) to %s on server...\n", targetID, msgID, target)
	if err := client.MoveEmail([]email.ID{msgID}, label.FromServer(folderName), target); err != nil {
		return fmt.Errorf("failed to move message: %w", err)
	}

	rep.Successf("Successfully archived message %s to %s.\n", targetID, target)
	return nil
}

// ResolveArchiveTarget names the folder archived mail is filed into: the
// account's archive, else its configured received folder or one called
// Received.
func ResolveArchiveTarget(client interface {
	mailclient.LabelReader
	mailclient.BackendInfo
	mailclient.ConfigProvider
}) (label.Folder, error) {
	archive, noArchive := client.SystemFolder(label.RoleArchive)
	if !errors.Is(noArchive, label.ErrNoSystemFolder) || client.Capabilities().SingleFolder {
		return archive, noArchive
	}
	names, err := client.GetMatchingLabels("")
	if err != nil {
		return label.Folder{}, err
	}
	items := make([]label.Item, 0, len(names))
	for _, name := range names {
		items = append(items, label.Item{FullName: name})
	}
	stands := []string{"Received"}
	if received := client.InboxFolder().String(); received != "" && !strings.EqualFold(received, "inbox") {
		stands = []string{received, "Received"}
	}
	for _, name := range stands {
		if found, err := label.FindSystemFolder(label.RoleArchive, items, name); err == nil {
			return found, nil
		}
	}
	return label.Folder{}, fmt.Errorf("%w; a folder called Received would do too", noArchive)
}

// ResolveTrashTarget names the folder deleted mail is moved to: the one the
// server keeps for it, never one that only has the name.
func ResolveTrashTarget(client mailclient.SystemFolders) (label.Folder, error) {
	return client.SystemFolder(label.RoleTrash)
}

// ResolveDraftsTarget names the folder drafts are saved in.
func ResolveDraftsTarget(client mailclient.SystemFolders) (label.Folder, error) {
	return client.SystemFolder(label.RoleDrafts)
}

// ResolveSpamTarget names the folder ReportSpam files a message into. An
// account with a single folder has none.
func ResolveSpamTarget(client mailclient.SystemFolders) (label.Folder, error) {
	return client.SystemFolder(label.RoleSpam)
}

// ResolveSentTarget names the folder sent mail is kept in.
func ResolveSentTarget(client mailclient.SystemFolders) (label.Folder, error) {
	return client.SystemFolder(label.RoleSent)
}

// IsAuthoredFolder reports whether folder holds mail the account's owner wrote
// -- its Sent or Drafts folder -- which no spam or political verdict applies
// to. Deciding by folder rather than by sender is deliberate: spam routinely
// forges the recipient's own address in From, so trusting the address would
// wave that mail through.
func IsAuthoredFolder(client interface {
	mailclient.LabelReader
	mailclient.BackendInfo
}, folder label.Folder) bool {
	name := folder.String()
	if strings.EqualFold(name, "inbox") || strings.EqualFold(name, "trash") || strings.EqualFold(name, "spam") {
		return false
	}
	// A backend that recognises its Sent/Drafts spellings from the name
	// alone declares them all; the answer is then name-only.
	caps := client.Capabilities()
	if len(caps.AuthoredFolderNames) > 0 {
		return caps.IsAuthoredFolderName(name)
	}
	for _, role := range []label.Role{label.RoleSent, label.RoleDrafts} {
		// A second Sent, left by another program beside the account's own,
		// holds the owner's mail too.
		if label.HasUsualName(role, name) {
			return true
		}
		if own, err := client.SystemFolder(role); err == nil && strings.EqualFold(own.String(), name) {
			return true
		}
	}
	return false
}
