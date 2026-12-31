package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
)

func writeAliasFakeFeral(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("fake feral directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatalf("fake feral %s: %v", path, err)
	}
}

func runAliasRemoteScript(t *testing.T, home, pathEnv string, m cfg_g.Machine, args []string) (string, int) {
	t.Helper()
	script := aliasRemoteScript(m, args)
	if strings.Contains(script, "'") {
		t.Fatalf("aliasRemoteScript contains a single quote: %s", script)
	}
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "PATH=" + pathEnv}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(out), exit.ExitCode()
	}
	t.Fatalf("running script %q: %v", script, err)
	return "", -1
}

func aliasScriptFakeFeral(record string) string {
	return fmt.Sprintf(`#!/bin/sh
last=
for a in "$@"; do last="$a"; done
if [ "$last" = "--help" ]; then exit 0; fi
printf '%%s\n' "$@" > %q
`, record)
}

func readAliasRecordedArgs(t *testing.T, record string) []string {
	t.Helper()
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestAliasRemoteScriptNoSingleQuote(t *testing.T) {
	machines := []cfg_g.Machine{
		{SSH: "m.example", Feral: "~/bin/feral"},
		{SSH: "user@m.example", Feral: "/opt/feral"},
		{SSH: "m.example"},
	}
	argsList := [][]string{
		{"--dry-run", "contacts", "alias", "export"},
		{"contacts", "alias", "import", "--force"},
	}
	for _, m := range machines {
		for _, args := range argsList {
			script := aliasRemoteScript(m, args)
			if strings.Contains(script, "'") {
				t.Errorf("script for %+v %v has a single quote: %s", m, args, script)
			}
		}
	}
}

func TestAliasRemoteScriptExitCodes(t *testing.T) {
	emptyBin := t.TempDir()

	t.Run("no feral exits 4", func(t *testing.T) {
		home := t.TempDir()
		_, code := runAliasRemoteScript(t, home, emptyBin, cfg_g.Machine{SSH: "m"}, []string{"contacts", "alias", "export"})
		if code != 4 {
			t.Fatalf("exit = %d, want 4", code)
		}
	})

	t.Run("no configuration exits 3", func(t *testing.T) {
		home := t.TempDir()
		bin := t.TempDir()
		writeAliasFakeFeral(t, filepath.Join(bin, "feral"), "#!/bin/sh\nexit 0\n")
		_, code := runAliasRemoteScript(t, home, bin, cfg_g.Machine{SSH: "m"}, []string{"contacts", "alias", "export"})
		if code != 3 {
			t.Fatalf("exit = %d, want 3", code)
		}
	})

	t.Run("old feral exits 5", func(t *testing.T) {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".config", "feral"), 0o700); err != nil {
			t.Fatal(err)
		}
		bin := t.TempDir()
		writeAliasFakeFeral(t, filepath.Join(bin, "feral"), "#!/bin/sh\nexit 1\n")
		_, code := runAliasRemoteScript(t, home, bin, cfg_g.Machine{SSH: "m"}, []string{"contacts", "alias", "export"})
		if code != 5 {
			t.Fatalf("exit = %d, want 5", code)
		}
	})
}

func TestAliasRemoteScriptExecsGivenArgs(t *testing.T) {
	args := []string{"--dry-run", "contacts", "alias", "export"}
	t.Run("feral field with tilde", func(t *testing.T) {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".config", "feral"), 0o700); err != nil {
			t.Fatal(err)
		}
		record := filepath.Join(t.TempDir(), "record")
		writeAliasFakeFeral(t, filepath.Join(home, "bin", "feral"), aliasScriptFakeFeral(record))
		_, code := runAliasRemoteScript(t, home, t.TempDir(), cfg_g.Machine{SSH: "m", Feral: "~/bin/feral"}, args)
		if code != 0 {
			t.Fatalf("exit = %d, want 0", code)
		}
		if got := readAliasRecordedArgs(t, record); !reflect.DeepEqual(got, args) {
			t.Errorf("recorded args = %v, want %v", got, args)
		}
	})

	t.Run("resolved from PATH", func(t *testing.T) {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".config", "feral"), 0o700); err != nil {
			t.Fatal(err)
		}
		bin := t.TempDir()
		record := filepath.Join(t.TempDir(), "record")
		writeAliasFakeFeral(t, filepath.Join(bin, "feral"), aliasScriptFakeFeral(record))
		_, code := runAliasRemoteScript(t, home, bin, cfg_g.Machine{SSH: "m"}, args)
		if code != 0 {
			t.Fatalf("exit = %d, want 0", code)
		}
		if got := readAliasRecordedArgs(t, record); !reflect.DeepEqual(got, args) {
			t.Errorf("recorded args = %v, want %v", got, args)
		}
	})
}
