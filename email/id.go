package email

// ID is a message's identifier as its backend assigns it: a Gmail message ID,
// a JMAP email ID, a Graph item ID, an mbox offset key. It is what every
// backend call, cache lookup and folder index is keyed by.
//
// It is a distinct type because three kinds of message identifier share the
// string shape: this one, the ShortID that listings print, and the HeaderID in
// Message-ID. A string a user typed is none of them until resolved, and
// passing one straight to a backend is how `msg show <short id>` used to ask
// the server for a hash it could never know.
type ID string

func (id ID) String() string { return string(id) }

// IDs converts identifiers that arrive untyped -- a server response, a JSON
// file the cache wrote -- in one place rather than at each element.
func IDs(ss []string) []ID {
	if ss == nil {
		return nil
	}
	out := make([]ID, len(ss))
	for i, s := range ss {
		out[i] = ID(s)
	}
	return out
}

// DedupeIDs drops repeated IDs, preserving first-seen order. A caller that
// merges IDs from more than one source -- a virtual/search result set
// alongside a folder listing, a backend returning the same ID across pages,
// a batch handed to a chunked backend call -- can hold a duplicate, and
// each consumer reads it differently: scanned twice by parallel workers, or
// sent in two chunks whose second refusal (notFound for a message the first
// already moved or destroyed) keeps a gone message listed everywhere.
func DedupeIDs(ids []ID) []ID {
	seen := make(map[ID]bool, len(ids))
	out := make([]ID, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// IDStrings is the reverse of IDs, for an API or a file that takes strings.
func IDStrings(ids []ID) []string {
	if ids == nil {
		return nil
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = string(id)
	}
	return out
}
