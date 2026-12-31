package label

import "testing"

func TestReviewDec29AmbiguousRole(t *testing.T) {
	a, b := Item{FullName: "Spam"}, Item{FullName: "spam"}
	x, e1 := FindSystemFolder(RoleSpam, []Item{a, b}, "OldJunk")
	y, e2 := FindSystemFolder(RoleSpam, []Item{b, a}, "OldJunk")
	if e1 == nil || e2 == nil {
		t.Fatalf("same two mailboxes, different roles %q and %q", x, y)
	}
}
func TestReviewDec29ExactConfiguredRole(t *testing.T) {
	items := []Item{{FullName: "Spam"}, {FullName: "spam"}}
	got, err := FindSystemFolder(RoleSpam, items, "spam")
	if err != nil || got.String() != "spam" {
		t.Fatalf("exact configured role = %q, %v", got, err)
	}
}
