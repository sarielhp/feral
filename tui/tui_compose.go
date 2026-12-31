package tui

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"mime"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/draft"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/pgp"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
)

// ComposeOptions configures direct launch into compose mode.
type ComposeOptions struct {
	To      []string
	Cc      []string
	Bcc     []string
	Subject string
	Body    string
	// Quote is the quoted original of a reply. It goes under Body and the
	// signature, so the signature closes what the user wrote rather than
	// following the quote.
	Quote       string
	Attachments []email.Attachment
	InReplyTo   string
	References  string
	OriginalID  email.ID
	// DraftPath resumes a locally saved draft: the review screen opens on its
	// contents and later saves overwrite the same file.
	DraftPath string
	// From is the From header to open with, when the caller chose one (a
	// reply's --from or send-as), instead of the account's primary.
	From string
}

type composeField int

const (
	fieldNone composeField = iota
	fieldTo
	fieldCc
	fieldBcc
	fieldSubject
)

type composeState struct {
	// client is the sending account's, fixed when the session opens and
	// changed only with AccountName. It is not m.client: that one belongs to
	// the folder on screen, and switching it from compose left the list
	// showing one account while its keys acted on another.
	client     mailclient.MailClient
	OriginalID email.ID
	// OriginalCache is the cache of the account the replied-to message
	// belongs to, where its replied flag is recorded once the reply is
	// sent. It is not the sending account's: the From account can be
	// changed in compose, and F3 can switch accounts while a send is in
	// flight, and both used to file the flag under the wrong account.
	OriginalCache cachedir.Account
	IsGroupReply  bool
	// IsForward marks a session opened by forwarding: its template is the
	// message itself, so an untouched one is a finished forward rather than
	// a cancelled compose.
	IsForward       bool
	AccountIndex    int
	AccountName     string
	From            string
	To              string
	Cc              string
	Bcc             string
	Subject         string
	InReplyTo       string
	References      string
	Body            string
	InitialTemplate string
	Attachments     []email.Attachment
	DraftPath       string
	draftRevision   draft.Revision
	// MessageID is fixed for the session so every draft copy and the sent
	// message carry the same one.
	MessageID string
	// sending is set while a send is in flight; quitAfterSend asks the
	// program to exit once it reports.
	sending       bool
	sendStart     time.Time
	sendEscNoted  bool // Esc was pressed during the send: say it cannot be cancelled
	quitAfterSend bool
	// suggestingSubject is set while the model is writing a subject in the
	// background; nothing waits for it. SubjectGenerated marks a subject
	// feral wrote, which the model's line may replace and the confirmation
	// labels.
	suggestingSubject bool
	SubjectGenerated  bool
	// subjectRequest numbers the model requests, and subjectAsked is the
	// draft the last one was made from: an answer to an older request, or
	// about a draft since rewritten, is not this message's subject.
	subjectRequest int
	subjectAsked   string
	// subjectGuessed marks a generated subject that was guessed from the
	// draft (email.GuessSubject) rather than written by the model.
	subjectGuessed bool
	// draftingReply is set while Ctrl+R's model request is in flight:
	// keys are swallowed meanwhile except Esc, which cancels it.
	draftingReply bool
	AttCursor     int
	Vp            viewport.Model
	FieldEditing  composeField
	FieldInput    string
	// FieldCursor is the cursor in FieldInput (from its end) and the last cut.
	FieldCursor     lineCursor
	DiscardConfirm  bool
	WarnEmptySend   bool
	WarnEmptyReason string
	// SendConfirm asks before a clicked Send goes out; the y key needs no
	// question, a stray click does.
	SendConfirm       bool
	IsReEdit          bool
	SuggestCandidates []string
	SuggestIndex      int
	SuggestQuery      string
	// Sign and Encrypt are the session's PGP choices, toggled with p and P.
	Sign    bool
	Encrypt bool
	// PgpKeyID names the signing key for this session; empty falls back to the
	// account's key and then to gpg's default.
	PgpKeyID string
}

