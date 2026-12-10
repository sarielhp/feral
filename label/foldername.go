package label

import "strings"

// NameAvoidingServerRole is the folder name to use when preferred is a
// folder the server runs itself: alternate, in that case, and preferred
// otherwise. A folder counts as the server's own when one in items has its
// exact name, in any case, and a role -- the given role, matched ignoring
// case, or any non-empty role when role is empty. A folder that merely
// ends in the name (Projects/Snoozed for preferred Snoozed) is someone
// else's and never counts. Callers ask only a backend whose folders carry
// roles, and only when preferred is among its folders: naming a role costs
// a listing, and a name no server folder has needs none.
func NameAvoidingServerRole(preferred, alternate, role string, items []Item) string {
	for _, it := range items {
		if !strings.EqualFold(it.FullName, preferred) {
			continue
		}
		if role == "" {
			if it.Role != "" {
				return alternate
			}
			continue
		}
		if strings.EqualFold(it.Role, role) {
			return alternate
		}
	}
	return preferred
}
