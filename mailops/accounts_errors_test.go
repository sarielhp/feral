package mailops

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// One account whose sign-in had expired used to end `scan %all:` before the
// accounts after it.
func TestOneAccountFailingDoesNotStopTheOthers(t *testing.T) {
	config := &cfg_g.Config{Accounts: []cfg_acc.AccountConfig{{Name: "broken"}, {Name: "home"}, {Name: "work"}}}
	refused := errors.New("sign in again")
	var ran []string
	err := ForEachAccount(config, "%all:INBOX", DefaultSpan, func(acc cfg_acc.AccountConfig, _ string) (bool, error) {
		ran = append(ran, acc.Name)
		if acc.Name == "broken" {
			return true, refused
		}
		return false, nil
	})
	if !slices.Equal(ran, []string{"broken", "home", "work"}) {
		t.Errorf("ran on %v, want every account", ran)
	}
	if !errors.Is(err, refused) || !strings.Contains(err.Error(), "broken: ") {
		t.Errorf("err = %v, want the failure with the account's name", err)
	}
}
