package followup

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/sarielhp/feral/fileformat"
)

func FuzzFollowupLoad(f *testing.F) {
	valid := `{"format":1,"entries":[{"account":"a","id":"1","sent":"2026-12-01T00:00:00Z","due":"2026-12-02T00:00:00Z","created":"2026-12-01T00:00:00Z"}]}`
	f.Add([]byte(valid))
	f.Add([]byte{})
	f.Add([]byte(`{"format":"damaged`))
	f.Add([]byte(`{"format":2}`))
	f.Add([]byte(`{"format":99,"entries":[]}`))
	f.Add([]byte("null"))
	f.Add([]byte("[]"))

	f.Fuzz(func(t *testing.T, raw []byte) {
		dir := t.TempDir()
		file, err := writeAndLoadFollowup(t, dir, raw)
		if err == nil && file != nil {
			matched, unknown := Select(file.Entries, []string{"1"})
			if len(matched)+len(unknown) == 0 {
				t.Fatal("Select dropped followup ref 1")
			}
			return
		}
		checkFollowupFailure(t, Path(dir), raw, err)
	})
}

func writeAndLoadFollowup(t *testing.T, dir string, raw []byte) (*File, error) {
	t.Helper()
	if err := os.WriteFile(Path(dir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(dir)
}

func checkFollowupFailure(t *testing.T, path string, raw []byte, err error) {
	t.Helper()
	if !json.Valid(raw) {
		if err == nil {
			t.Fatalf("Load accepted invalid followup JSON %q", raw)
		}
		got, readErr := os.ReadFile(path)
		if readErr != nil || !bytes.Equal(got, raw) {
			t.Fatalf("damaged followup file modified: err=%v got=%q", readErr, got)
		}
	}
	var probe File
	if json.Unmarshal(raw, &probe) != nil || probe.Format <= fileformat.Current {
		return
	}
	var tooNew *fileformat.TooNewError
	if !errors.As(err, &tooNew) {
		t.Fatalf("followup format %d gave %v, want TooNewError", probe.Format, err)
	}
}
