package interactive

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestTuiProbeDemoSession drives tools/tui_probe itself, step by step as an
// agent would: start a demo session, press a key, find a known demo subject
// on the screen, stop, and check that nothing carrying the session
// directory survived. It is a Go test here rather than a Ruby test because
// the FERAL_INTERACTIVE=1 gating and the tool requirements already live in
// this package. Not part of tools/gate, like every test here.
//
//	FERAL_INTERACTIVE=1 go test ./interactive/ -run TuiProbe -v -count=1
func TestTuiProbeDemoSession(t *testing.T) {
	requireInteractive(t)
	probe, err := filepath.Abs(filepath.Join("..", "tools", "tui_probe"))
	if err != nil {
		t.Fatal(err)
	}
	// 40 rows hold all 30 demo messages on one screen, whatever the viewport
	// does with the selection.
	id := strings.TrimSpace(runProbe(t, probe, "start", "--cols", "100", "--rows", "40"))
	if id == "" || strings.ContainsAny(id, " \n") {
		t.Fatalf("start printed %q, want one session id", id)
	}
	// Best effort if a step below fails before the explicit stop.
	t.Cleanup(func() { _ = exec.Command(probe, "stop", id).Run() })

	screen := runProbe(t, probe, "screen", id)
	if !strings.Contains(screen, "Q4 planning kickoff") {
		t.Fatalf("demo subject not on the first screen:\n%s", screen)
	}
	runProbe(t, probe, "keys", id, "j")
	screen = runProbe(t, probe, "screen", id)
	if !strings.Contains(screen, "Q4 planning kickoff") {
		t.Fatalf("demo subject gone after one key:\n%s", screen)
	}

	// Common key names are keys, not letters to type: typed out,
	// pgdn is p, g, d, n -- and d deletes. An unknown multi-letter
	// name is refused whole, before anything is sent, listing the
	// valid names; text still goes through text:NAME.
	runProbe(t, probe, "keys", id, "pgdn")
	runProbe(t, probe, "keys", id, "pgup")
	runProbe(t, probe, "keys", id, "text:j")
	out := runProbeExpectFail(t, probe, "keys", id, "boguskey")
	if !strings.Contains(out, "boguskey") || !strings.Contains(out, "pgdn") || !strings.Contains(out, "tab") {
		t.Fatalf("unknown key refusal does not name the key and the valid names:\n%s", out)
	}
	screen = runProbe(t, probe, "screen", id)
	if !strings.Contains(screen, "Q4 planning kickoff") {
		t.Fatalf("demo subject gone after the refused key:\n%s", screen)
	}

	runProbe(t, probe, "stop", id)
	assertNoProbeProcesses(t, id)
}

// runProbeExpectFail runs a probe command that must fail, and returns
// its output for checking the refusal.
func runProbeExpectFail(t *testing.T, probe string, args ...string) string {
	t.Helper()
	out, err := exec.Command(probe, args...).CombinedOutput()
	if err == nil {
		t.Fatalf("tui_probe %s succeeded, want a refusal:\n%s", strings.Join(args, " "), out)
	}
	return string(out)
}

func runProbe(t *testing.T, probe string, args ...string) string {
	t.Helper()
	out, err := exec.Command(probe, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("tui_probe %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// assertNoProbeProcesses polls until no process is running with the session
// directory in its environment.
func assertNoProbeProcesses(t *testing.T, id string) {
	t.Helper()
	marker := filepath.Join("tui-probe", id)
	deadline := time.Now().Add(10 * time.Second)
	for {
		carriers := probeCarriers(marker)
		if len(carriers) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("processes carrying %s survived stop: %s", marker, strings.Join(carriers, "; "))
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func probeCarriers(marker string) []string {
	paths, _ := filepath.Glob("/proc/[0-9]*/environ")
	var carriers []string
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), marker) {
			continue
		}
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		cmdline, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "cmdline"))
		carriers = append(carriers, fmt.Sprintf("%d %s", pid, strings.ReplaceAll(string(cmdline), "\x00", " ")))
	}
	return carriers
}

// TestTuiProbeWritableNeedsLive holds the one way out of --read-only to a
// live test account: --writable alone, or beside --demo or --fixtures,
// is refused before anything starts.
func TestTuiProbeWritableNeedsLive(t *testing.T) {
	requireInteractive(t)
	probe, err := filepath.Abs(filepath.Join("..", "tools", "tui_probe"))
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"start", "--writable"},
		{"start", "--demo", "--writable"},
		{"start", "--fixtures", "../testdata/screens", "--writable"},
	} {
		out := runProbeExpectFail(t, probe, args...)
		if !strings.Contains(out, "--writable needs --live") {
			t.Fatalf("tui_probe %s: refusal does not name --live:\n%s", strings.Join(args, " "), out)
		}
	}
}
