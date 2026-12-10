package cache

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

// FindCachedEmailByID resolves ref -- a message ID as the user typed it, full
// or short -- to a cached message, and names the folder index holding it.
func FindCachedEmailByID(account cachedir.Account, ref string) (email.ID, string, error) {
	foundID, err := resolveCachedRef(account, strings.TrimSpace(ref))
	if err != nil {
		return "", "", err
	}
	return foundID, folderindex.FindKeyForID(account, foundID), nil
}

// resolveCachedRef finds the one cached message ref names.
//
// A full ID wins outright, so a short ID that collides with some other
// message's never shadows an exact match. Short IDs are 32-bit hashes and can
// collide; when two cached messages share one, ref is refused as ambiguous
// rather than resolved to whichever the map iteration happened to reach first,
// which differed from run to run.
func resolveCachedRef(account cachedir.Account, ref string) (email.ID, error) {
	if ref != "" {
		if ok, _ := msg.Exists(account, email.ID(ref)); ok {
			return email.ID(ref), nil
		}
	}
	var exact email.ID
	var short []email.ID
	msg.ForEachID(account, func(id email.ID) bool {
		if strings.EqualFold(string(id), ref) {
			exact = id
			return true
		}
		if email.ComputeShortID(id).Matches(ref) {
			short = append(short, id)
		}
		return false
	})
	if exact != "" {
		return exact, nil
	}
	switch len(short) {
	case 0:
		return "", fmt.Errorf("no cached email found with ID %q", ref)
	case 1:
		return short[0], nil
	}
	names := make([]string, len(short))
	for i, id := range short {
		names[i] = string(id)
	}
	sort.Strings(names)
	return "", fmt.Errorf("short ID %q is ambiguous; it matches %s -- use the full ID", ref, strings.Join(names, ", "))
}
