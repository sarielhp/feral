package draft

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestReviewDec29ReusedDraft(t *testing.T) {
	s := Store{Root: t.TempDir()}
	now := time.Now()
	a, err := s.Create(now, []byte("A"))
	if err != nil {
		t.Fatal(err)
	}
	if removeErr := Remove(a); removeErr != nil {
		t.Fatal(removeErr)
	}
	b, err := s.Create(now, []byte("B"))
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("draft path reused")
	}
	if rewriteErr := Rewrite(a, []byte("revision of A"), Version([]byte("A"))); !errors.Is(rewriteErr, ErrChanged) {
		t.Fatalf("writing removed draft: %v", rewriteErr)
	}
	data, err := os.ReadFile(b)
	if err != nil || string(data) != "B" {
		t.Fatalf("second draft now %q, err %v", data, err)
	}
}
func TestReviewDec29ConcurrentEditors(t *testing.T) {
	s := Store{Root: t.TempDir()}
	initial := []byte("start")
	path, err := s.Create(time.Now(), initial)
	if err != nil {
		t.Fatal(err)
	}
	rev := Version(initial)
	if editErr := Rewrite(path, []byte("new"), rev); editErr != nil {
		t.Fatal(editErr)
	}
	if staleErr := Rewrite(path, []byte("stale"), rev); !errors.Is(staleErr, ErrChanged) {
		t.Errorf("rewrite: %v", staleErr)
	}
	if removeErr := RemoveRevision(path, rev); !errors.Is(removeErr, ErrChanged) {
		t.Errorf("cleanup: %v", removeErr)
	}
	got, err := os.ReadFile(path)
	if string(got) != "new" || err != nil {
		t.Fatalf("got %q, err %v", got, err)
	}
}
