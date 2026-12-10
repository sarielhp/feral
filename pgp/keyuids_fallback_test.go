package pgp

import (
	"context"
	"testing"

	"github.com/sarielhp/feral/email"
)

// A good, fully-trusted signature is only "valid" for the From address
// when a UID with full/ultimate validity on that key carries it
// (signedBy with requireValidUID). When the --list-keys lookup that
// loads those UIDs fails, the verdict must not fall back to the
// unvalidated GOODSIG UserID and promote the message to VERIFIED:
// the lookup failure is not the synthetic-transcript case UIDsLoaded
// distinguishes.
func TestSignedByNoFallbackWhenUIDLookupFails(t *testing.T) {
	fakeGPG(t, `
for a in "$@"; do
  if [ "$a" = "--verify" ]; then
    printf '%s\n' '[GNUPG:] NEWSIG' '[GNUPG:] GOODSIG 0123456789ABCDEF Alice <alice@example.com>' '[GNUPG:] VALIDSIG AAAA0123456789ABCDEF0123456789ABCDEF 2026-10-12 1 0 4 0 1 8 00 AAAA0123456789ABCDEF0123456789ABCDEF' '[GNUPG:] TRUST_FULLY 0 pgp' >&3
    exit 0
  fi
done
printf '%s\n' 'gpg: key listing failed' >&2
exit 1`)

	raw := []byte("From: Alice <alice@example.com>\r\n" +
		"Content-Type: text/plain\r\n\r\n" +
		"-----BEGIN PGP SIGNED MESSAGE-----\r\nHash: SHA256\r\n\r\nhello\r\n" +
		"-----BEGIN PGP SIGNATURE-----\r\n\r\nabcd\r\n-----END PGP SIGNATURE-----\r\n")

	result := Process(context.Background(), raw, Options{Verify: true})
	if result.Status == nil {
		t.Fatal("status = nil, want a verdict for the signed message")
	}
	if result.Status.ValidSig || result.Status.Verdict == email.VerdictValid {
		t.Fatalf("status = %+v: a failed UID lookup was treated as a sender match and promoted the signature to valid", result.Status)
	}
}
