package cfg_g

import (
	"slices"
	"testing"
)

// A pull adds the send-as addresses this machine lacks and never removes
// one: an address both have keeps this machine's entry, and one only this
// machine has stays even though the other machine does not have it.
func TestPullConfigSendAsAddsMissingAndNeverRemoves(t *testing.T) {
	local := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap",
		"send_as": [{"address": "mine@example.com", "verified": "2026-01-01T00:00:00Z"},
			{"address": "both@example.com", "name": "Mine", "verified": "2026-01-01T00:00:00Z"}]}]}`)
	remote := pullFixture(t, `{"accounts": [{"name": "work", "type": "jmap",
		"send_as": [{"address": "theirs@example.com", "verified": "2026-02-01T00:00:00Z"},
			{"address": "both@example.com", "name": "Theirs", "verified": "2026-02-01T00:00:00Z"}]}]}`)

	rep, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	work := accountNamed(t, local, "work")
	var addrs []string
	for _, sa := range work.SendAs {
		addrs = append(addrs, sa.Address)
	}
	if !slices.Equal(addrs, []string{"mine@example.com", "both@example.com", "theirs@example.com"}) {
		t.Fatalf("send_as after pull = %v, want mine kept, both kept, theirs added", addrs)
	}
	if work.SendAs[1].Name != "Mine" || work.SendAs[1].Verified != "2026-01-01T00:00:00Z" {
		t.Errorf("an address both have took the other machine's entry: %+v", work.SendAs[1])
	}
	if !hasLine(rep.Added, "theirs@example.com") {
		t.Errorf("the added address was not reported: %v", rep.Added)
	}
	if !hasLine(rep.Kept, "send_as") {
		t.Errorf("the differing entry was not reported as kept: %v", rep.Kept)
	}

	again, err := PullConfig(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Added) != 0 {
		t.Errorf("a second pull added %v", again.Added)
	}
}

// The save/sync merge keys send_as by address: an entry each side added
// survives, whatever the other side added.
func TestSendAsMergeByAddress(t *testing.T) {
	decode := func(body string) any {
		t.Helper()
		v, err := decodeJSONValue([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	base := decode(`{"name":"work","send_as":[{"address":"base@example.com","verified":"2026-01-01T00:00:00Z"}]}`)
	ours := decode(`{"name":"work","send_as":[{"address":"base@example.com","verified":"2026-01-01T00:00:00Z"},{"address":"ours@example.com","verified":"2026-02-01T00:00:00Z"}]}`)
	theirs := decode(`{"name":"work","send_as":[{"address":"base@example.com","verified":"2026-01-01T00:00:00Z"},{"address":"theirs@example.com","verified":"2026-03-01T00:00:00Z"}]}`)
	merged := mergeValues(mergeContext{file: "account.json"}, base, ours, theirs).(map[string]any)
	entries, _ := merged["send_as"].([]any)
	var addrs []string
	for _, e := range entries {
		addrs = append(addrs, sendAsKey(e))
	}
	for _, want := range []string{"base@example.com", "ours@example.com", "theirs@example.com"} {
		if !slices.Contains(addrs, want) {
			t.Errorf("merged send_as = %v, want %s kept", addrs, want)
		}
	}
}
