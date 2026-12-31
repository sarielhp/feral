package fileformat

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

type fuzzSeed struct {
	oldRaw   string
	newRaw   string
	extraKey string
	extraVal string
}

type namedKey struct {
	Name string `json:"name"`
}

func FuzzRefuseWrappedAndKeepUnknown(f *testing.F) {
	seeds := []fuzzSeed{
		{oldRaw: `["a"]`, newRaw: `["b"]`},
		{oldRaw: `{"x":true}`, newRaw: `{"y":false}`},
		{oldRaw: `{"format":2,"ids":["a"]}`, newRaw: `{"ids":["b"]}`},
		{oldRaw: `{"format":1,"ids":["a"]}`, newRaw: `{"ids":["b"]}`},
		{oldRaw: `{"format":-1}`, newRaw: `{}`},
		{oldRaw: `{"format":0}`, newRaw: `{}`},
		{oldRaw: `{"format":"str"}`, newRaw: `{}`},
		{oldRaw: `{"format":`, newRaw: `not json`},
		{oldRaw: ``, newRaw: ``},
		{oldRaw: `null`, newRaw: `null`},
		{oldRaw: `{"name":"a","extra":"v"}`, newRaw: `{"name":"b"}`, extraKey: "extra", extraVal: "v"},
		{oldRaw: `{"name":"a","format":"text"}`, newRaw: `{"name":"b"}`, extraKey: "format", extraVal: "text"},
	}
	for _, s := range seeds {
		f.Add([]byte(s.oldRaw), []byte(s.newRaw), s.extraKey, s.extraVal)
	}
	f.Fuzz(func(t *testing.T, oldRaw, newRaw []byte, extraKey, extraVal string) {
		err := RefuseWrapped("test.json", oldRaw)
		refused := hasNumericFormatField(oldRaw)
		if refused && err == nil {
			t.Fatalf("RefuseWrapped(%q) = nil, want *TooNewError", oldRaw)
		}
		if err != nil {
			var tooNew *TooNewError
			if !errors.As(err, &tooNew) {
				t.Fatalf("RefuseWrapped(%q) error = %T, want *TooNewError", oldRaw, err)
			}
			if !refused {
				t.Fatalf("RefuseWrapped(%q) refused a value without a numeric format", oldRaw)
			}
		}
		_ = KeepUnknownKeysFrom(oldRaw, newRaw, reflect.TypeFor[namedKey]())
		if extraKey == "" || !utf8.ValidString(extraKey) || !utf8.ValidString(extraVal) {
			return
		}
		if strings.EqualFold(extraKey, "name") {
			return
		}
		checkUnknownKeyPreserved(t, extraKey, extraVal)
	})
}

func checkUnknownKeyPreserved(t *testing.T, extraKey, extraVal string) {
	t.Helper()
	oldObj, err := json.Marshal(map[string]string{"name": "a", extraKey: extraVal})
	if err != nil {
		t.Fatalf("marshal old object: %v", err)
	}
	newObj, err := json.Marshal(map[string]string{"name": "b"})
	if err != nil {
		t.Fatalf("marshal new object: %v", err)
	}
	out := KeepUnknownKeysFrom(oldObj, newObj, reflect.TypeFor[namedKey]())
	var got map[string]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("KeepUnknownKeysFrom(%q, %q) returned invalid JSON %q: %v", oldObj, newObj, out, err)
	}
	if got["name"] != "b" {
		t.Fatalf("KeepUnknownKeysFrom(%q, %q) lost name: got %q", oldObj, newObj, out)
	}
	if got[extraKey] != extraVal {
		t.Fatalf("KeepUnknownKeysFrom(%q, %q) lost key %q: got %q", oldObj, newObj, extraKey, out)
	}
}

func hasNumericFormatField(data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var probe struct {
		Format json.RawMessage `json:"format"`
	}
	if json.Unmarshal(trimmed, &probe) != nil || len(probe.Format) == 0 {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(probe.Format))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return false
	}
	_, ok := v.(json.Number)
	return ok
}
