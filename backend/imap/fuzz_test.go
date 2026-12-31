package imap

import (
	"errors"
	"strings"
	"testing"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/sarielhp/feral/email"
)

// FuzzIMAPMessageIDRoundTrip holds mintID and parseID to being each
// other's inverse over arbitrary folder names, validities and UIDs, and
// holds every minted ID to the filename-safe shape cache/msg relies on.
func FuzzIMAPMessageIDRoundTrip(f *testing.F) {
	folders := []string{
		"INBOX",
		"Inbox",
		"inbox",
		"Sent",
		"Projects/2026",
		"שלום",
		"imap1.fake.1.1",
		"",
		strings.Repeat("a", 200),
	}
	validities := []uint32{0, 1, 42, ^uint32(0)}
	uids := []uint32{0, 1, 999, ^uint32(0)}
	rawIDs := []string{
		"imap1.SU5CT1g.1.1",
		"imap1.SU5CT1g=.1.1",
		"imap1.SU5CT1g.01.1",
		"imap1.SU5CT1g.1.0",
		"imap2.SU5CT1g.1.1",
		"",
		"a.b.c",
		"imap1.SW5ib3g.1.1",
	}
	pairs := make([][2]uint32, 0, len(validities)*len(uids))
	for _, validity := range validities {
		for _, uid := range uids {
			pairs = append(pairs, [2]uint32{validity, uid})
		}
	}
	for _, folder := range folders {
		for _, pair := range pairs {
			for _, rawID := range rawIDs {
				f.Add(folder, pair[0], pair[1], rawID)
			}
		}
	}
	f.Fuzz(func(t *testing.T, folder string, uidValidity, uid uint32, rawID string) {
		checkMintRoundTrip(t, folder, uidValidity, uid)
		checkParseRoundTrip(t, rawID)
	})
}

// checkMintRoundTrip asserts that a minted ID is filename-safe and
// parses back to the same folder, validity and UID, and that an empty
// folder or UID 0 is refused with errInvalidID.
func checkMintRoundTrip(t *testing.T, folder string, uidValidity, uid uint32) {
	t.Helper()
	id, err := mintID(folder, uidValidity, goimap.UID(uid))
	if err != nil {
		if (folder == "" || uid == 0) && !errors.Is(err, errInvalidID) {
			t.Errorf("mintID(%q, %d, %d) error = %v, want errInvalidID", folder, uidValidity, uid, err)
		}
		return
	}
	if folder == "" || uid == 0 {
		t.Errorf("mintID(%q, %d, %d) succeeded with id %q", folder, uidValidity, uid, id)
	}
	if len(id) > maxIDLen {
		t.Errorf("mintID(%q, %d, %d) = %q: %d bytes over maxIDLen %d", folder, uidValidity, uid, id, len(id), maxIDLen)
	}
	if strings.ContainsAny(string(id), "/\\\x00:") || strings.HasPrefix(string(id), ".") {
		t.Errorf("mintID(%q, %d, %d) = %q: not filename-safe", folder, uidValidity, uid, id)
	}
	ref, parseErr := parseID(id)
	if parseErr != nil {
		t.Fatalf("parseID(%q) after mintID(%q, %d, %d) = %v", id, folder, uidValidity, uid, parseErr)
	}
	if ref.folder != canonicalFolder(folder) || ref.uidValidity != uidValidity || ref.uid != goimap.UID(uid) {
		t.Errorf("parseID(%q) = %+v, want folder %q validity %d uid %d",
			id, ref, canonicalFolder(folder), uidValidity, uid)
	}
}

// checkParseRoundTrip asserts that any ID parseID accepts is re-minted
// and re-parsed to the same ref, and that only case-variant INBOX
// spellings change the text.
func checkParseRoundTrip(t *testing.T, rawID string) {
	t.Helper()
	ref, err := parseID(email.ID(rawID))
	if err != nil {
		return
	}
	id2, err2 := mintID(ref.folder, ref.uidValidity, ref.uid)
	if err2 != nil {
		t.Fatalf("mintID(%+v) after parsing %q = %v", ref, rawID, err2)
	}
	ref2, parseErr := parseID(id2)
	if parseErr != nil {
		t.Fatalf("parseID(%q) after re-mint of %q = %v", id2, rawID, parseErr)
	}
	if ref2 != ref {
		t.Errorf("re-mint of %q gave %+v, want %+v", rawID, ref2, ref)
	}
	if ref.folder != inboxName && id2 != email.ID(rawID) {
		t.Errorf("re-mint of %q = %q, want the same text", rawID, id2)
	}
}

// FuzzIMAPLinkHeaderParse feeds arbitrary header bytes to parsed and
// checks only that it never panics.
func FuzzIMAPLinkHeaderParse(f *testing.F) {
	seeds := [][]byte{
		[]byte("Message-ID: <one@example.com>\r\nReferences: <a@example.com> <b@example.com>\r\nIn-Reply-To: <a@example.com>\r\n\r\nbody"),
		[]byte("Message-ID: <one@example.com>\r\nReferences: <a@example.com>\r\nIn-Reply-To: <a@example.com>"),
		[]byte("Message-ID: <folded@example.com>\r\n\t<continued@example.com>\r\nReferences: <a@example.com>\r\n\t<b@example.com>\r\n\r\n"),
		[]byte("not a header\r\nMessage-ID: <malformed@example.com>\r\n\r\n"),
		[]byte(": value\r\nMessage-ID: <empty-name@example.com>\r\n\r\n"),
		[]byte("Subject: " + strings.Repeat("long", 4096) + "\r\nMessage-ID: <long@example.com>\r\n\r\n"),
		{0x00, 0xff, 0xfe, ':', '\r', '\n', 0x80, 0x01},
		[]byte(""),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		var hdr linkHeaders
		parsed(data, &hdr)
	})
}
