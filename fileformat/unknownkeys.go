package fileformat

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
)

// KeepUnknownKeys returns data -- a JSON object marshalled from a value of
// type t -- with every top-level key of the file at path that t does not know
// appended, its value unchanged.
//
// Files saved by marshalling a struct used to lose every key the running
// build did not declare: a setting written by a newer build, or added by
// hand, vanished on the next unrelated save. A key t knows is never carried
// over, so clearing an omitempty field still removes it. A missing or
// unparsable file has nothing to keep; the loader has already refused a
// damaged one.
func KeepUnknownKeys(path string, data []byte, t reflect.Type) []byte {
	old, err := os.ReadFile(path)
	if err != nil {
		return data
	}
	return KeepUnknownKeysFrom(old, data, t)
}

// KeepUnknownKeysFrom is KeepUnknownKeys with the old file's bytes in hand.
func KeepUnknownKeysFrom(old, data []byte, t reflect.Type) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(old, &fields) != nil || len(fields) == 0 {
		return data
	}
	known := KnownJSONKeys(t)
	var unknown []string
	for key := range fields {
		if !known[strings.ToLower(key)] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return data
	}
	slices.Sort(unknown)
	return AppendJSONKeys(data, unknown, fields)
}

// AppendJSONKeys adds keys, with their values from fields, at the end of the
// two-space-indented JSON object data, in the same layout.
func AppendJSONKeys(data []byte, keys []string, fields map[string]json.RawMessage) []byte {
	body := bytes.TrimRight(data, " \t\r\n")
	body = bytes.TrimSuffix(body, []byte("}"))
	body = bytes.TrimRight(body, " \t\r\n")
	empty := bytes.Equal(bytes.TrimSpace(body), []byte("{"))
	out := bytes.NewBuffer(append([]byte{}, body...))
	for i, key := range keys {
		if i > 0 || !empty {
			out.WriteByte(',')
		}
		name, _ := json.Marshal(key)
		out.WriteString("\n  ")
		out.Write(name)
		out.WriteString(": ")
		if json.Indent(out, fields[key], "  ", "  ") != nil {
			out.Write(fields[key])
		}
	}
	out.WriteString("\n}")
	return out.Bytes()
}

// KnownJSONKeys is the set of keys encoding/json decodes into t's fields,
// lower-cased because Unmarshal matches keys without regard to case.
func KnownJSONKeys(t reflect.Type) map[string]bool {
	known := make(map[string]bool)
	addJSONKeys(known, t)
	return known
}

func addJSONKeys(known map[string]bool, t reflect.Type) {
	if t == nil {
		return
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			addJSONKeys(known, f.Type)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		known[strings.ToLower(name)] = true
	}
}
