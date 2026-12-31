package mute

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/fileformat"
)

func FuzzMuteLoad(f *testing.F) {
	valid := `{"format":1,"threads":[{"key":"<a@example.com>","scheme":"header-root","subject":"s","muted_at":"2026-12-01T00:00:00Z"}]}`
	f.Add([]byte(valid))
	f.Add([]byte{})
	f.Add([]byte(`{"format":`))
	f.Add([]byte(`{"format":2}`))
	f.Add([]byte(`{"format":99,"threads":[]}`))
	f.Add([]byte("null"))
	f.Add([]byte("[]"))

	f.Fuzz(func(t *testing.T, raw []byte) {
		path := filepath.Join(t.TempDir(), FileName)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		list, err := Load(path)
		if err == nil && list != nil {
			_, _ = list.Match(&email.Email{MessageID: "<a@example.com>"})
			return
		}
		if !json.Valid(raw) {
			if err == nil {
				t.Fatalf("Load accepted invalid mute JSON %q", raw)
			}
			got, readErr := os.ReadFile(path)
			if readErr != nil || !bytes.Equal(got, raw) {
				t.Fatalf("damaged mute list changed: err=%v got=%q", readErr, got)
			}
		}
		var probe List
		if json.Unmarshal(raw, &probe) == nil && probe.Format > fileformat.Current {
			var tooNew *fileformat.TooNewError
			if !errors.As(err, &tooNew) {
				t.Fatalf("mute format %d returned %v, want TooNewError", probe.Format, err)
			}
		}
	})
}
