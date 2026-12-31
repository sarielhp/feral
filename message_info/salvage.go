package message_info

import (
	"bytes"
	"errors"
	"fmt"
	"os"
)

// Salvage reads every record it can from a damaged log, those after the
// damage too: ReadFromFile stops there, and truncating the log to what it read
// lost the user's spam decisions about every message recorded later.
//
// Past the damage nothing marks where a record begins, so each offset is
// tried, and what decodes counts only if it is one this build could have
// written (plausible) with another record or the end of the log behind it.
func Salvage(path string) (map[string]Compact, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]Compact), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read message_info: %w", err)
	}
	result := make(map[string]Compact)
	damaged := false
	for off := 0; off < len(data); {
		id, c, size, ok := decodeRecord(data[off:])
		next := off + size
		followed := ok && (next == len(data) || data[next] == Version || !damaged && isOldVersion(data[next]))
		if ok && damaged {
			ok = followed && data[off] == Version && plausible(id, c)
		}
		if ok && (followed || plausible(id, c)) {
			result[id] = c
		}
		if followed && ok {
			off = next
			continue
		}
		// A record cut short takes the first bytes of the next one for its
		// own, so the search goes on inside it.
		damaged = true
		off++
	}
	return result, nil
}

func isOldVersion(b byte) bool { return b == v2Version || b == legacyVersion }

// decodeRecord reads the record data begins with and says how long it is.
func decodeRecord(data []byte) (id string, c Compact, size int, ok bool) {
	r := bytes.NewReader(data[1:])
	var err error
	switch data[0] {
	case Version:
		id, c, err = readCurrentRecord(newByteReader(r))
	case v2Version:
		id, c, err = readV2Record(newByteReader(r))
	case legacyVersion:
		id, c, err = readLegacyRecord(newByteReader(r))
	default:
		return "", Compact{}, 0, false
	}
	return id, c, len(data) - r.Len(), err == nil
}

// plausible reports whether a record found by search is one that was written:
// a printable ID, a calendar date and an override that exists.
func plausible(id string, c Compact) bool {
	for i := 0; i < len(id); i++ {
		if id[i] <= ' ' || id[i] >= 0x7f {
			return false
		}
	}
	month, day := c.Date/100%100, c.Date%100
	return c.Date < 30000101 && month >= 1 && month <= 12 && day >= 1 && day <= 31 && c.Override <= OverrideSpam
}