type composeEditorFinishedMsg struct {
	err          error
	path         string
	initialState *composeState
	isReEdit     bool
}

// sendTickMsg re-renders the sending dialog once a second, so its elapsed
// time shows the send is working and not stuck.
type sendTickMsg struct{ session string }

type emailSentMsg struct {
	err      error
	targetID email.ID
	// repliedCache is where targetID's replied flag goes.
	repliedCache cachedir.Account
	session      string
}

// composeClient is the client the open session sends and saves drafts through.
func (m *tuiModel) composeClient() mailclient.MailClient {
	if m.compose != nil && m.compose.client != nil {
		return m.compose.client
	}
	return m.client
}

// sendingClient resolves the client of the account a session is about to send
// from. An account that cannot be opened is an error: falling back to the
// active one sent the message from an account its From did not name.
func (m *tuiModel) sendingClient(acc cfg_acc.AccountConfig) (mailclient.MailClient, error) {
	if _, idx := m.resolveActiveAccount(); acc.Name == "" || m.isAccountAt(idx, acc.Name) {
		return m.client, nil
	}
	client, err := m.clientForAccountName(m.client, acc.Name)
	if err != nil {
		return nil, fmt.Errorf("cannot send from %s: %w", acc.Name, err)
	}
	return client, nil
}

// isAccountAt reports whether the account at idx is the one named name.
func (m *tuiModel) isAccountAt(idx int, name string) bool {
	accounts := m.getAccounts()
	return idx >= 0 && idx < len(accounts) && strings.EqualFold(accounts[idx].Name, name)
}

// messageIDForCompose is the Message-ID a session keeps for every copy.
func messageIDForCompose(c *composeState) string {
	return email.MessageIDForSender(c.From)
}

// composeCmd opens the editor on a new message, with the recipient the
// caller named already in To — blank for a plain compose.
func (m *tuiModel) composeCmd(to string) tea.Cmd {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}

	activeAcc, activeIdx := m.resolveActiveAccount()
	fromHeader := formatFromHeader(activeAcc, cfg)

	initialState := &composeState{
		AccountIndex: activeIdx,
		AccountName:  activeAcc.Name,
		From:         fromHeader,
		To:           to,
		Cc:           "",
		Bcc:          "",
		Subject:      "",
		Attachments:  []email.Attachment{},
	}

	tempPath, templateContent, err := m.createComposeBodyTemplate(activeAcc.Name)
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("failed to create compose body template: %w", err)}
		}
	}
	initialState.InitialTemplate = templateContent

	return m.openEditorCmd(tempPath, initialState, false)
}

// replyMode is the reply a key asks for: to the sender (r), to everyone (g),
// or to the mailing list the message came through (G).
type replyMode int

const (
	replyToSender replyMode = iota
	replyToAll
	replyToList
)

// replyModeForKey is the reply mode of a reply key.
func replyModeForKey(key string) replyMode {
	switch key {
	case "g":
		return replyToAll
	case "G":
		return replyToList
	default:
		return replyToSender
	}
}

// replyAddressing is the To and Cc of a reply in mode. A list reply goes to
// the list's List-Post address alone, and is refused -- never sent to the
// sender instead -- when the message names no list address or the list takes
// no posts (email.ListReplyAddress).
func replyAddressing(origMsg *mail.Message, authored bool, mode replyMode, own map[string]bool) (string, []string, error) {
	if mode != replyToList {
		to, cc := email.ReplyRecipients(origMsg, own, mode == replyToAll, authored)
		return to, cc, nil
	}
	to, err := email.ListReplyAddress(origMsg.Header)
	if err != nil {
		return "", nil, fmt.Errorf("reply to the list: %w", err)
	}
	return to, nil, nil
}

