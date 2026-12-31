package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// The command line never asks the model for a subject, even with one
// configured and the session free to send: nothing may hold the send. The
// guess is used instead, under --read-only and on a read-only account too,
// since it sends nothing anywhere.
func TestFillSubjectNeverAsksTheModel(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "should not be asked", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	accounts := []cfg_acc.AccountConfig{{Name: "a", Type: "gmail", Username: "a@example.com"}}
	modes := []struct {
		name  string
		apply func(c *cfg_g.Config)
	}{
		{"free to send", func(*cfg_g.Config) {}},
		{"read-only", func(c *cfg_g.Config) { c.ReadOnly = true }},
		{"read-only account", func(c *cfg_g.Config) { c.Accounts[0].ReadOnly = true }},
	}
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			var out bytes.Buffer
			cfg := &cfg_g.Config{
				SelectedAccount: "a",
				Accounts:        append([]cfg_acc.AccountConfig(nil), accounts...),
				LLM:             cfg_g.LLMConfig{Endpoint: server.URL},
			}
			mode.apply(cfg)
			session := &Session{Config: cfg, Out: &out, Err: &out}
			opts := SendOptions{To: []string{"dana@example.com"}, Body: "The room changed to B12.\n"}
			fillSubject(session, &opts)
			if opts.Subject != "The room changed to B12" {
				t.Errorf("subject = %q, want the guess", opts.Subject)
			}
		})
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("the model was asked %d times", n)
	}
}

// Without a model the subject is guessed here, which sends nothing
// anywhere: a file sent with a line is named by the file, and the line
// printed says the subject was guessed.
func TestFillSubjectGuessesWithoutAModel(t *testing.T) {
	cases := []struct {
		name string
		llm  cfg_g.LLMConfig
		opts SendOptions
		want string
	}{
		{"file", cfg_g.LLMConfig{}, SendOptions{Body: "See attachment.\n", Attachments: []string{"/tmp/x/report.pdf"}}, "report.pdf"},
		{"sentence", cfg_g.LLMConfig{}, SendOptions{Body: "Hi,\n\nThe room changed to B12.\n"}, "The room changed to B12"},
		{"typed subject kept", cfg_g.LLMConfig{}, SendOptions{Subject: "Mine", Body: "The room changed.\n"}, "Mine"},
		{"auto_subject off", cfg_g.LLMConfig{AutoSubject: new(bool)}, SendOptions{Body: "The room changed.\n"}, ""},
		{"nothing to guess from", cfg_g.LLMConfig{}, SendOptions{Body: "\n"}, ""},
		// The subject is a header PGP leaves in the clear.
		{"encrypted", cfg_g.LLMConfig{}, SendOptions{Encrypt: true, Body: "The room changed to B12.\n"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			session := &Session{Config: &cfg_g.Config{LLM: tc.llm}, Out: &out, Err: &out}
			opts := tc.opts
			opts.To = []string{"dana@example.com"}
			fillSubject(session, &opts)
			if opts.Subject != tc.want {
				t.Errorf("subject = %q, want %q", opts.Subject, tc.want)
			}
			guessed := tc.want != "" && tc.opts.Subject == ""
			if guessed != strings.Contains(out.String(), "Subject (guessed from the message): "+tc.want) {
				t.Errorf("output %q: want the guessed subject printed only when one was guessed", out.String())
			}
		})
	}
}
