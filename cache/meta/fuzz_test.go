package meta

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
)

func fuzzParseManifest(raw []byte) (Manifest, bool) {
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, false
	}
	return m, true
}

func fuzzParseDirManifest(raw []byte) (DirManifest, bool) {
	var m DirManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, false
	}
	return m, true
}

// fuzzAssertRead holds Read to its contract in meta.go: a manifest that
// does not parse, or parses to version 0 or below, is ErrDamaged; one that
// parses to a positive version is returned as read, even a newer one --
// refusing a newer version is Check and Open's job (validate).
func fuzzAssertRead(t *testing.T, raw []byte, got Manifest, readErr error) {
	t.Helper()
	parsed, parseOK := fuzzParseManifest(raw)
	if !parseOK || parsed.Version <= 0 {
		if readErr == nil {
			t.Fatalf("damaged manifest: Read succeeded, want ErrDamaged")
		}
		if !errors.Is(readErr, ErrDamaged) {
			t.Fatalf("damaged manifest: Read error %v, want ErrDamaged", readErr)
		}
		return
	}
	if readErr != nil {
		t.Fatalf("manifest with version %d: Read failed: %v", parsed.Version, readErr)
	}
	if got.Version != parsed.Version {
		t.Fatalf("Read returned version %d, raw parses to %d", got.Version, parsed.Version)
	}
}

func fuzzAssertErrorWhen(t *testing.T, label string, err error, want bool) {
	t.Helper()
	if !want {
		return
	}
	if err == nil {
		t.Fatalf("%s: succeeded, want an error", label)
	}
}

func fuzzAssertNoErrorWhen(t *testing.T, label string, err error, want bool) {
	t.Helper()
	if !want {
		return
	}
	if err != nil {
		t.Fatalf("%s: failed: %v, want success", label, err)
	}
}

func fuzzAssertTooNew(t *testing.T, label string, err error, want bool) {
	t.Helper()
	if !want {
		return
	}
	var tooNew *TooNewError
	if !errors.As(err, &tooNew) {
		t.Fatalf("%s: error %v is not a *TooNewError", label, err)
	}
}

// FuzzManifestReadAndOpen runs a fuzzed cache manifest through Read, Check
// and both flavours of Open: damaged input fails closed, a version newer
// than CurrentVersion is a *TooNewError from Check and Open, and nothing
// may panic.
func FuzzManifestReadAndOpen(f *testing.F) {
	f.Add([]byte(`{"version":2,"backend":"gmail","id_scheme":"gmail","written_by":"1.0"}`), "gmail")
	f.Add([]byte(`{"version":99,"backend":"gmail","id_scheme":"gmail","written_by":"9.9"}`), "gmail")
	f.Add([]byte(`not json`), "jmap")
	f.Add([]byte{}, "outlook")
	f.Add([]byte(`{"version":1,"backend":"outlook","id_scheme":"graph-immutable"}`), "outlook")
	f.Add([]byte(`{"version":2,"backend":"gmail","id_scheme":"bogus"}`), "gmail")
	f.Add([]byte(`{"version":0}`), "")
	f.Add([]byte(`null`), "mbox")
	f.Fuzz(func(t *testing.T, raw []byte, backend string) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, FileName), raw, 0600); err != nil {
			return
		}
		acct := cachedir.At(dir)
		got, _, readErr := Read(acct)
		fuzzAssertRead(t, raw, got, readErr)
		parsed, parseOK := fuzzParseManifest(raw)
		damagedWant := !parseOK || parsed.Version <= 0
		tooNewWant := parseOK && parsed.Version > CurrentVersion
		checkErr := Check(acct, backend)
		_, dryErr := Open(acct, backend, Options{DryRun: true, Build: "fuzz"})
		_, writeErr := Open(acct, backend, Options{Build: "fuzz"})
		fuzzAssertErrorWhen(t, "Check", checkErr, damagedWant)
		fuzzAssertErrorWhen(t, "Open(dry-run)", dryErr, damagedWant)
		fuzzAssertErrorWhen(t, "Open(write)", writeErr, damagedWant)
		fuzzAssertTooNew(t, "Check", checkErr, tooNewWant)
		fuzzAssertTooNew(t, "Open(dry-run)", dryErr, tooNewWant)
		fuzzAssertTooNew(t, "Open(write)", writeErr, tooNewWant)
	})
}

// FuzzDirManifestOpenDir runs a fuzzed download-directory manifest through
// OpenDir with and without writing. readDirManifest refuses a damaged or
// newer manifest with a plain error naming the newer build -- unlike the
// account-cache manifest it does not return a *TooNewError -- and nothing
// may panic.
func FuzzDirManifestOpenDir(f *testing.F) {
	f.Add([]byte(`{"version":1,"written_by":"1.0"}`), "1.0")
	f.Add([]byte(`{"version":2}`), "9.9")
	f.Add([]byte(`{"version":99,"written_by":"9.9"}`), "fuzz")
	f.Add([]byte(`not json`), "x")
	f.Add([]byte{}, "")
	f.Add([]byte(`{"version":0}`), "y")
	f.Add([]byte(`null`), "")
	f.Fuzz(func(t *testing.T, raw []byte, build string) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, DownloadDirFile), raw, 0600); err != nil {
			return
		}
		parsed, parseOK := fuzzParseDirManifest(raw)
		validWant := parseOK && parsed.Version > 0 && parsed.Version <= DownloadDirVersion
		errNoWrite := OpenDir(dir, DownloadDirFile, build, false)
		errWrite := OpenDir(dir, DownloadDirFile, build, true)
		fuzzAssertErrorWhen(t, "OpenDir(no-write)", errNoWrite, !validWant)
		fuzzAssertErrorWhen(t, "OpenDir(write)", errWrite, !validWant)
		fuzzAssertNoErrorWhen(t, "OpenDir(no-write)", errNoWrite, validWant)
		fuzzAssertNoErrorWhen(t, "OpenDir(write)", errWrite, validWant)
		if parseOK && parsed.Version > DownloadDirVersion {
			if errNoWrite == nil || !strings.Contains(errNoWrite.Error(), "Install a newer feral") {
				t.Fatalf("OpenDir(no-write): %v, want a newer-version refusal", errNoWrite)
			}
		}
	})
}
