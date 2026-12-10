package runner

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/show"
)

var errShowWriteFailure = errors.New("bughunt: output write failed")

type showFailingWriter struct{}

func (showFailingWriter) Write([]byte) (int, error) { return 0, errShowWriteFailure }

// The message was retrieved from the server, so it exists on that client;
// a failure to render it (here the output writer fails) is a real
// failure, not "no message with ID". showByMessageID used to collapse
// both into false, and showRefFromClients then reported the message as
// absent.
func TestShowRefFromClientsReportsRenderFailure(t *testing.T) {
	client := refTestClient(t, nil, map[email.ID][]byte{"server-only-id": []byte(refTestRaw)})

	err := showRefFromClients(show.Options{Raw: true}, showFailingWriter{}, []mailclient.MailClient{client}, "server-only-id")
	if err == nil {
		t.Fatal("want the render/write failure, got nil")
	}
	if !errors.Is(err, errShowWriteFailure) {
		t.Fatalf("err = %v, want it to wrap the output write failure %v", err, errShowWriteFailure)
	}
}
