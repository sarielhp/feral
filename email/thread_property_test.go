package email

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"
)

// TestBuildThreadTree_HoldsEachMessageOnce: whatever the reply headers say --
// a message answering itself, two answering each other, a reference to a
// message not in the set, two messages with one Message-ID, none at all --
// the forest holds every message exactly once, each child's Parent is the
// node that lists it, and no path loops.
func TestBuildThreadTree_HoldsEachMessageOnce(t *testing.T) {
	for seed := range uint64(500) {
		rng := rand.New(rand.NewPCG(seed, 11))
		emails := randomThreadEmails(rng)
		seen := make(map[*Email]int, len(emails))
		var walk func(n *ThreadNode, depth int)
		walk = func(n *ThreadNode, depth int) {
			if depth > len(emails) {
				t.Fatalf("seed %d: a path longer than the set loops", seed)
			}
			seen[n.Email]++
			for _, c := range n.Children {
				if c.Parent != n {
					t.Fatalf("seed %d: a child's Parent is not the node that lists it", seed)
				}
				walk(c, depth+1)
			}
		}
		for _, root := range BuildThreadTree(emails) {
			if root.Parent != nil {
				t.Fatalf("seed %d: a root has a parent", seed)
			}
			walk(root, 0)
		}
		for i := range emails {
			if seen[&emails[i]] != 1 {
				t.Fatalf("seed %d: message %d appears %d times", seed, i, seen[&emails[i]])
			}
		}
	}
}

func randomThreadEmails(rng *rand.Rand) []Email {
	n := 1 + rng.IntN(15)
	id := func() HeaderID { return HeaderID(fmt.Sprintf("<m%d@example.com>", rng.IntN(n+3))) }
	emails := make([]Email, n)
	for i := range emails {
		e := &emails[i]
		if rng.IntN(6) != 0 {
			e.MessageID = HeaderID(fmt.Sprintf("<m%d@example.com>", i))
			if rng.IntN(10) == 0 {
				e.MessageID = id()
			}
		}
		if rng.IntN(2) == 0 {
			e.InReplyTo = string(id())
		}
		if rng.IntN(3) == 0 {
			e.References = string(id()) + " " + string(id())
		}
		e.Subject = []string{"Re: plan", "plan", "Fwd: plan", "", "other"}[rng.IntN(5)]
		e.EmailDate = time.Date(2026, 1, 1+rng.IntN(3), 0, 0, 0, 0, time.UTC)
	}
	return emails
}
