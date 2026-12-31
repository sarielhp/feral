package cli

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_g"
)

// The help text names how to write a time, not a fixed date that goes stale
// as the calendar moves past it.
func TestSendHelpTimeExamplesNeverGoStale(t *testing.T) {
	cmd := SendCmd(&Session{})
	text := cmd.LongDescription
	for _, note := range cmd.Notes {
		text += "\n" + note.Heading + ": " + note.Text
	}
	date := regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b`)
	if found := date.FindString(text); found != "" {
		t.Errorf("send help pins a fixed date %q; use a relative form instead", found)
	}
	if !strings.Contains(text, "tomorrow 8am") {
		t.Errorf("send help lost the relative time examples: %q", text)
	}
}

// --encrypt fails closed when any recipient lacks a key; the help used to say
// it encrypted "for every recipient with a key", as if the rest got plaintext.
func TestSendEncryptHelpSaysItFailsClosed(t *testing.T) {
	var buf bytes.Buffer
	cliApp := InitCLI(&Session{Config: &cfg_g.Config{}})
	cliApp.Stdout, cliApp.Stderr = &buf, &buf
	if err := cliApp.Execute([]string{"send", "-h"}); err != nil {
		t.Fatalf("send -h: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "--encrypt") {
		t.Fatalf("send -h does not list --encrypt:\n%s", out)
	}
	if strings.Contains(out, "every recipient with a key") || !strings.Contains(out, "fails unless all recipients have keys") {
		t.Errorf("--encrypt help misdescribes what happens to a recipient with no key:\n%s", out)
	}
}

func TestSplitCommaList(t *testing.T) {
	tests := []struct {
		input string
		want  []string
	}{
		{"", nil},
		{"   ", nil},
		{"a@example.com", []string{"a@example.com"}},
		{"a@example.com, b@example.com", []string{"a@example.com", "b@example.com"}},
		{" a@example.com , , b@example.com ", []string{"a@example.com", "b@example.com"}},
	}

	for _, tc := range tests {
		got := splitCommaList(tc.input)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("splitCommaList(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestResolveSendBody_Inline(t *testing.T) {
	assertInlineBody(t, &flagSendBody, &flagSendInclude, resolveSendBody, "Hello world")
}

func TestResolveSendBody_IncludeFile(t *testing.T) {
	assertBodyFromFile(t, &flagSendBody, &flagSendInclude, resolveSendBody, "File content")
}

func TestResolveSendBody_MissingFile(t *testing.T) {
	flagSendBody = ""
	flagSendInclude = "/nonexistent/path/to/body.txt"
	defer func() { flagSendInclude = "" }()

	_, err := resolveSendBody()
	if err == nil {
		t.Fatalf("expected error for nonexistent file, got nil")
	}
}

func TestResolveSendBody_NoBodyReturnsUsageError(t *testing.T) {
	flagSendBody = ""
	flagSendInclude = ""

	_, err := resolveSendBody()
	if !errors.Is(err, app.ErrUsage) {
		t.Fatalf("expected ErrUsage, got %v", err)
	}
}

func TestRunSend_InvokesService(t *testing.T) {
	flagSendBody = "Test message"
	flagSendSubject = "Test Subject"
	flagSendCc = "cc@example.com"
	flagSendBcc = "bcc@example.com"
	flagSendAttach = nil
	defer func() {
		flagSendBody = ""
		flagSendSubject = ""
		flagSendCc = ""
		flagSendBcc = ""
	}()

	var calledWith SendOptions
	sendCalled := false

	session := dryRunSession("work")
	session.Deps.Send = stubSend{SendFn: func(_ *cfg_g.Config, opts SendOptions) error {
		sendCalled = true
		calledWith = opts
		return nil
	}}

	err := runSend(session, []string{"to@example.com"})
	if err != nil {
		t.Fatalf("runSend failed: %v", err)
	}

	if !sendCalled {
		t.Errorf("expected Send to be invoked")
	}
	if len(calledWith.To) != 1 || calledWith.To[0] != "to@example.com" {
		t.Errorf("unexpected To: %v", calledWith.To)
	}
	if calledWith.Subject != "Test Subject" {
		t.Errorf("unexpected Subject: %s", calledWith.Subject)
	}
	if calledWith.Body != "Test message" {
		t.Errorf("unexpected Body: %s", calledWith.Body)
	}
	if calledWith.Account != "work" {
		t.Errorf("unexpected Account: %s", calledWith.Account)
	}
	if !calledWith.DryRun {
		t.Errorf("expected DryRun true")
	}
}

// send has no review screen, so what `write` catches on the way to the editor
// send has to catch before mailing: an unquoted -a *.pdf leaves the other
// matches among the recipients, and a quoted pattern must arrive as files.
func TestRunSendExpandsAttachmentsAndRefusesFileRecipients(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	touch(t, dir, "a.pdf", "b.pdf")
	flagSendBody = "body"
	defer func() { flagSendBody = ""; flagSendAttach = nil }()

	var sent *SendOptions
	session := &Session{
		Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: t.TempDir()}},
		Deps: Deps{Send: stubSend{SendFn: func(_ *cfg_g.Config, opts SendOptions) error {
			sent = &opts
			return nil
		}}},
	}

	flagSendAttach = []string{"a.pdf"}
	err := runSend(session, []string{"boss@example.com", "b.pdf"})
	if !errors.Is(err, app.ErrUsage) || sent != nil {
		t.Fatalf("a file among the recipients: err = %v, sent = %v; want a usage error and nothing sent", err, sent)
	}

	flagSendAttach = []string{"*.pdf"}
	if err := runSend(session, []string{"boss@example.com"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.pdf", "b.pdf"}; sent == nil || !reflect.DeepEqual(sent.Attachments, want) {
		t.Errorf("Attachments = %v, want %q", sent, want)
	}
}

func TestRunSendPassesPgpFlagsToTheService(t *testing.T) {
	flagSendBody = "Test message"
	flagSendSubject = "Test Subject"
	flagSendSign = true
	flagSendEncrypt = true
	flagSendPgpKey = "0xDEADBEEF"
	flagSendNoSig = true
	defer func() {
		flagSendBody, flagSendSubject = "", ""
		flagSendSign, flagSendEncrypt, flagSendPgpKey = false, false, ""
		flagSendNoSig = false
	}()

	var calledWith SendOptions
	session := &Session{
		Config: &cfg_g.Config{SelectedAccount: "work"},
		Deps: Deps{
			Send: stubSend{
				SendFn: func(_ *cfg_g.Config, opts SendOptions) error {
					calledWith = opts
					return nil
				},
			},
		},
	}

	if err := runSend(session, []string{"to@example.com"}); err != nil {
		t.Fatalf("runSend failed: %v", err)
	}
	if !calledWith.Sign || !calledWith.Encrypt {
		t.Errorf("Sign/Encrypt = %v/%v, want both set", calledWith.Sign, calledWith.Encrypt)
	}
	if !calledWith.NoSignature {
		t.Error("--no-signature did not reach SendOptions.NoSignature")
	}
	if calledWith.PgpKeyID != "0xDEADBEEF" {
		t.Errorf("PgpKeyID = %q", calledWith.PgpKeyID)
	}
}

// --raw means the message is already built. Signing it would sign a body this
// command cannot see the boundaries of, so it is refused rather than guessed at.
func TestRunSendRefusesSigningARawMessage(t *testing.T) {
	flagSendRaw = true
	flagSendSign = true
	defer func() { flagSendRaw, flagSendSign = false, false }()

	session := &Session{Config: &cfg_g.Config{}, Deps: Deps{Send: stubSend{}}}
	err := runSend(session, nil)
	if err == nil {
		t.Fatal("expected a usage error")
	}
	if !errors.Is(err, app.ErrUsage) {
		t.Fatalf("err = %v, want a usage error", err)
	}
}

// An omitted -s is guessed from the body and the attachment names, and the
// line is printed. A configured model is never asked: nothing holds a send
// from the command line. auto_subject false leaves the subject empty.
func TestRunSendGuessesMissingSubjectWithoutAskingTheModel(t *testing.T) {
	asked := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked = true
		http.Error(w, "should not be asked", http.StatusInternalServerError)
	}))
	defer server.Close()

	dir := t.TempDir()
	agenda := filepath.Join(dir, "agenda.pdf")
	if err := os.WriteFile(agenda, []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	flagSendBody = "Please find the agenda attached."
	flagSendSubject = ""
	flagSendAttach = []string{agenda}
	defer func() { flagSendBody = ""; flagSendAttach = nil }()

	var calledWith SendOptions
	var out bytes.Buffer
	session := dryRunSession("work")
	session.Out = &out
	session.Config.LLM.Endpoint = server.URL
	session.Deps.Send = stubSend{SendFn: func(_ *cfg_g.Config, opts SendOptions) error {
		calledWith = opts
		return nil
	}}

	if err := runSend(session, []string{"to@example.com"}); err != nil {
		t.Fatalf("runSend: %v", err)
	}
	if calledWith.Subject != "agenda.pdf" {
		t.Errorf("Subject = %q; want the file's name", calledWith.Subject)
	}
	if !strings.Contains(out.String(), "Subject (guessed from the message): agenda.pdf") {
		t.Errorf("the guessed subject was not printed:\n%s", out.String())
	}
	if asked {
		t.Error("the model was asked")
	}

	off := false
	session.Config.LLM.AutoSubject = &off
	if err := runSend(session, []string{"to@example.com"}); err != nil {
		t.Fatalf("runSend: %v", err)
	}
	if calledWith.Subject != "" {
		t.Errorf("auto_subject off: Subject=%q; want none", calledWith.Subject)
	}
}

// `send -a report.pdf bob` needs no body: "See attachment." stands in, and a
// message without a file still asks for one.
func TestRunSend_AttachmentOnlyGetsANote(t *testing.T) {
	cases := []struct {
		attach []string
		want   string
	}{
		{[]string{"report.pdf"}, "See attachment.\n"},
		{[]string{"a.pdf", "b.pdf"}, "See attachments.\n"},
	}
	for _, tc := range cases {
		flagSendSubject, flagSendAttach = "Report", tc.attach
		var got SendOptions
		session := dryRunSession("work")
		session.Deps.Send = stubSend{SendFn: func(_ *cfg_g.Config, opts SendOptions) error {
			got = opts
			return nil
		}}
		if err := runSend(session, []string{"to@example.com"}); err != nil {
			t.Fatalf("runSend(%v): %v", tc.attach, err)
		}
		if got.Body != tc.want {
			t.Errorf("body with %v = %q, want %q", tc.attach, got.Body, tc.want)
		}
	}
	flagSendSubject, flagSendAttach = "", nil
	if err := runSend(dryRunSession("work"), []string{"to@example.com"}); !errors.Is(err, errNoSendBody) {
		t.Errorf("no body and no file: err = %v, want errNoSendBody", err)
	}
}
