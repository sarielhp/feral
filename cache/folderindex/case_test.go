package folderindex

import (
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/email"
	"slices"
	"testing"
)

func TestReviewDec29CaseSensitiveIndexes(t *testing.T) {
	a := cachedir.At(t.TempDir())
	old := meta.Manifest{Version: 1, Backend: "jmap", IDScheme: meta.SchemeJMAP}
	if err := meta.Write(a, old); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceAll(a, "Work", []email.ID{"unknown"}); err != nil {
		t.Fatal(err)
	}
	if _, err := meta.Open(a, "jmap", meta.Options{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if m, _, err := meta.Read(a); err != nil || m.Version != 1 {
		t.Fatalf("preview changed v1 manifest %+v: %v", m, err)
	}
	if _, err := meta.Open(a, "jmap", meta.Options{}); err != nil {
		t.Fatal(err)
	}
	if key := FindKeyForID(a, "unknown"); key != "" {
		t.Fatalf("adopted ambiguous old key %q", key)
	}
	for _, name := range []string{"Work", "work", "Work/A"} {
		if err := AppendBatch(a, name, []email.ID{email.ID(name)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := MoveBatch(a, []email.ID{"Work"}, "Work", "work"); err != nil {
		t.Fatal(err)
	}
	if err := Forget(a, "Work"); err != nil {
		t.Fatal(err)
	}
	folders, err := Folders(a)
	if err != nil || !slices.Equal(folders, []string{"work"}) {
		t.Fatalf("folders %v, %v", folders, err)
	}
	ids, err := IDs(a, "work")
	if err != nil || !slices.Equal(ids, []email.ID{"work", "Work"}) {
		t.Fatalf("surviving IDs %v, %v", ids, err)
	}
	if name := ServerName([]string{"Work", "work"}, FindKeyForID(a, "Work")); name != "work" {
		t.Fatalf("resolved %q", name)
	}
}
