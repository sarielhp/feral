package label

import (
	"fmt"
	"sort"
	"strings"
)

// NestedOnlyError is a folder name that no folder has as its full path, though
// folders inside others end in it. It is neither a match nor a missing folder:
// taking Research/Spam for Spam would empty a folder of the user's, and
// creating Receipts beside Finance/Receipts would file mail where nobody
// looks. So whatever asked stops, and the user writes the full path.
type NestedOnlyError struct {
	Name  string
	Found []string
}

func (e *NestedOnlyError) Error() string {
	const shown = 3
	quoted := make([]string, 0, shown)
	for _, path := range e.Found[:min(shown, len(e.Found))] {
		quoted = append(quoted, fmt.Sprintf("%q", path))
	}
	list := strings.Join(quoted, ", ")
	if more := len(e.Found) - shown; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return fmt.Sprintf("there is no folder %q, only %s; write the folder's full path, or create %q first", e.Name, list, e.Name)
}

// NestedOnly is the NestedOnlyError for name when folders of ids, keyed by
// full path, end in it, and nil when none does. It is asked once an exact
// lookup has failed.
func NestedOnly[ID any](name string, ids map[string]ID) error {
	suffix := "/" + strings.ToLower(name)
	var found []string
	for path := range ids {
		if strings.HasSuffix(strings.ToLower(path), suffix) {
			found = append(found, path)
		}
	}
	if len(found) == 0 {
		return nil
	}
	sort.Strings(found)
	return &NestedOnlyError{Name: name, Found: found}
}