func (m *tuiModel) replyCmd(targetID email.ID, mode replyMode) tea.Cmd {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg == nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("configuration unavailable")}
		}
	}

	// The message's own account: in the unified inbox the active client is
	// not the one that holds another account's message, and fetching through
	// it failed the reply.
	origClient, err := m.targetClient(m.planAction([]email.ID{targetID}, m.currentF), targetID)
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("could not find the account of the message being replied to: %w", err)}
		}
	}
	// A reply to the user's own mail -- a message read from a Sent folder --
	// goes to the people it was sent to, not back to the user.
	authored := m.isAuthoredMessage(targetID)
	// Through the accessor: replying to a message that was never downloaded
	// used to fail outright.
	return m.fetchOriginal(targetID, func() (func() tea.Cmd, error) {
		data, err := origClient.GetRawMessage(targetID)
		if err != nil {
			return nil, fmt.Errorf("could not retrieve the message being replied to: %w", err)
		}
		return func() tea.Cmd { return m.openReply(targetID, mode, data, authored, origClient, cfg) }, nil
	})
}

// openReply opens the editor on a reply to the message data holds.
func (m *tuiModel) openReply(targetID email.ID, mode replyMode, data []byte, authored bool, origClient mailclient.MailClient, cfg *cfg_g.Config) tea.Cmd {
	origMsg, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("failed to parse email: %w", err)}
		}
	}

	_, activeIdx := m.resolveActiveAccount()
	// A reply goes out as the send-as address the original was sent to,
	// when the sending account (or the original's) has one for it.
	activeAcc, activeIdx, fromHeader := m.sendAsReplyFrom(origMsg.Header, activeIdx, origClient)

	client, err := m.sendingClient(activeAcc)
	if err != nil {
		return func() tea.Msg { return composeEditorFinishedMsg{err: err} }
	}

	// A group reply leaves out every address the user owns -- my_emails and
	// every account's -- not only this account's, so no copy comes back.
	own := cfg.OwnAddresses()
	maps.Copy(own, email.OwnSet(cfg.Username, activeAcc.GetSendAddress()))
	toAddress, ccAddresses, err := replyAddressing(origMsg, authored, mode, own)
	if err != nil {
		return func() tea.Msg { return errMsg{err: err} }
	}

	dec := new(mime.WordDecoder)
	subject := origMsg.Header.Get("Subject")
	subjDec := email.DecDecode(dec, subject)
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(subjDec)), "re:") {
		subjDec = "Re: " + subjDec
	}

	msgID := origMsg.Header.Get("Message-ID")
	origRefs := origMsg.Header.Get("References")
	inReplyTo := strings.TrimSpace(msgID)
	references := ""
	if origRefs != "" {
		references = strings.TrimSpace(origRefs) + " " + inReplyTo
	} else {
		references = inReplyTo
	}

	initialState := &composeState{
		client:        client,
		OriginalID:    targetID,
		OriginalCache: accountCacheOf(origClient),
		IsGroupReply:  mode == replyToAll,
		AccountIndex:  activeIdx,
		AccountName:   activeAcc.Name,
		From:          fromHeader,
		To:            toAddress,
		Cc:            strings.Join(ccAddresses, ", "),
		Bcc:           "",
		Subject:       subjDec,
		InReplyTo:     inReplyTo,
		References:    references,
		Attachments:   []email.Attachment{},
	}

	tempPath, templateContent, err := m.createReplyBodyTemplate(activeAcc.Name, origMsg)
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("failed to create reply body template: %w", err)}
		}
	}
	initialState.InitialTemplate = templateContent

	return m.openEditorCmd(tempPath, initialState, false)
}

// isAuthoredMessage reports whether id names a message read from a folder the
// account's owner wrote -- Sent or Drafts. The rows carry that from the loader,
// so a reply addresses the original recipient rather than the user's own
// address.
func (m *tuiModel) isAuthoredMessage(id email.ID) bool {
	for _, em := range m.emails {
		if em.ID == id {
			return em.IsAuthored
		}
	}
	for _, em := range m.rawEmails {
		if em.ID == id {
			return em.IsAuthored
		}
	}
	return false
}

