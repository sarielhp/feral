package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// Under --read-only nothing is sent, so the send path does not hand the body
// to the LLM endpoint to invent a subject: that is the gate in
// fillSubjectFromLLM. A send from a per-account read-only account is refused
// by the decorator just the same, so the body must not go to the endpoint
// there either.
func TestFillSubjectFromLLMOnReadOnlyAccount(t *testing.T) {
	var out, errBuf bytes.Buffer
	accounts := []cfg_acc.AccountConfig{{Name: "a", Type: "gmail", Username: "a@example.com", ReadOnly: true}}
	session := &Session{
		// No global --read-only/--dry-run: only the account is read-only.
		Config: &cfg_g.Config{
			SelectedAccount: "a",
			Accounts:        accounts,
			LLM:             cfg_g.LLMConfig{Endpoint: "://not-a-url"},
		},
		Out: &out,
		Err: &errBuf,
	}
	opts := SendOptions{To: []string{"boss@example.com"}, Body: "secret draft body\n"}
	fillSubjectFromLLM(session, &opts)

	if strings.Contains(errBuf.String(), "not asking the LLM") {
		return
	}
	t.Errorf("body was handed to the LLM endpoint for a send that a read-only account refuses (errOut=%q)", errBuf.String())
}
