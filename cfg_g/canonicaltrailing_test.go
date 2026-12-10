package cfg_g

import (
	"path/filepath"
	"testing"
)

// decodeJSONValue "decodes one JSON document ... refusing trailing data",
// and canonicalJSON is built on it. Trailing garbage such as a second
// document is refused, but a trailing '}' or ']' is not data dec.More()
// reports (it only peeks for another element), so `{"a":1}}` decodes as
// {"a":1} and is rewritten as if the extra brace were not there, instead
// of being refused as damaged.
func TestCanonicalTrailingDataRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, data := range []string{`{"a":1}}`, `{"a":1}]`, `[1,2]]`, `[1,2]}`} {
		out, err := canonicalJSON(path, []byte(data))
		if err == nil {
			t.Errorf("canonicalJSON(%q) = %q, nil; want refusal of trailing data", data, out)
		}
	}
}