func (m *tuiModel) initStandaloneComposeCmd() tea.Cmd {
	m.lastTime = time.Now()
	if m.composeOpts.DraftPath != "" {
		return m.resumeDraftCmd(m.composeOpts.DraftPath)
	}
	activeAcc, activeIdx := m.resolveActiveAccount()
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	fromHeader := m.standaloneFrom(activeAcc, cfg)

	initialState := &composeState{
		OriginalID:   m.composeOpts.OriginalID,
		AccountIndex: activeIdx,
		AccountName:  activeAcc.Name,
		From:         fromHeader,
		To:           strings.Join(m.composeOpts.To, ", "),
		Cc:           strings.Join(m.composeOpts.Cc, ", "),
		Bcc:          strings.Join(m.composeOpts.Bcc, ", "),
		Subject:      m.composeOpts.Subject,
		InReplyTo:    m.composeOpts.InReplyTo,
		References:   m.composeOpts.References,
		Attachments:  m.composeOpts.Attachments,
	}
	if initialState.Attachments == nil {
		initialState.Attachments = []email.Attachment{}
	}

	tempPath, templateContent, err := m.createComposeBodyTemplateWithContent(activeAcc.Name, m.composeOpts.Body, m.composeOpts.Quote)
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("failed to create compose body template: %w", err)}
		}
	}
	initialState.InitialTemplate = templateContent

	return m.openEditorCmd(tempPath, initialState, false)
}

// resumeDraftCmd opens the review screen on a saved draft instead of the
// editor: the text is already written, and 'e' edits it. The draft file
// stays the session's local copy, so saves overwrite it rather than adding
// a second draft.
func (m *tuiModel) resumeDraftCmd(path string) tea.Cmd {
	raw, err := os.ReadFile(path)
	if err != nil {
		return func() tea.Msg { return composeEditorFinishedMsg{err: fmt.Errorf("cannot read draft: %w", err)} }
	}
	// An encrypted session's draft is encrypted to its own sender, so it has to
	// be decrypted before it can be read back. Process leaves a draft that was
	// never protected alone, so this is a no-op for an ordinary one.
	processed := pgp.Process(context.Background(), raw, pgp.Options{Decrypt: true, Verify: true})
	// One that could not be decrypted -- a cancelled passphrase, a smartcard
	// not plugged in -- must not open: Raw is then the ciphertext, which reads
	// as an empty message, and the next save would put that over the draft.
	if st := processed.Status; st != nil && st.Encrypted && !st.Decrypted {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("cannot decrypt draft %s, which is left as it was: %s", path, st.Error)}
		}
	}
	cm, err := email.ParseRFC822ToCompose(processed.Raw)
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("cannot parse draft %s: %w", path, err)}
		}
	}
	activeAcc, activeIdx := m.resolveActiveAccount()
	if idx, ok := m.accountForSender(cm.From); ok {
		activeAcc, activeIdx = m.getAccounts()[idx], idx
	}
	client, err := m.sendingClient(activeAcc)
	if err != nil {
		return func() tea.Msg {
			return composeEditorFinishedMsg{err: fmt.Errorf("draft %s is left as it was: %w", path, err)}
		}
	}
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	state := &composeState{
		client:        client,
		AccountIndex:  activeIdx,
		AccountName:   activeAcc.Name,
		From:          resumedDraftFrom(cm.From, activeAcc, cfg),
		To:            cm.To,
		Cc:            cm.Cc,
		Bcc:           cm.Bcc,
		Subject:       cm.Subject,
		InReplyTo:     cm.InReplyTo,
		References:    cm.References,
		Body:          cm.Body,
		Attachments:   cm.Attachments,
		DraftPath:     path,
		draftRevision: draft.Version(raw),
		MessageID:     cm.MessageID,
		// The draft's own form is the record of what the session was doing: a
		// draft that came back encrypted was written by an encrypted session.
		// A signed-only session leaves no such mark -- its draft is in the
		// clear -- so p has to be pressed again after a resume.
		Encrypt: processed.Status != nil && (processed.Status.Encrypted || processed.Status.Decrypted),
	}
	if state.Attachments == nil {
		state.Attachments = []email.Attachment{}
	}
	state.Vp = viewport.New(max(20, m.width-6), max(5, m.height-14))
	state.Vp.SetContent(state.Body)
	m.compose = state
	m.endDetailFilter()
	m.mode = modeCompose
	return m.requestSync(m.composeSession(), syncRequest{kind: syncAdopt, client: m.composeClient()})
}

