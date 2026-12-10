package imap

import (
	"context"
	"strings"

	"github.com/sarielhp/feral/mailclient"
)

// GetFilters is an empty listing: this backend lists no server-side
// filters. IMAP has no standard filter store, and version 1 invents
// none.
func (c *client) GetFilters() (mailclient.FilterListing, error) {
	return mailclient.FilterListing{
		Title: "IMAP (no server-side filters are listed by this backend)",
		Note:  "This read-only IMAP backend does not read server filters; the listing is empty by construction, not because the server has none.",
	}, nil
}

// RewriteRuleLabelCasing returns the server's own spelling of name when
// a folder matches it ignoring case -- LIST is the authority on folder
// casing -- and name unchanged when nothing matches or the listing
// cannot be read.
func (c *client) RewriteRuleLabelCasing(name string) string {
	folders, err := c.listedFolders(context.Background())
	if err != nil {
		return name
	}
	for _, folder := range folders {
		if strings.EqualFold(folder.name, name) {
			return folder.name
		}
	}
	return name
}
