package label

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func fuzzBaseName(full string) string {
	if idx := strings.LastIndex(full, "/"); idx >= 0 {
		return full[idx+1:]
	}
	return full
}

func fuzzLabelEntries(raw string) (names []string, items []Item, idMap map[string]string) {
	lines := strings.Split(raw, "\n")
	if len(lines) > 20 {
		lines = lines[:20]
	}
	names = make([]string, 0, len(lines))
	items = make([]Item, 0, len(lines))
	idMap = make(map[string]string, len(lines))
	for i, line := range lines {
		names = append(names, line)
		items = append(items, Item{
			Name:           fuzzBaseName(line),
			FullName:       line,
			MessagesTotal:  int64(i),
			MessagesUnread: int64(i % 3),
			IsLabel:        i%2 == 0,
			CountsUnknown:  i%5 == 0,
		})
		idMap[line] = strconv.Itoa(i)
	}
	return names, items, idMap
}

func FuzzLabelMatchAndTree(f *testing.F) {
	seeds := []struct {
		rawNames   string
		input      string
		configured string
	}{
		{"INBOX\nArchive\nWork/Projects\nWork/Receipts\nResearch/Spam\nDeleted Items\nTrash", "Work", "Trash"},
		{"INBOX\nINBOX\nWork\nwork\nWork", "work", "Deleted Items"},
		{"\n\nINBOX\n\nArchive\n", "", ""},
		{"Work/Projects/\nWork//Projects\n/\n/INBOX", "Projects/", "INBOX"},
		{"עבודה/פרויקטים\n收件箱/项目\nWork/חשבוניות", "פרויקטים", "חשבוניות"},
		{"%foo\n%%bar\n%archive\nINBOX\n.", "..", "Spam"},
		{"INBOX\nINBOX/Spam\nINBOX.Trash\nSpam\nJunk", "Spam", "Junk"},
		{"a\nab\nabc\nx/a\nx/b", "a", ""},
	}
	for _, s := range seeds {
		f.Add(s.rawNames, s.input, s.configured)
	}
	f.Fuzz(func(t *testing.T, rawNames string, input string, configured string) {
		names, items, idMap := fuzzLabelEntries(rawNames)
		match, cands := MatchOne(names, input)
		if match != "" {
			if len(cands) != 0 {
				t.Fatalf("MatchOne(%q, %q) = match %q with candidates %q", names, input, match, cands)
			}
			if !slices.Contains(names, match) {
				t.Fatalf("MatchOne(%q, %q) = match %q not in names", names, input, match)
			}
		}
		if len(cands) > 0 {
			if match != "" {
				t.Fatalf("MatchOne(%q, %q) = match %q with candidates %q", names, input, match, cands)
			}
			for _, c := range cands {
				if !slices.Contains(names, c) {
					t.Fatalf("MatchOne(%q, %q) candidate %q not in names", names, input, c)
				}
			}
		}
		_ = ResolveFolder(items, input, "INBOX")
		_ = ValidateNewName(input)
		created, err := ForCreate(input)
		if err == nil {
			if created.String() != input {
				t.Fatalf("ForCreate(%q) = %q, want %q", input, created.String(), input)
			}
			if ValidateNewName(input) != nil {
				t.Fatalf("ForCreate(%q) succeeded but ValidateNewName rejected it: %v",
					input, ValidateNewName(input))
			}
		}
		unique := Unique(names)
		seen := make(map[string]bool, len(unique))
		for _, n := range unique {
			if seen[n] {
				t.Fatalf("Unique(%q) contains duplicate %q: %q", names, n, unique)
			}
			seen[n] = true
		}
		tree := BuildLabelTree(items)
		for _, root := range tree {
			_ = CountAllDescendants(root)
			root.Expanded = true
		}
		_ = FlattenTree(tree)
		_, _ = FindSystemFolder(RoleTrash, items, configured)
		_, _ = FindSystemFolder(RoleSpam, items, configured)
		_ = NestedOnly(input, idMap)
	})
}