// accountForSender finds the configured account whose address is in from,
// so a resumed draft is sent from the account it was written from. A
// send-as address names its account as the primary and the
// login username do.
func (m *tuiModel) accountForSender(from string) (int, bool) {
	addr, err := email.ParseAddress(from)
	if err != nil {
		return 0, false
	}
	for i, acc := range m.getAccounts() {
		candidates := append(acc.FromAddresses(), acc.Username)
		for _, cand := range candidates {
			if strings.EqualFold(cand, addr.Address) {
				return i, true
			}
		}
	}
	return 0, false
}

func (m *tuiModel) openEditorCmd(tempPath string, state *composeState, isReEdit bool) tea.Cmd {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}

	m.forgetOriginal() // one editor at a time
	editor, args := cfg_g.EditorCommand(cfg, tempPath)
	c := exec.Command(editor, args...)
	return runProgram(c, func(err error) tea.Msg {
		return composeEditorFinishedMsg{
			err:          err,
			path:         tempPath,
			initialState: state,
			isReEdit:     isReEdit,
		}
	})
}

func (m *tuiModel) reEditBodyCmd() tea.Cmd {
	if m.compose == nil {
		return nil
	}
	tempDir, err := app.GetTempDir()
	if err != nil {
		m.err = err
		m.showError = true
		return nil
	}
	tempPath := filepath.Join(tempDir, fmt.Sprintf("edit_body_%d.txt", time.Now().UnixNano()))
	if err := os.WriteFile(tempPath, []byte(m.compose.Body), 0600); err != nil {
		m.err = err
		m.showError = true
		return nil
	}

	return m.openEditorCmd(tempPath, m.compose, true)
}

// leaveAfterEditorFailure ends a standalone compose whose editor failed,
// saying why and where any earlier copy of the draft is.
func (m *tuiModel) leaveAfterEditorFailure(_ composeEditorFinishedMsg) (tea.Model, tea.Cmd) {
	if !m.standaloneCompose {
		return m, nil
	}
	m.saveStatus = m.err.Error()
	if m.compose != nil && m.compose.DraftPath != "" {
		m.saveStatus = joinStatus(m.saveStatus, "draft kept at "+m.compose.DraftPath)
	}
	return m, m.quitNow()
}

