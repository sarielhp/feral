package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
)

// sshStub puts a script named ssh first on PATH.
func sshStub(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A helper that outlives ssh and holds its output open does not hold the sync:
// neither past the deadline nor after ssh has answered.
func TestSSHAliasRemoteDoesNotWaitForHelpers(t *testing.T) {
	m := cfg_g.Machine{SSH: "other"}
	for name, tc := range map[string]struct {
		script string
		fails  bool
	}{
		"deadline": {"sleep 8 &\nsleep 8\n", true},
		"answered": {"echo answer\nsleep 8 &\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			sshStub(t, tc.script)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			start := time.Now()
			out, _, code, err := sshAliasRemote(ctx, m, []string{"contacts", "alias", "export"}, nil)
			if took := time.Since(start); took > 6*time.Second {
				t.Errorf("returned after %v", took)
			}
			if (err != nil) != tc.fails || code != 0 {
				t.Errorf("err = %v, code = %d; want an error: %v", err, code, tc.fails)
			}
			if !tc.fails && string(out) != "answer\n" {
				t.Errorf("stdout = %q", out)
			}
		})
	}
}
