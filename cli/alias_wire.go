package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/contacts"
)

// The alias clock's wire format: one JSON block between two marker lines.
// The reader ignores everything outside the markers, because shell startup
// files and warnings can print there.
const (
	stampBlockMaxBytes = 4 << 20
	stampBlockBegin    = "-----BEGIN FERAL ALIAS STAMPS-----"
	stampBlockEnd      = "-----END FERAL ALIAS STAMPS-----"
)

type stampBlock struct {
	Format  int                            `json:"format"`
	Feral   string                         `json:"feral"`
	Entries map[string]contacts.AliasStamp `json:"entries"`
}

// writeStampBlock writes entries as one marker-delimited block.
func writeStampBlock(w io.Writer, entries map[string]contacts.AliasStamp) error {
	if entries == nil {
		entries = map[string]contacts.AliasStamp{}
	}
	data, err := json.Marshal(stampBlock{
		Format:  contacts.AliasStampsFormat,
		Feral:   app.Version,
		Entries: entries,
	})
	if err != nil {
		return fmt.Errorf("encoding alias stamps: %w", err)
	}
	if _, err := fmt.Fprintf(w, "%s\n%s\n%s\n", stampBlockBegin, data, stampBlockEnd); err != nil {
		return fmt.Errorf("writing alias stamps: %w", err)
	}
	return nil
}

// readStampBlock decodes one block from r, capped at 4 MiB. Invalid entries
// are reported on stderr and dropped.
func readStampBlock(r io.Reader) (map[string]contacts.AliasStamp, error) {
	entries, refused, err := scanStampBlock(r)
	if err != nil {
		return nil, err
	}
	printRefusedAliasKeys(os.Stderr, refused)
	return entries, nil
}

// scanStampBlock is readStampBlock with the keys ValidateStamps refused
// returned to the caller instead of written to stderr.
func scanStampBlock(r io.Reader) (map[string]contacts.AliasStamp, []string, error) {
	data, err := io.ReadAll(io.LimitReader(r, stampBlockMaxBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("reading alias stamp block: %w", err)
	}
	if len(data) > stampBlockMaxBytes {
		return nil, nil, fmt.Errorf("alias stamp block is over %d bytes", stampBlockMaxBytes)
	}
	payload, err := extractStampBlock(data)
	if err != nil {
		return nil, nil, err
	}
	var block stampBlock
	if err = json.Unmarshal([]byte(payload), &block); err != nil {
		return nil, nil, fmt.Errorf("parsing alias stamp block: %w", err)
	}
	if block.Format > contacts.AliasStampsFormat {
		return nil, nil, fmt.Errorf("alias stamp format %d is newer than this feral understands", block.Format)
	}
	if block.Format < 1 {
		return nil, nil, fmt.Errorf("alias stamp block has no format")
	}
	entries, refused := contacts.ValidateStamps(block.Entries, time.Now().UTC())
	return entries, refused, nil
}

// extractStampBlock finds the one marker-delimited payload in data. Anything
// outside the markers is ignored; a missing marker, an out-of-order marker or
// a second block is refused.
func extractStampBlock(data []byte) (string, error) {
	lines := strings.Split(string(data), "\n")
	var payload []string
	state := 0 // 0 before begin, 1 inside, 2 after end
	for _, raw := range lines {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		switch line {
		case stampBlockBegin:
			if state != 0 {
				return "", fmt.Errorf("more than one alias stamp block")
			}
			state = 1
		case stampBlockEnd:
			if state != 1 {
				return "", fmt.Errorf("malformed alias stamp block: unexpected end marker")
			}
			state = 2
		default:
			if state == 1 {
				payload = append(payload, raw)
			}
		}
	}
	switch state {
	case 0:
		return "", fmt.Errorf("alias stamp block has no begin marker")
	case 1:
		return "", fmt.Errorf("alias stamp block has no end marker")
	default:
		return strings.TrimSpace(strings.Join(payload, "\n")), nil
	}
}

// printRefusedAliasKeys writes one line per refused key.
func printRefusedAliasKeys(w io.Writer, keys []string) {
	for _, key := range keys {
		fmt.Fprintf(w, "refused %s\n", key)
	}
}
