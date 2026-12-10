package pgp

import (
	"context"
	"errors"
	"testing"
)

// With no gpg binary on PATH, EncryptableRecipients cannot check any
// recipient against the keyring. It must report that (wrapping
// ErrUnavailable, as Sign/Encrypt/Decrypt/Verify do), not claim the
// recipient has no public key.
func TestEncryptableRecipientsUnavailableGPG(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)

	_, err := EncryptableRecipients(context.Background(), []string{"alice@example.com"})
	if err == nil {
		t.Fatal("EncryptableRecipients succeeded with no gpg on PATH")
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want it to wrap ErrUnavailable (gpg is not installed), not %q", err, "no public key")
	}
}
