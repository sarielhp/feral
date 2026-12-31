package contacts

import (
	"fmt"
	"maps"
	"math/rand"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/testenv"
)

type simMachine struct {
	dir  string
	path string
}

func simSetClock(t *testing.T, base time.Time, step *int, offset time.Duration, host string) {
	t.Helper()
	stampNow = func() time.Time {
		return base.Add(time.Duration(*step)*time.Second + offset)
	}
	stampHost = host
}

func simEntries(t *testing.T, m simMachine) map[string]AliasStamp {
	t.Helper()
	book, err := LoadBook(m.path)
	if err != nil {
		t.Fatal(err)
	}
	if book.AliasStamps == nil {
		return map[string]AliasStamp{}
	}
	return maps.Clone(book.AliasStamps.Entries)
}

func simNewMachines(t *testing.T, n int) []simMachine {
	t.Helper()
	machines := make([]simMachine, n)
	for i := range n {
		m := simMachine{dir: t.TempDir()}
		m.path = filepath.Join(m.dir, "contacts.json")
		var contacts []Contact
		for j := range 12 {
			addr := fmt.Sprintf("p%d@sim.example", j)
			contacts = append(contacts, Contact{
				ID: fmt.Sprintf("google:sim%02d:p%d", j, j), Name: fmt.Sprintf("Person %d", j),
				Emails: []string{addr}, Source: fmt.Sprintf("google:sim%02d:", j),
			})
		}
		book := &Book{
			Contacts:    contacts,
			AliasStamps: &AliasStamps{Format: AliasStampsFormat, Entries: map[string]AliasStamp{}, Pending: map[string]AliasStamp{}},
		}
		if err := SaveBook(m.path, book); err != nil {
			t.Fatal(err)
		}
		machines[i] = m
	}
	return machines
}

func simToggleCase(s string) string {
	if s == "" {
		return s
	}
	if s[0] >= 'a' && s[0] <= 'z' {
		return string(s[0]-32) + s[1:]
	}
	if s[0] >= 'A' && s[0] <= 'Z' {
		return string(s[0]+32) + s[1:]
	}
	return "X" + s
}

func simPickAlias(rng *rand.Rand, uals map[string]userAlias) (string, userAlias, bool) {
	if len(uals) == 0 {
		return "", userAlias{}, false
	}
	keys := slices.Sorted(maps.Keys(uals))
	key := keys[rng.Intn(len(keys))]
	return key, uals[key], true
}

