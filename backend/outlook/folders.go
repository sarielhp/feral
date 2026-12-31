package outlook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/label"
)

type graphFolder struct {
	ID               string `json:"id"`
	DisplayName      string `json:"displayName"`
	UnreadItemCount  int64  `json:"unreadItemCount"`
	TotalItemCount   int64  `json:"totalItemCount"`
	ChildFolderCount int    `json:"childFolderCount"`
}

func (c *client) fetchFoldersRecursive(parentID string, parentPath string) ([]cfg_acc.Item, map[string]string, error) {
	items, nameToID, _, err := c.fetchFolderTree(parentID, parentPath)
	return items, nameToID, err
}

func (c *client) fetchFolderTree(parentID string, parentPath string) ([]cfg_acc.Item, map[string]string, map[string]string, error) {
	return c.fetchFolderTreeContext(context.Background(), parentID, parentPath)
}

// fetchFolderTreeContext lists the folders below parentID: the items, their IDs
// by lower-cased full path, and their full paths by ID. A folder is known by
// its full path alone. It used to be known by its own name too, so with no
// Trash at the top a Projects/Trash was the trash.
func (c *client) fetchFolderTreeContext(ctx context.Context, parentID, parentPath string) ([]cfg_acc.Item, map[string]string, map[string]string, error) {
	urlStr := "https://graph.microsoft.com/v1.0/me/mailFolders?$top=250"
	if parentID != "" {
		urlStr = fmt.Sprintf("https://graph.microsoft.com/v1.0/me/mailFolders/%s/childFolders?$top=250", url.PathEscape(parentID))
	}
	items := []cfg_acc.Item{}
	idMap := make(map[string]string)
	idToName := make(map[string]string)
	for urlStr != "" {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		folders, nextLink, err := fetchGraphPageContext[graphFolder](ctx, c.client, urlStr, "folders")
		if err != nil {
			return nil, nil, nil, err
		}
		for _, f := range folders {
			fullName := f.DisplayName
			if parentPath != "" {
				fullName = parentPath + "/" + f.DisplayName
			}
			items = append(items, cfg_acc.Item{
				Name:           f.DisplayName,
				FullName:       fullName,
				MessagesTotal:  f.TotalItemCount,
				MessagesUnread: f.UnreadItemCount,
				IsLabel:        true,
			})
			idMap[strings.ToLower(fullName)] = f.ID
			idToName[f.ID] = fullName
			if f.ChildFolderCount == 0 {
				continue
			}
			childItems, childMap, childIDToName, err := c.fetchFolderTreeContext(ctx, f.ID, fullName)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("listing the folders in %q: %w", fullName, err)
			}
			items = append(items, childItems...)
			maps.Copy(idMap, childMap)
			maps.Copy(idToName, childIDToName)
		}
		urlStr = nextLink
	}
	return items, idMap, idToName, nil
}

func fetchGraphPage[T any](httpClient *http.Client, urlStr, what string) ([]T, string, error) {
	return fetchGraphPageContext[T](context.Background(), httpClient, urlStr, what)
}

func fetchGraphPageContext[T any](ctx context.Context, httpClient *http.Client, urlStr, what string) ([]T, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, "", err
	}
	if vals, ok := ctx.Value(preferImmutableKey{}).(bool); ok && vals {
		req.Header.Set("Prefer", preferImmutableIDs)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		b := readErrorBody(resp.Body)
		return nil, "", fmt.Errorf("fetching %s failed: status %d: %s", what, resp.StatusCode, b)
	}

	var res struct {
		Value    []T    `json:"value"`
		NextLink string `json:"@odata.nextLink"`
	}
	if err := decodeJSONBody(resp.Body, &res); err != nil {
		return nil, "", err
	}
	return res.Value, res.NextLink, nil
}

// decodeJSONBody decodes one JSON value from r and rejects trailing data.
func decodeJSONBody(r io.Reader, dst any) error {
	dec := json.NewDecoder(r)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("unexpected trailing JSON data")
		}
		return fmt.Errorf("trailing data after JSON value: %w", err)
	}
	return nil
}

func (c *client) getFolderID(folderName string) (string, error) {
	key := strings.ToLower(folderName)
	c.folderMu.Lock()
	if c.cachedFolders != nil {
		if id, ok := c.cachedFolders[key]; ok {
			c.folderMu.Unlock()
			return id, nil
		}
	}
	c.folderMu.Unlock()

	_, idMap, err := c.fetchFoldersRecursive("", "")
	if err != nil {
		return "", err
	}
	c.folderMu.Lock()
	c.cachedFolders = idMap
	c.folderMu.Unlock()

	if id, ok := idMap[key]; ok {
		return id, nil
	}
	if key == wellKnownNames[label.RoleInbox] {
		// Named in the mailbox's language; Graph takes this name as its ID.
		return key, nil
	}
	if err := label.NestedOnly(folderName, idMap); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%w: %q", errFolderNotFound, folderName)
}

// errFolderNotFound is a folder the mailbox does not hold, as opposed to a
// list that could not be read. Only this one may be created.
var errFolderNotFound = errors.New("folder not found")

// folderIDCreating is getFolderID for a folder mail is about to be filed in,
// which is created if the mailbox has none of that name.
func (c *client) folderIDCreating(folder label.Folder) (string, error) {
	id, err := c.getFolderID(folder.String())
	if !errors.Is(err, errFolderNotFound) {
		return id, err
	}
	if err := c.EnsureLabelExists(folder); err != nil {
		return "", err
	}
	return c.getFolderID(folder.String())
}

