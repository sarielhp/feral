package cfg_g

import (
	"encoding/json"
	"reflect"

	"github.com/sarielhp/feral/fileformat"
)

// keepUnknownKeys returns data -- a JSON object marshalled from a value of
// type t -- with every top-level key of the file at path that t does not know
// appended, its value unchanged. The logic is fileformat.KeepUnknownKeys's,
// shared with the other struct-saved files (contacts, mute); see there.
func keepUnknownKeys(path string, data []byte, t reflect.Type) []byte {
	return fileformat.KeepUnknownKeys(path, data, t)
}

// keepUnknownKeysFrom is keepUnknownKeys with the old file's bytes in hand.
func keepUnknownKeysFrom(old, data []byte, t reflect.Type) []byte {
	return fileformat.KeepUnknownKeysFrom(old, data, t)
}

// appendJSONKeys adds keys, with their values from fields, at the end of the
// two-space-indented JSON object data, in the same layout.
func appendJSONKeys(data []byte, keys []string, fields map[string]json.RawMessage) []byte {
	return fileformat.AppendJSONKeys(data, keys, fields)
}
