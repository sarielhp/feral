package cfg_g

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
)

func listRuleResolved(t *testing.T) (Resolved, *Config) {
	t.Helper()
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
	return resolved, cfg
}

// A list rule is stored normalized -- the phrase and brackets come off -- and
// a second list rule for the same List-Id, however written, retargets it
// instead of adding a twin or hijacking a sender rule.
func TestUpsertRuleList(t *testing.T) {
	resolved, cfg := listRuleResolved(t)
	if _, _, _, err := UpsertRule(resolved, cfg_acc.Rule{Sender: "alice@lists.example", Label: "AliceFolder"}, RuleCriterionSender); err != nil {
		t.Fatal(err)
	}
	resolved, err := Resolve(cfg)
	if err != nil {
		t.Fatal(err)
	}
	updated, rule, _, err := UpsertRule(resolved, cfg_acc.Rule{List: "Dev List <DEV.LISTS.EXAMPLE.ORG>", Label: "Dev"}, RuleCriterionList)
	if err != nil || updated {
		t.Fatalf("new list rule: updated=%v err=%v, want a new rule", updated, err)
	}
	if rule.List != "dev.lists.example.org" {
		t.Fatalf("stored List = %q, want the normalized identifier", rule.List)
	}
	if desc := RuleDesc(rule); desc != "list dev.lists.example.org" {
		t.Fatalf("RuleDesc = %q, want the list form", desc)
	}

	resolved, err = Resolve(cfg)
	if err != nil {
		t.Fatal(err)
	}
	updated, rule, replaced, err := UpsertRule(resolved, cfg_acc.Rule{List: "dev.lists.example.org", Label: "Developers"}, RuleCriterionList)
	if err != nil || !updated || replaced != "Dev" || rule.Label != "Developers" {
		t.Fatalf("retarget: updated=%v replaced=%q rule=%+v err=%v", updated, replaced, rule, err)
	}
	again, err := Resolve(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Account.Rules) != 2 {
		t.Fatalf("rules = %+v, want the sender rule and one list rule", again.Account.Rules)
	}
	for _, r := range again.Account.Rules {
		if r.Sender == "alice@lists.example" && r.Label != "AliceFolder" {
			t.Fatalf("sender rule retargeted by a list upsert: %+v", r)
		}
	}
}

// An empty or unparseable list refuses, naming the List-Id -- and saves
// nothing, so no empty-criterion rule lands on disk to swallow mail.
func TestUpsertRuleRefusesEmptyList(t *testing.T) {
	resolved, _ := listRuleResolved(t)
	for _, bad := range []string{"", "   ", "no brackets or dots", "<unclosed.example.org"} {
		_, _, _, err := UpsertRule(resolved, cfg_acc.Rule{List: bad, Label: "Nowhere"}, RuleCriterionList)
		if err == nil {
			t.Fatalf("list %q upserted, want a refusal", bad)
		}
		if !strings.Contains(err.Error(), "refusing a rule with an empty list: name the List-Id the rule matches") {
			t.Errorf("list %q refusal = %q, want it to name the List-Id", bad, err)
		}
	}
	if len(resolved.Account.Rules) != 0 {
		t.Fatalf("a refused list rule was stored: %+v", resolved.Account.Rules)
	}
}
