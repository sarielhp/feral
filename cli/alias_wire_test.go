package cli

import (
	"bytes"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/contacts"
)

func wireTestEntries() map[string]contacts.AliasStamp {
	at := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	return map[string]contacts.AliasStamp{
		"ann": {Alias: "Ann", Address: "ann@wire.example", Name: "Ann Wire", Time: at, Host: "laptop"},
		"old": {Alias: "old", Deleted: true, Time: at.Add(time.Second), Host: "desk"},
	}
}

func TestStampBlockRoundTrip(t *testing.T) {
	entries := wireTestEntries()
	var buf bytes.Buffer
	if err := writeStampBlock(&buf, entries); err != nil {
		t.Fatal(err)
	}
	text := buf.String()
	if !strings.Contains(text, stampBlockBegin+"\n") || !strings.Contains(text, "\n"+stampBlockEnd+"\n") {
		t.Fatalf("block lacks marker lines:\n%s", text)
	}
	got, err := readStampBlock(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, entries) {
		t.Errorf("round trip = %+v, want %+v", got, entries)
	}
}

func TestStampBlockIgnoresNoiseAroundMarkers(t *testing.T) {
	entries := wireTestEntries()
	var block bytes.Buffer
	if err := writeStampBlock(&block, entries); err != nil {
		t.Fatal(err)
	}
	var input bytes.Buffer
	input.WriteString("Welcome to fish, the friendly interactive shell\n")
	input.WriteString("warning: something printed before\n")
	input.Write(block.Bytes())
	input.WriteString("logout\n")
	got, err := readStampBlock(&input)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, entries) {
		t.Errorf("noisy round trip = %+v, want %+v", got, entries)
	}
}

func TestStampBlockRefusesMalformedInputs(t *testing.T) {
	entries := wireTestEntries()
	var block bytes.Buffer
	if err := writeStampBlock(&block, entries); err != nil {
		t.Fatal(err)
	}
	good := block.String()
	lines := strings.Split(strings.TrimSuffix(good, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("block has %d lines, want 3", len(lines))
	}
	cases := map[string]string{
		"missing end":   lines[0] + "\n" + lines[1] + "\n",
		"missing begin": lines[1] + "\n" + lines[2] + "\n",
		"two blocks":    good + good,
		"format 2": strings.Join([]string{stampBlockBegin,
			`{"format":2,"feral":"x","entries":{}}`, stampBlockEnd}, "\n") + "\n",
		"no block":  "just a warning\n",
		"oversized": strings.Repeat("x", stampBlockMaxBytes+1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := readStampBlock(strings.NewReader(input)); err == nil {
				t.Fatalf("%s was accepted", name)
			}
		})
	}
}

func TestStampBlockReportsAndDropsRefusedKeys(t *testing.T) {
	at := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	input := `-----BEGIN FERAL ALIAS STAMPS-----
{"format":1,"feral":"test","entries":{"good":{"alias":"Good","address":"good@wire.example","time":"2020-01-02T03:04:05Z"},"bad":{"alias":"Other","address":"bad@wire.example","time":"2020-01-02T03:04:05Z"},"bogus":{"alias":"bogus","address":"not an address","time":"2020-01-02T03:04:05Z"}}}
-----END FERAL ALIAS STAMPS-----
`
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	got, readErr := readStampBlock(strings.NewReader(input))
	_ = w.Close()
	os.Stderr = old
	reported, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(got) != 1 {
		t.Fatalf("valid entries = %+v, want only good", got)
	}
	if got["good"].Time != at {
		t.Errorf("good time = %v, want %v", got["good"].Time, at)
	}
	for _, key := range []string{"bad", "bogus"} {
		if !strings.Contains(string(reported), key) {
			t.Errorf("stderr %q does not name refused key %q", reported, key)
		}
	}
}
