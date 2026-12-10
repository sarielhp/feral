package imap

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/sarielhp/feral/email"
)

// errNotFound reports that the server no longer holds the message an ID
// names: the UID is gone, the folder is gone, or the folder's UIDVALIDITY
// has changed since the ID was minted. It wraps os.ErrNotExist so callers
// used to the cache's miss spelling recognise it too.
var errNotFound = fmt.Errorf("imap message not found: %w", os.ErrNotExist)

// errInvalidID reports an ID this backend did not mint (or one mangled in
// transit): it can never resolve, and guessing is worse than failing.
var errInvalidID = errors.New("malformed imap message ID")

// idPrefix versions the encoding. A future scheme mints a new prefix;
// parseID refuses every prefix but this one, so an old cache fails loudly
// instead of resolving under the wrong reading.
const idPrefix = "imap1"

// maxIDLen bounds a minted ID. cache/msg stores a body as "<id>.eml" in
// a date directory, so the ID is a single filename component and must
// stay comfortably under the 255-byte NAME_MAX. A folder name long
// enough to break this is refused when the ID would be minted rather
// than minting an ID no listing could ever read back.
const maxIDLen = 240

// messageRef is a decoded email.ID: everything needed to fetch the
// message from the server without a folder argument, which is what the
// MessageAccessor contract requires.
type messageRef struct {
	folder      string
	uidValidity uint32
	uid         goimap.UID
}

// canonicalFolder spells the one folder every server has the way RFC 3501
// requires it: INBOX is case-insensitive, so "Inbox" and "INBOX" name one
// mailbox and must mint (and parse to) one ID for one message.
func canonicalFolder(folder string) string {
	if strings.EqualFold(folder, inboxName) {
		return inboxName
	}
	return folder
}

// mintID encodes folder, UIDVALIDITY and UID as one email.ID of the form
//
//	imap1.<folder>.<uidvalidity>.<uid>
//
// where <folder> is the folder name's UTF-8 bytes in unpadded URL-safe
// base64. That alphabet (A-Z a-z 0-9 - _) never emits '.', so the ID
// splits into exactly four fields for any folder name at all: Hebrew,
// spaces, slashes, dots, the server's own hierarchy delimiter, even a
// folder literally named "imap1.fake.1.1". It also contains no path
// separator, no ':' or other filename-hostile byte and no leading dot,
// so it is safe verbatim as the "<id>.eml" filename cache/msg writes --
// an ID with a '/' in it would be a path traversal there, not a name.
func mintID(folder string, uidValidity uint32, uid goimap.UID) (email.ID, error) {
	folder = canonicalFolder(folder)
	if folder == "" {
		return "", fmt.Errorf("%w: empty folder", errInvalidID)
	}
	if uid == 0 {
		return "", fmt.Errorf("%w: UID 0 does not name a message", errInvalidID)
	}
	encoded := base64.RawURLEncoding.EncodeToString([]byte(folder))
	id := fmt.Sprintf("%s.%s.%d.%d", idPrefix, encoded, uidValidity, uint32(uid))
	if len(id) > maxIDLen {
		return "", fmt.Errorf("%w: folder %q makes an ID of %d bytes, over the %d-byte limit a cache filename allows",
			errInvalidID, folder, len(id), maxIDLen)
	}
	return email.ID(id), nil
}

// parseID is mintID's inverse. It is strict about canonical forms --
// unpadded base64 that re-encodes to itself, decimal numbers with no
// sign or leading zeros, a non-zero UID -- because each leniency would
// let two different strings name the same message and split the cache.
func parseID(id email.ID) (messageRef, error) {
	parts := strings.Split(string(id), ".")
	if len(parts) != 4 || parts[0] != idPrefix {
		return messageRef{}, fmt.Errorf("%w: %q", errInvalidID, id)
	}
	folderBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(folderBytes) == 0 || base64.RawURLEncoding.EncodeToString(folderBytes) != parts[1] {
		return messageRef{}, fmt.Errorf("%w: %q", errInvalidID, id)
	}
	validity, err := parseDecimal(parts[2])
	if err != nil {
		return messageRef{}, fmt.Errorf("%w: %q", errInvalidID, id)
	}
	uid, err := parseDecimal(parts[3])
	if err != nil || uid == 0 {
		return messageRef{}, fmt.Errorf("%w: %q", errInvalidID, id)
	}
	return messageRef{folder: canonicalFolder(string(folderBytes)), uidValidity: validity, uid: goimap.UID(uid)}, nil
}

func parseDecimal(s string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || strconv.FormatUint(uint64(n), 10) != s {
		return 0, fmt.Errorf("not a canonical decimal number: %q", s)
	}
	return uint32(n), nil
}
