package cfg_g

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sarielhp/feral/fileformat"
)

func fuzzWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func fuzzConfigTooNew(raw []byte) bool {
	var probe FileConfig
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	return probe.Accounts != nil && probe.Format > 1
}

func fuzzCheckConfigLoad(t *testing.T, configRaw, accountRaw, listRaw []byte) {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	fuzzWriteFile(t, configPath, configRaw)
	accDir := filepath.Join(dir, "accounts", SanitizeLabelForCache("acc"))
	if err := os.MkdirAll(accDir, 0700); err != nil {
		t.Fatal(err)
	}
	fuzzWriteFile(t, filepath.Join(accDir, "account.json"), accountRaw)
	fuzzWriteFile(t, filepath.Join(accDir, "blacklist.json"), listRaw)

	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	_, loadErr := LoadConfigFile(configPath)
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("LoadConfigFile altered config.json for %q", configRaw)
	}
	if !json.Valid(configRaw) && loadErr == nil {
		t.Fatalf("invalid JSON config accepted: %q", configRaw)
	}
	if !fuzzConfigTooNew(configRaw) {
		return
	}
	var tooNew *fileformat.TooNewError
	if !errors.As(loadErr, &tooNew) {
		t.Fatalf("newer config format returned %v, want *fileformat.TooNewError", loadErr)
	}
}

func fuzzCheckAccountLoad(t *testing.T, accountRaw, listRaw []byte) {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	fuzzWriteFile(t, configPath, []byte(`{"accounts":[{"name":"acc","type":"gmail"}]}`))
	accDir := filepath.Join(dir, "accounts", SanitizeLabelForCache("acc"))
	if err := os.MkdirAll(accDir, 0700); err != nil {
		t.Fatal(err)
	}
	accPath := filepath.Join(accDir, "account.json")
	listPath := filepath.Join(accDir, "blacklist.json")
	fuzzWriteFile(t, accPath, accountRaw)
	fuzzWriteFile(t, listPath, listRaw)
	_, err := LoadConfigFile(configPath)

	if !json.Valid(accountRaw) {
		if err == nil {
			t.Fatalf("invalid account.json accepted: %q", accountRaw)
		}
		got, readErr := os.ReadFile(accPath)
		if readErr != nil || !bytes.Equal(got, accountRaw) {
			t.Fatalf("damaged account.json was changed: %q", got)
		}
	}
	if !json.Valid(listRaw) {
		if err == nil {
			t.Fatalf("invalid blacklist.json accepted: %q", listRaw)
		}
		got, readErr := os.ReadFile(listPath)
		if readErr != nil || !bytes.Equal(got, listRaw) {
			t.Fatalf("damaged blacklist.json was changed: %q", got)
		}
	}
}

func FuzzLoadConfigFile(f *testing.F) {
	validConfig := `{"accounts":[{"name":"acc","type":"gmail"}]}`
	validAccount := `{"name":"acc","type":"gmail"}`
	validList := `["spam@example.com"]`
	seeds := []struct{ config, account, list string }{
		{validConfig, validAccount, validList},
		{`{"accounts":[`, validAccount, validList},
		{validConfig, `{"name":`, validList},
		{validConfig, validAccount, `["spam@example.com", `},
		{`{"format":2,"accounts":[]}`, validAccount, validList},
		{validConfig, `{"name":"acc","type":"gmail","format":2}`, validList},
		{validConfig, validAccount, `{"format":2,"list":["x"]}`},
		{``, ``, ``},
		{`null`, `null`, `null`},
		{`[]`, `[]`, `[]`},
	}
	for _, s := range seeds {
		f.Add([]byte(s.config), []byte(s.account), []byte(s.list))
	}
	f.Fuzz(func(t *testing.T, configRaw, accountRaw, listRaw []byte) {
		fuzzCheckConfigLoad(t, configRaw, accountRaw, listRaw)
		fuzzCheckAccountLoad(t, accountRaw, listRaw)
	})
}

func FuzzParseLabelRefAndSpecs(f *testing.F) {
	for _, raw := range []string{
		"%Inbox", "%acc:Projects/2026", "%all:Archive", "acc:Inbox",
		"a@b.com,c@example.com", "~/mail/%Y/%m", "", ":", "%", "%%", "acc:",
		"%1:x", "\x00",
	} {
		f.Add(raw)
	}
	fixedTime := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, raw string) {
		ref, err := ParseLabelRef(raw)
		_, _ = ParseAccountLabelSpec(raw)
		_, _ = ParseMyEmails(raw)
		_ = ParseSaveLocations(raw)
		_, _ = ExpandSavePath(raw, fixedTime)
		if err != nil {
			return
		}
		rendered := ref.String()
		if rendered == "" {
			t.Fatalf("ParseLabelRef(%q) rendered an empty string", raw)
		}
		if _, roundTripErr := ParseLabelRef(rendered); roundTripErr != nil {
			t.Fatalf("ParseLabelRef(%q) -> %q did not round-trip: %v", raw, rendered, roundTripErr)
		}
	})
}

func fuzzKnownConfigKey(key string) bool {
	typ := reflect.TypeFor[FileConfig]()
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.PkgPath != "" {
			continue
		}
		tag := strings.Split(field.Tag.Get("json"), ",")[0]
		if tag != "" && tag != "-" && strings.EqualFold(key, tag) {
			return true
		}
		if strings.EqualFold(key, field.Name) {
			return true
		}
	}
	return false
}

func fuzzWriteUnknownKeyConfig(t *testing.T, extraKey, extraVal string) string {
	t.Helper()
	obj := map[string]any{
		"accounts": []any{map[string]string{"name": "acc", "type": "gmail"}},
		extraKey:   extraVal,
	}
	data, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "config.json")
	fuzzWriteFile(t, configPath, data)
	return configPath
}

func FuzzKeepUnknownKeysRoundTrip(f *testing.F) {
	f.Add("custom_key", "custom value")
	f.Add("another-key", "with \"quotes\" and \n newline")
	for _, key := range []string{"accounts", "format", "ACCOUNTS", "Username", "save_locations"} {
		f.Add(key, "skipped")
	}
	f.Fuzz(func(t *testing.T, extraKey, extraVal string) {
		if extraKey == "" || !utf8.ValidString(extraKey) || !utf8.ValidString(extraVal) || fuzzKnownConfigKey(extraKey) {
			return
		}
		configPath := fuzzWriteUnknownKeyConfig(t, extraKey, extraVal)
		fc, err := LoadConfigFile(configPath)
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if saveErr := SaveConfigFile(configPath, fc); saveErr != nil {
			t.Fatalf("save: %v", saveErr)
		}
		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]json.RawMessage
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("config.json is not JSON after save: %v (%s)", err, data)
		}
		raw, ok := out[extraKey]
		if !ok {
			t.Fatalf("unknown key %q was dropped from config.json", extraKey)
		}
		var got string
		if err := json.Unmarshal(raw, &got); err != nil || got != extraVal {
			t.Fatalf("unknown key %q changed: got %s, want %q", extraKey, raw, extraVal)
		}
	})
}
