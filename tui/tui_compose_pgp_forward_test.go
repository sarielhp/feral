package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pgpSecret = "the secret plan"

// encryptedToSelf is a message encrypted to the compose tests' sender.
func encryptedToSelf(t *testing.T) []byte {
	t.Helper()
	m, _, _ := setupTestComposeModel(t, false)
	m.compose = &composeState{From: "user@personal.com", To: "user@personal.com", Subject: "s", Body: pgpSecret, Encrypt: true}
	raw, err := m.buildDraftRFC822()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// forwardAndCloseEditor prepares a forward of raw and closes the editor on
// it, which saves and uploads the draft before any key is pressed.
func forwardAndCloseEditor(t *testing.T, m *tuiModel, raw []byte) {
	t.Helper()
	prepared, err := m.prepareForward(processedForForward(raw), m.client)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prepared.body, pgpSecret) {
		t.Fatalf("the forward does not carry the text: %q", prepared.body)
	}
	path := filepath.Join(t.TempDir(), "body")
	if err := os.WriteFile(path, []byte(prepared.body), 0o600); err != nil {
		t.Fatal(err)
	}
	_, cmd := m.handleComposeEditorFinished(composeEditorFinishedMsg{path: path, initialState: prepared.state})
	drain(t, m, cmd)
}

// A forward of an encrypted message puts no plaintext in either draft copy.
func TestForwardOfAnEncryptedMessageStaysEncrypted(t *testing.T) {
	tuiGpgKeyring(t)
	raw := encryptedToSelf(t)
	m, mock := composeWithTrash(t)
	m.compose = nil
	forwardAndCloseEditor(t, m, raw)

	if len(mock.UploadedEmails) != 1 || bytes.Contains(mock.UploadedEmails[0].RawBytes, []byte(pgpSecret)) {
		t.Fatalf("%d upload(s); want one, without the plaintext", len(mock.UploadedEmails))
	}
	local, err := os.ReadFile(m.compose.DraftPath)
	if err != nil || bytes.Contains(local, []byte(pgpSecret)) {
		t.Errorf("the local draft (err %v) holds the plaintext", err)
	}
	if !strings.Contains(m.saveStatus, "forward will be too") {
		t.Errorf("status = %q does not say the forward is encrypted", m.saveStatus)
	}
}

// Sent from an address with no key, the draft cannot be encrypted: nothing is
// uploaded, and the status says it was not saved.
func TestForwardOfAnEncryptedMessageWithoutASenderKeyUploadsNothing(t *testing.T) {
	tuiGpgKeyring(t)
	raw := encryptedToSelf(t)
	m, mock := composeWithTrash(t)
	m.compose = nil
	prepared, err := m.prepareForward(processedForForward(raw), m.client)
	if err != nil {
		t.Fatal(err)
	}
	m.compose = prepared.state
	m.compose.Body, m.compose.From = prepared.body, "nobody@nokey.example"
	drain(t, m, m.saveAndSyncDraftCmd())
	if len(mock.UploadedEmails) != 0 || !strings.Contains(m.saveStatus, "not saved") {
		t.Errorf("uploads = %d, status = %q; want none and a notice", len(mock.UploadedEmails), m.saveStatus)
	}
	if m.saveDraftAndLeave(false); m.compose == nil || !m.showError {
		t.Error("leaving threw the unsaved text away")
	}
}

// A draft that cannot be decrypted is refused and left as it was, not opened
// as an empty message whose first save would replace it.
func TestResumeOfAnUndecryptableDraftLeavesItAlone(t *testing.T) {
	tuiGpgKeyring(t)
	raw := encryptedToSelf(t)
	path := filepath.Join(t.TempDir(), "draft.eml")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GNUPGHOME", t.TempDir()) // the key is not here
	m, mock := composeWithTrash(t)
	m.compose = nil
	cmd := m.resumeDraftCmd(path)
	if m.compose != nil {
		t.Fatalf("a session opened with body %q", m.compose.Body)
	}
	msg, ok := cmd().(composeEditorFinishedMsg)
	if !ok || msg.err == nil || !strings.Contains(msg.err.Error(), "cannot decrypt") {
		t.Errorf("message = %+v, want why it did not open", msg)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, raw) || len(mock.UploadedEmails) != 0 {
		t.Error("the draft was changed")
	}
}

// The same draft with its key opens, and stays encrypted.
func TestResumeOfAnEncryptedDraftStaysEncrypted(t *testing.T) {
	tuiGpgKeyring(t)
	path := filepath.Join(t.TempDir(), "draft.eml")
	if err := os.WriteFile(path, encryptedToSelf(t), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _ := composeWithTrash(t)
	m.compose = nil
	m.resumeDraftCmd(path)
	if m.compose == nil || !m.compose.Encrypt || strings.TrimSpace(m.compose.Body) != pgpSecret {
		t.Errorf("session = %+v, want the text, encrypted", m.compose)
	}
}
