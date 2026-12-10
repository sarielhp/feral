package mailclient

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/email"
)

// FailOn makes one named method fail while the rest keep working: "Keys are
// Go method names" (mock.go). Every error-returning method of the mock
// resolves its own name through failure(method) -- including the composite
// batch getters -- except GetMessageSummary, which goes straight to
// GetRawMessage. A test that names GetMessageSummary therefore gets a
// successful summary and a nil error: the configured failure is swallowed.
func TestMockSummaryFailOn(t *testing.T) {
	sentinel := errors.New("summary refused")
	m := &MockMailClient{
		RawMessages: map[email.ID][]byte{
			"m1": []byte("From: a@example.com\r\nSubject: first\r\nDate: Tue, 02 Sep 2025 10:04:05 +0000\r\n\r\nbody\r\n"),
		},
		FailOn: map[string]error{"GetMessageSummary": sentinel},
	}

	summary, err := m.GetMessageSummary("m1")
	if !errors.Is(err, sentinel) {
		t.Fatalf("GetMessageSummary error = %v (summary %+v), want %v: FailOn must make the named method fail", err, summary, sentinel)
	}
}
