package cfg_g

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
)

// UpsertRule is the one path `rule add` and the TUI rule form share
// to retarget a rule matching the same sender/subject. An empty
// subject matches the empty Subject field of every sender rule
// under EqualFold, so upserting one silently retargets the first
// sender rule (and saves that retarget) instead of refusing the
// empty pattern -- the form's buildRule refuses an empty subject,
// and this shared path must at least do the same.
func TestUpsertRuleRefusesEmptyCriterion(t *testing.T) {
	ForbidConfigWrites(false)
	t.Cleanup(func() { ForbidConfigWrites(false) })
	dir := t.TempDir()
	seed := []byte(`{"accounts":[{"name":"Home","type":"gmail","username":"home@home.example"}]}`)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), seed, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		SelectedAccount: "Home",
		Accounts:        []cfg_acc.AccountConfig{{Name: "Home", Type: "gmail", Username: "home@home.example"}},
		Paths:           Paths{CacheRoot: t.TempDir(), ConfigDir: dir},
	}
	resolved, err := Resolve(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, addErr := UpsertRule(resolved, cfg_acc.Rule{Sender: "alice@lists.example", Label: "AliceFolder"}, RuleCriterionSender); addErr != nil {
		t.Fatal(addErr)
	}
	resolved, err = Resolve(cfg)
	if err != nil {
		t.Fatal(err)
	}
	updated, rule, _, err := UpsertRule(resolved, cfg_acc.Rule{Subject: "", Label: "Hijacked"}, RuleCriterionSubject)
	if err == nil {
		t.Fatalf("empty-subject upsert succeeded (updated=%v rule=%+v), want a refusal: it retargeted an unrelated rule", updated, rule)
	}
	if _, _, _, wsErr := UpsertRule(resolved, cfg_acc.Rule{Sender: "   ", Label: "Hijacked"}, RuleCriterionSender); wsErr == nil {
		t.Fatalf("whitespace-sender upsert succeeded, want a refusal")
	}
	again, err := Resolve(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range again.Account.Rules {
		if r.Label == "Hijacked" {
			t.Fatalf("empty-subject upsert retargeted a rule on disk: %+v", again.Account.Rules)
		}
		if r.Sender == "alice@lists.example" && r.Label != "AliceFolder" {
			t.Fatalf("sender rule retargeted by an empty-subject upsert: %+v", again.Account.Rules)
		}
	}
}