func (c *client) GetLabelItems() ([]cfg_acc.Item, error) {
	if err := c.init(); err != nil {
		return nil, err
	}
	items, _, err := c.fetchFoldersRecursive("", "")
	return items, err
}

func (c *client) GetMatchingLabels(prefix string) ([]string, error) {
	// Every entry point that reaches Graph has to run init first: the HTTP
	// client is built lazily, and a freshly constructed client -- one the
	// TUI just switched to, with Validate never called -- has a nil one.
	if err := c.init(); err != nil {
		return nil, err
	}
	items, _, err := c.fetchFoldersRecursive("", "")
	if err != nil {
		return nil, err
	}
	var matched []string
	prefixLower := strings.ToLower(prefix)
	for _, item := range items {
		if strings.HasPrefix(strings.ToLower(item.FullName), prefixLower) {
			matched = append(matched, item.FullName)
		}
	}
	return matched, nil
}

func (c *client) EnsureLabelExists(folder label.Folder) error {
	name := folder.String()
	if err := c.init(); err != nil {
		return err
	}

	_, idMap, err := c.fetchFoldersRecursive("", "")
	if err != nil {
		return err
	}

	if _, exists := idMap[strings.ToLower(name)]; exists {
		return nil
	}

	// Support creation of subfolders
	parts := strings.Split(name, "/")
	currentPath := ""
	parentID := ""

	for _, part := range parts {
		if currentPath == "" {
			currentPath = part
		} else {
			currentPath = currentPath + "/" + part
		}

		id, exists := idMap[strings.ToLower(currentPath)]
		if exists {
			parentID = id
			continue
		}

		// Create this folder level
		if err := label.ValidateNewName(currentPath); err != nil {
			return err
		}
		createdID, err := c.createFolderLevel(parentID, part)
		if err != nil {
			return err
		}

		parentID = createdID
		idMap[strings.ToLower(currentPath)] = createdID
	}
	c.invalidateFolderCache()
	return nil
}

// createFolderLevel creates one folder level via the Graph API and returns
// its new ID.
//
// It used to be inlined in EnsureLabelExists's loop with `defer
// resp.Body.Close()`, which schedules the close for the *function's* return,
// not the loop iteration's -- so every earlier level's response body stayed
// open until the whole path finished creating. Bounded by path depth today,
// it is the pattern that becomes FD/socket exhaustion the moment this loop
// walks a longer path (L4). A defer scoped to this function's own return
// closes each response before the next iteration opens another.
func (c *client) createFolderLevel(parentID, part string) (string, error) {
	var urlStr string
	if parentID == "" {
		urlStr = "https://graph.microsoft.com/v1.0/me/mailFolders"
	} else {
		urlStr = fmt.Sprintf("https://graph.microsoft.com/v1.0/me/mailFolders/%s/childFolders", url.PathEscape(parentID))
	}

	bodyBytes, _ := json.Marshal(map[string]string{
		"displayName": part,
	})

	resp, err := c.client.Post(urlStr, "application/json", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("failed to create folder level %s: %w", part, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		b := readErrorBody(resp.Body)
		return "", fmt.Errorf("failed to create folder level %s, status %d: %s", part, resp.StatusCode, b)
	}

	var created graphFolder
	if err := decodeJSONBody(resp.Body, &created); err != nil {
		return "", err
	}
	return created.ID, nil
}

func (c *client) RenameLabel(oldFolder label.Folder, newFolder label.Folder) error {
	oldName := oldFolder.String()
	newName := newFolder.String()
	if oldName[:strings.LastIndex(oldName, "/")+1] != newName[:strings.LastIndex(newName, "/")+1] {
		return fmt.Errorf("cannot rename Outlook folder %q across parent folders to %q", oldName, newName)
	}
	if err := label.ValidateNewName(newName); err != nil {
		return err
	}
	if err := c.init(); err != nil {
		return err
	}

	id, err := c.getFolderID(oldName)
	if err != nil {
		return err
	}

	// Rename only renames the local display name of that specific folder
	parts := strings.Split(newName, "/")
	displayPart := parts[len(parts)-1]

	bodyBytes, _ := json.Marshal(map[string]string{
		"displayName": displayPart,
	})

	req, err := http.NewRequest(http.MethodPatch, fmt.Sprintf("https://graph.microsoft.com/v1.0/me/mailFolders/%s", url.PathEscape(id)), bytes.NewBuffer(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if err := graphActionAnswer(resp, "rename failed"); err != nil {
		return err
	}
	c.invalidateFolderCache()
	return nil
}

func (c *client) DeleteLabel(folder label.Folder) error {
	name := folder.String()
	if err := c.init(); err != nil {
		return err
	}

	id, err := c.getFolderID(name)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodDelete, fmt.Sprintf("https://graph.microsoft.com/v1.0/me/mailFolders/%s", url.PathEscape(id)), nil)
	if err != nil {
		return err
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if err := graphActionAnswer(resp, "delete failed"); err != nil {
		return err
	}
	c.invalidateFolderCache()
	return nil
}

// FixLabels makes the archive folder, the one system folder a mailbox may lack.
// Graph keeps the others whatever they are called, so making them by an English
// name would put a second set beside a mailbox's own.
func (c *client) FixLabels() error {
	_, err := c.SystemFolder(label.RoleArchive)
	if errors.Is(err, label.ErrNoSystemFolder) {
		return c.EnsureLabelExists(label.FromServer("Archive"))
	}
	return err
}
