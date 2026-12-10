package imap

import (
	"context"
	"strings"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/sarielhp/feral/email"
)

// SearchEmails runs a server-side search in every folder and returns
// the matches newest first (by INTERNALDATE), truncated to limit when
// it is positive.
//
// IMAP SEARCH is per selected folder, so the account-wide search this
// interface promises is one UID SEARCH per folder -- which is why the
// matches carry enough metadata to rank them globally rather than
// taking each folder's answer in folder order. A folder that cannot be
// examined is skipped with a warning, as in FetchLatestAccountEmails.
//
// The query syntax maps onto IMAP search criteria as follows:
//
//	from:X, to:X, cc:X, bcc:X, subject:X
//	    HEADER <name> X in that field.
//	body:X
//	    BODY X: the message body only, headers excluded.
//	has:attachment
//	    No IMAP equivalent (has:attachment is a Gmail-ism), so it is
//	    treated as free text, like any qualifier the backend does not
//	    know: `key:value` tokens that are not listed above, empty
//	    values, and every other word become TEXT criteria (the whole
//	    message, headers included), ANDed together.
//	"a phrase"
//	    A double-quoted run is one token, so subject:"quarterly
//	    report" searches that phrase in the Subject header.
func (c *client) SearchEmails(query string, limit int) ([]email.ID, error) {
	folders, err := c.listedFolders(context.Background())
	if err != nil {
		return nil, err
	}
	criteria := buildSearchCriteria(query)
	entries, err := collectEntries(folders, "search", func(folder string) ([]latestEntry, error) {
		return c.folderSearch(folder, criteria)
	})
	if err != nil {
		return nil, err
	}
	sortNewestFirst(entries)
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entriesToIDs(entries), nil
}

// folderSearch searches one examined folder and ranks its matches by
// internal date, ready to merge with the other folders'.
func (c *client) folderSearch(folder string, criteria *goimap.SearchCriteria) ([]latestEntry, error) {
	var entries []latestEntry
	err := c.locked(context.Background(), func(_ context.Context, conn *imapclient.Client) error {
		data, err := selectFolder(conn, folder)
		if err != nil {
			return err
		}
		uids, err := uidSearch(conn, criteria)
		if err != nil {
			return err
		}
		metas, err := fetchMeta(conn, uids, false)
		if err != nil {
			return err
		}
		entries, err = mintEntries(folder, data.UIDValidity, metas)
		return err
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// buildSearchCriteria turns a query string into IMAP criteria per the
// mapping SearchEmails documents.
func buildSearchCriteria(query string) *goimap.SearchCriteria {
	criteria := &goimap.SearchCriteria{}
	for _, token := range splitQuery(query) {
		key, value, found := strings.Cut(token, ":")
		if !found || value == "" {
			criteria.Text = append(criteria.Text, token)
			continue
		}
		if !applyQualifier(criteria, strings.ToLower(key), value) {
			criteria.Text = append(criteria.Text, token)
		}
	}
	return criteria
}

// applyQualifier records one recognised key:value token, reporting
// whether it knew the key. An unknown key falls back to free text, so a
// colon inside an ordinary search term still finds something.
func applyQualifier(criteria *goimap.SearchCriteria, key, value string) bool {
	switch key {
	case "from":
		criteria.Header = append(criteria.Header, goimap.SearchCriteriaHeaderField{Key: "From", Value: value})
	case "to":
		criteria.Header = append(criteria.Header, goimap.SearchCriteriaHeaderField{Key: "To", Value: value})
	case "cc":
		criteria.Header = append(criteria.Header, goimap.SearchCriteriaHeaderField{Key: "Cc", Value: value})
	case "bcc":
		criteria.Header = append(criteria.Header, goimap.SearchCriteriaHeaderField{Key: "Bcc", Value: value})
	case "subject":
		criteria.Header = append(criteria.Header, goimap.SearchCriteriaHeaderField{Key: "Subject", Value: value})
	case "body":
		criteria.Body = append(criteria.Body, value)
	default:
		return false
	}
	return true
}

// splitQuery splits on spaces and tabs while keeping double-quoted
// runs together, so a quoted phrase stays one token. The quote
// characters themselves are dropped, on either side of the run.
func splitQuery(query string) []string {
	var tokens []string
	var current strings.Builder
	quoted := false
	flush := func() {
		if current.Len() > 0 {
			tokens = append(tokens, current.String())
			current.Reset()
		}
	}
	for i := 0; i < len(query); i++ {
		b := query[i]
		if b == '"' {
			quoted = !quoted
			continue
		}
		if (b == ' ' || b == '\t') && !quoted {
			flush()
			continue
		}
		current.WriteByte(b)
	}
	flush()
	return tokens
}