func (m *tuiModel) handleComposeEditorFinished(msg composeEditorFinishedMsg) (tea.Model, tea.Cmd) {
	defer os.Remove(msg.path)

	if msg.err != nil {
		m.err = fmt.Errorf("editor session failed: %w", msg.err)
		m.showError = true
		return m.leaveAfterEditorFailure(msg)
	}

	bodyBytes, err := os.ReadFile(msg.path)
	if err != nil {
		m.err = fmt.Errorf("failed to read edited body: %w", err)
		m.showError = true
		return m.leaveAfterEditorFailure(msg)
	}

	// An editor that exits leaving an empty file -- killed, crashed, or quit
	// before its first save -- must not be taken as "the message is empty":
	// that is how a draft was once saved with no body. Keep what there was.
	if msg.isReEdit && m.compose != nil && strings.TrimSpace(string(bodyBytes)) == "" && strings.TrimSpace(m.compose.Body) != "" {
		m.saveStatus = "Editor returned an empty file; body kept."
		return m, nil
	}

	if !msg.isReEdit && msg.initialState != nil {
		editedText := strings.TrimSpace(string(bodyBytes))
		origText := strings.TrimSpace(msg.initialState.InitialTemplate)
		// An untouched or emptied template cancels, unless the command line
		// supplied a subject or attachments: those are a message worth keeping,
		// and the review screen warns before an empty body is sent.
		fromFlags := m.standaloneCompose && (m.composeOpts.Subject != "" || len(m.composeOpts.Attachments) > 0)
		// A forward's template is the message itself -- the original's text
		// with its attachments -- so an untouched template is a finished
		// forward, not a cancelled compose.
		if (editedText == origText || editedText == "") && !fromFlags && !msg.initialState.IsForward {
			m.saveStatus = "Message not modified; compose cancelled."
			m.compose = nil
			m.showList()
			if m.standaloneCompose {
				return m, m.quitNow()
			}
			return m, nil
		}
	}

	if msg.isReEdit && m.compose != nil {
		m.compose.Body = string(bodyBytes)
		m.compose.Vp.SetContent(m.compose.Body)
		// A subject feral wrote follows the body it was written from.
		suggestCmd := m.autoSubject()
		return m, tea.Batch(m.saveAndSyncDraftCmd(), suggestCmd)
	}

	state := msg.initialState
	if state == nil {
		state = &composeState{}
	}
	state.Body = string(bodyBytes)
	if state.client == nil {
		state.client = m.client
	}

	vpW := max(20, m.width-6)
	vpH := max(5, m.height-14)
	state.Vp = viewport.New(vpW, vpH)
	state.Vp.SetContent(state.Body)

	m.compose = state
	m.endDetailFilter()
	m.mode = modeCompose

	if state.IsForward && state.Encrypt {
		m.saveStatus = "PGP: the original was encrypted, so the forward will be too (P to turn off)"
		m.saveStatusTime = time.Now()
	}
	suggestCmd := m.autoSubject()
	return m, tea.Batch(m.saveAndSyncDraftCmd(), suggestCmd)
}

func (m *tuiModel) resolveActiveAccount() (cfg_acc.AccountConfig, int) {
	var activeAcc cfg_acc.AccountConfig
	activeIdx := 0
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg != nil {
		for i, acc := range cfg.Accounts {
			if cfg.IsSelected(acc) {
				activeAcc = acc
				activeIdx = i
				break
			}
		}
		if activeAcc.Name == "" && len(cfg.Accounts) > 0 {
			activeAcc = cfg.Accounts[0]
			activeIdx = 0
		}
	}
	return activeAcc, activeIdx
}

func formatFromHeader(acc cfg_acc.AccountConfig, cfg *cfg_g.Config) string {
	return formatFromHeaderFor(cfg, acc.GetSenderName(), acc.GetSendAddress())
}

func (m *tuiModel) buildComposeRFC822() ([]byte, error) {
	return m.buildComposeRFC822At(time.Time{})
}

// buildComposeRFC822At is buildComposeRFC822 with the message dated at
// date: a message queued to send later is dated when it is due, as
// `msg send --at` dates the message it builds, not when it was written.
func (m *tuiModel) buildComposeRFC822At(date time.Time) ([]byte, error) {
	built, err := m.composeBuiltMessageAt(date)
	if err != nil {
		return nil, err
	}
	recipients := m.composeRecipients()
	return pgp.Protect(context.Background(), built, pgp.OutboundOptions{
		Sign:             m.compose.Sign,
		Encrypt:          m.compose.Encrypt,
		KeyID:            m.composeSigningKey(),
		Recipients:       recipients.Visible,
		HiddenRecipients: recipients.Hidden,
	})
}

