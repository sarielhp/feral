package tui

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"net/mail"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/pgp"

	tea "github.com/charmbracelet/bubbletea"
)

// forwardCmd opens the compose editor on a forward of the message: its text
// under a separator that carries its identifying headers, and its
// attachments re-attached. A bounce used to send the original on as-is,
// which no receiving server trusts any more; the forward re-wraps it, so
// what goes out is a new message from the forwarder carrying the original.
func (m *tuiModel) forwardCmd(targetID email.ID) tea.Cmd {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg == nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("configuration unavailable")}
		}
	}

	// Through the accessor, as with reply: forwarding a message that was
	// never downloaded fetches it first.
	origClient, err := m.targetClient(m.planAction([]email.ID{targetID}, m.currentF), targetID)
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("could not find the account of the message being forwarded: %w", err)}
		}
	}
	return m.fetchOriginal(targetID, func() (func() tea.Cmd, error) {
		data, err := origClient.GetRawMessage(targetID)
		if err != nil {
			return nil, fmt.Errorf("could not retrieve the message being forwarded: %w", err)
		}
		// Here, not when the editor opens: gpg may wait for a passphrase.
		processed := pgp.Process(context.Background(), data, pgp.Options{Verify: true, Decrypt: true})
		return func() tea.Cmd { return m.openForward(processed, origClient) }, nil
	})
}

// openForward opens the editor on a forward of a message.
func (m *tuiModel) openForward(processed pgp.Result, origClient mailclient.MailClient) tea.Cmd {
	prepared, err := m.prepareForward(processed, origClient)
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: err}
		}
	}

	tempPath, templateContent, err := m.createForwardBodyTemplate(prepared.state.AccountName, prepared.orig, prepared.body)
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("failed to create forward body template: %w", err)}
		}
	}
	prepared.state.InitialTemplate = templateContent

	return m.openEditorCmd(tempPath, prepared.state, false)
}

// forwardPrepared is a message ready to be forwarded: the compose session to
// open, and the original message and its text, from which the body template
// is built.
type forwardPrepared struct {
	state *composeState
	orig  *mail.Message
	body  string
}

// prepareForward turns a message into a forward. The PGP layer has run first, as in the detail view, so an encrypted message forwards the
// plaintext it decrypts to and a signed one the part its signature covers:
// the forward carries what the reader saw, not the envelope around it. The
// original's attachments are re-attached and its subject marked as forwarded.
func (m *tuiModel) prepareForward(processed pgp.Result, origClient mailclient.MailClient) (*forwardPrepared, error) {
	orig, err := mail.ReadMessage(bytes.NewReader(processed.Raw))
	if err != nil {
		return nil, fmt.Errorf("failed to parse email: %w", err)
	}

	body := processed.Body
	if body == "" {
		body, _ = email.ExtractPlainBodyText(orig)
	}

	_, activeIdx := m.resolveActiveAccount()
	// A forward sends as the send-as address the original was sent to,
	// as a reply does.
	clientIdx, _ := m.clientAccountIndex(origClient)
	activeAcc, activeIdx, fromHeader := m.fromForHeaders(orig.Header, activeIdx, clientIdx)
	client, err := m.sendingClient(activeAcc)
	if err != nil {
		return nil, err
	}
	atts, _ := email.ExtractAttachments(processed.Raw)
	if atts == nil {
		atts = []email.Attachment{}
	}

	dec := new(mime.WordDecoder)
	state := &composeState{
		client:       client,
		AccountIndex: activeIdx,
		AccountName:  activeAcc.Name,
		From:         fromHeader,
		Subject:      email.FormatForwardSubject(email.DecDecode(dec, orig.Header.Get("Subject"))),
		Attachments:  atts,
		IsForward:    true,
		// What came encrypted goes on encrypted unless the user says otherwise:
		// the draft is uploaded when the editor closes, before any key is
		// pressed, and it holds the text that was decrypted.
		Encrypt: processed.Status != nil && processed.Status.Decrypted,
	}
	return &forwardPrepared{state: state, orig: orig, body: body}, nil
}