func simEdit(t *testing.T, rng *rand.Rand, m simMachine) {
	t.Helper()
	alias := fmt.Sprintf("nick%d", rng.Intn(12))
	addr := fmt.Sprintf("p%d@sim.example", rng.Intn(12))
	op := rng.Intn(4)
	_, err := Update(m.path, func(b *Book) error {
		uals := userAliases(b)
		switch op {
		case 0:
			if _, exists := uals[strings.ToLower(alias)]; exists {
				return nil
			}
			_, _, err := SetAlias(b, addr, "Sim Person", "", alias)
			if err != nil {
				return nil
			}
		case 1:
			_, ua, ok := simPickAlias(rng, uals)
			if !ok {
				return nil
			}
			_, _, _ = SetAlias(b, ua.Address, ua.Name, ua.Alias, "")
		case 2:
			_, ua, ok := simPickAlias(rng, uals)
			if !ok {
				return nil
			}
			target := fmt.Sprintf("p%d@sim.example", rng.Intn(12))
			if target == ua.Address {
				target = fmt.Sprintf("p%d@sim.example", (rng.Intn(11)+1)%12)
			}
			before := cloneContacts(b.Contacts)
			_, _, err1 := SetAlias(b, ua.Address, ua.Name, ua.Alias, "")
			if err1 != nil {
				b.Contacts = before
				return nil
			}
			if _, _, err2 := SetAlias(b, target, "Sim Person", "", ua.Alias); err2 != nil {
				b.Contacts = before
			}
		case 3:
			_, ua, ok := simPickAlias(rng, uals)
			if !ok {
				return nil
			}
			newAlias := simToggleCase(ua.Alias)
			if rng.Intn(2) == 0 {
				candidate := fmt.Sprintf("nick%d", rng.Intn(12))
				if _, exists := uals[strings.ToLower(candidate)]; !exists {
					newAlias = candidate
				}
			}
			_, _, err := SetAlias(b, ua.Address, ua.Name, ua.Alias, newAlias)
			if err != nil {
				return nil
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("sim edit: %v", err)
	}
}

func simReimport(t *testing.T, rng *rand.Rand, m simMachine) {
	t.Helper()
	_, err := UpdateNoStamp(m.path, func(b *Book) error {
		var idxs []int
		for i := range b.Contacts {
			if len(b.Contacts[i].Aliases) > 0 {
				idxs = append(idxs, i)
			}
		}
		if len(idxs) == 0 {
			return nil
		}
		i := idxs[rng.Intn(len(idxs))]
		c := b.Contacts[i]
		alias := c.Aliases[rng.Intn(len(c.Aliases))]
		fresh := Contact{
			ID: c.ID, Name: c.Name, Emails: slices.Clone(c.Emails),
			Nicknames: []string{alias}, Source: c.Source,
		}
		UpdateSource(b, c.Source, []Contact{fresh})
		return nil
	})
	if err != nil {
		t.Fatalf("sim reimport: %v", err)
	}
}

func simSyncPair(t *testing.T, machines []simMachine, a, b int, base time.Time, step *int, offsets []time.Duration) {
	t.Helper()
	entriesA := simEntries(t, machines[a])
	simSetClock(t, base, step, offsets[b], fmt.Sprintf("h%d", b))
	if _, _, err := UpdateWithStamps(machines[b].path, entriesA); err != nil {
		t.Fatalf("sync A->B: %v", err)
	}
	entriesB := simEntries(t, machines[b])
	simSetClock(t, base, step, offsets[a], fmt.Sprintf("h%d", a))
	if _, _, err := UpdateWithStamps(machines[a].path, entriesB); err != nil {
		t.Fatalf("sync B->A: %v", err)
	}
}

func simMapsEqual(a, b map[string]AliasStamp) bool {
	if len(a) != len(b) {
		return false
	}
	for k, ea := range a {
		eb, ok := b[k]
		if !ok || !stampEqual(ea, eb) {
			return false
		}
	}
	return true
}

func simSeed(t *testing.T) int64 {
	t.Helper()
	seed := int64(20261214)
	v := testenv.Getenv(t, "FERAL_ALIAS_STAMP_SIM_SEED")
	if v == "" {
		return seed
	}
	parsed, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		t.Fatalf("FERAL_ALIAS_STAMP_SIM_SEED=%q: %v", v, err)
	}
	return parsed
}

func simFinalSyncAll(t *testing.T, machines []simMachine, base time.Time, offsets []time.Duration) {
	t.Helper()
	finalStep := 1000
	for range 2 {
		for i := range machines {
			for j := i + 1; j < len(machines); j++ {
				simSyncPair(t, machines, i, j, base, &finalStep, offsets)
				finalStep++
			}
		}
	}
}

func simAssertDeletedAbsent(t *testing.T, machines []simMachine, entries map[string]AliasStamp) {
	t.Helper()
	for key, e := range entries {
		if !e.Deleted {
			continue
		}
		for i, m := range machines {
			simAssertAliasAbsent(t, i, m, key)
		}
	}
}

func simAssertAliasAbsent(t *testing.T, idx int, m simMachine, key string) {
	t.Helper()
	book, err := LoadBook(m.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range book.Contacts {
		if slices.ContainsFunc(c.Aliases, func(a string) bool { return strings.EqualFold(a, key) }) {
			t.Errorf("machine %d still holds deleted alias %q on %s", idx, key, c.ID)
		}
	}
}

func TestAliasStamps_ConvergenceSimulation(t *testing.T) {
	seed := simSeed(t)
	oldNow, oldHost := stampNow, stampHost
	t.Cleanup(func() { stampNow, stampHost = oldNow, oldHost })

	rng := rand.New(rand.NewSource(seed))
	base := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	offsets := make([]time.Duration, 4)
	for i := range offsets {
		offsets[i] = time.Duration(rng.Intn(7201)-3600) * time.Second
	}
	machines := simNewMachines(t, 4)
	step := 0
	for ; step < 300; step++ {
		m := rng.Intn(len(machines))
		simSetClock(t, base, &step, offsets[m], fmt.Sprintf("h%d", m))
		switch rng.Intn(3) {
		case 0:
			simEdit(t, rng, machines[m])
		case 1:
			simReimport(t, rng, machines[m])
		default:
			other := (m + 1 + rng.Intn(len(machines)-1)) % len(machines)
			a, b := m, other
			if a > b {
				a, b = b, a
			}
			simSyncPair(t, machines, a, b, base, &step, offsets)
		}
	}
	simFinalSyncAll(t, machines, base, offsets)

	want := simEntries(t, machines[0])
	for i := 1; i < len(machines); i++ {
		if got := simEntries(t, machines[i]); !simMapsEqual(want, got) {
			t.Fatalf("machine %d table differs from machine 0 after final sync:\nwant %+v\ngot  %+v", i, want, got)
		}
	}
	simAssertDeletedAbsent(t, machines, want)
	if !reflect.DeepEqual(want, simEntries(t, machines[0])) {
		t.Error("table changed while checking")
	}
}

// stampEqual reports whether two stamps are the same in every field.
func stampEqual(a, b AliasStamp) bool {
	return a.Alias == b.Alias && a.Address == b.Address && a.Name == b.Name &&
		a.Deleted == b.Deleted && a.Time.Equal(b.Time) && a.Host == b.Host
}