// buildDraftRFC822 is the message as it is kept between sessions.
//
// An encrypted session's draft is encrypted to the sender alone. A draft's
// recipients are not settled, and a draft left in the clear would be exactly
// the plaintext the session was turned on to avoid -- on disk and in the
// account's Drafts folder alike. Encrypting to the sender keeps its body and
// attachments resumable here and readable by no one else. Its routing headers
// -- From, To, Cc, Bcc and Subject -- stay in the clear, as on any PGP/MIME
// message, so the server still sees who the draft is to and what it is about.
// A copy uploaded before encryption was turned on is deleted outright, not
// trashed (retireServerDraft).
//
// A signed-only session's draft stays in the clear and unsigned: it is not a
// secret, and a signature over a draft that will be rebuilt when it is sent
// proves nothing -- while signing every autosave asks gpg-agent, and so
// possibly a smartcard or a pinentry, for each keystroke's save.
func (m *tuiModel) buildDraftRFC822() ([]byte, error) {
	built, err := m.composeBuiltMessage()
	if err != nil {
		return nil, err
	}
	if !m.compose.Encrypt {
		return built.Bytes(), nil
	}
	return pgp.Protect(context.Background(), built, pgp.OutboundOptions{
		Encrypt:    true,
		Recipients: []string{m.composeSenderAddress()},
	})
}

// composeBuiltMessage is the session's message split into routing headers and
// entity, before any protection is applied.
func (m *tuiModel) composeBuiltMessage() (email.BuiltMessage, error) {
	return m.composeBuiltMessageAt(time.Time{})
}

// composeBuiltMessageAt is composeBuiltMessage with the message dated at
// date; a zero date stamps it at build time, as an immediate send does.
func (m *tuiModel) composeBuiltMessageAt(date time.Time) (email.BuiltMessage, error) {
	if m.compose == nil {
		return email.BuiltMessage{}, fmt.Errorf("no compose session in progress")
	}

	session := m.composeSession()
	comp := &email.ComposeMessage{
		MessageID:   session,
		From:        m.compose.From,
		To:          m.compose.To,
		Cc:          m.compose.Cc,
		Bcc:         m.compose.Bcc,
		Subject:     m.compose.Subject,
		InReplyTo:   m.compose.InReplyTo,
		References:  m.compose.References,
		Body:        m.compose.Body,
		Attachments: m.compose.Attachments,
		Date:        date,
	}

	return comp.Build()
}

// composeSigningKey is the session's key, then the account's, then gpg's.
func (m *tuiModel) composeSigningKey() string {
	if m.compose == nil {
		return ""
	}
	if m.compose.PgpKeyID != "" {
		return m.compose.PgpKeyID
	}
	accounts := m.getAccounts()
	if m.compose.AccountIndex >= 0 && m.compose.AccountIndex < len(accounts) {
		return accounts[m.compose.AccountIndex].PgpKeyID
	}
	return ""
}

// composeRecipients is everyone the message is addressed to, as bare addresses:
// a keyring is searched by address, not by the display name written beside it.
// Bcc is kept apart so its keys stay out of the ciphertext.
func (m *tuiModel) composeRecipients() pgp.Recipients {
	if m.compose == nil {
		return pgp.Recipients{}
	}
	return pgp.Recipients{
		Visible: recipientAddresses(m.compose.To, m.compose.Cc),
		Hidden:  recipientAddresses(m.compose.Bcc),
	}
}

func (m *tuiModel) composeSenderAddress() string {
	if m.compose == nil {
		return ""
	}
	if addr, err := mail.ParseAddress(m.compose.From); err == nil {
		return addr.Address
	}
	return strings.TrimSpace(m.compose.From)
}

// recipientAddresses splits comma-separated header fields into addresses,
// keeping anything that will not parse as written so a keyring lookup is still
// attempted rather than the recipient silently vanishing.
func recipientAddresses(fields ...string) []string {
	var out []string
	for _, field := range fields {
		for _, part := range email.SplitAddressList(field) {
			if addr, err := mail.ParseAddress(part); err == nil {
				out = append(out, addr.Address)
				continue
			}
			out = append(out, part)
		}
	}
	return out
}

// accountCacheOf is the per-account cache of cl, or the zero value when cl
// has no configuration.
func accountCacheOf(cl mailclient.MailClient) cachedir.Account {
	if cl == nil || cl.Config() == nil {
		return cachedir.Account{}
	}
	return cl.Config().AccountCache
}
