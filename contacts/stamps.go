package contacts

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_g"
)

// AliasStampsFormat is the shape of the alias stamp table this build reads
// and writes.
const AliasStampsFormat = 1

const (
	stampMaxEntries    = 10000
	stampMaxFieldBytes = 256
	stampFutureLimit   = 24 * time.Hour
)

// AliasStamp is one alias's last change, as the user made it on some machine.
type AliasStamp struct {
	Alias   string    `json:"alias"`             // spelling as the user typed it
	Address string    `json:"address,omitempty"` // empty when Deleted
	Name    string    `json:"name,omitempty"`
	Deleted bool      `json:"deleted,omitempty"`
	Time    time.Time `json:"time"`
	Host    string    `json:"host,omitempty"` // display only
}

// AliasStamps is the stamp table kept in contacts.json under "alias_stamps".
type AliasStamps struct {
	Format  int                   `json:"format"`            // 1
	Entries map[string]AliasStamp `json:"entries"`           // key: strings.ToLower(alias)
	Pending map[string]AliasStamp `json:"pending,omitempty"` // winners not applied here
}

// stampNow and stampHost are variables so tests can pin the clock and host.
var stampNow = func() time.Time { return time.Now().UTC() }

var stampHost = shortHostname()

// SetStampHost records the host name new stamps show; the CLI sets it.
func SetStampHost(h string) {
	stampHost = h
}

func shortHostname() string {
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	if i := strings.IndexByte(host, '.'); i > 0 {
		return host[:i]
	}
	return host
}

// userAlias is one entry of the user's alias map: the nicknames only the
// user gave (Contact.Aliases), never a source's nicknames.
type userAlias struct {
	Alias   string
	Address string
	Name    string
	ID      string // holder contact: a reorder keeps it, a merge changes it
}

// userAliases is the book's user-given aliases by lower-cased alias. A group
// and a contact without a usable address are skipped; the first holder in book
// order wins, as AliasSync.View uses.
func userAliases(book *Book) map[string]userAlias {
	out := map[string]userAlias{}
	if book == nil {
		return out
	}
	for i := range book.Contacts {
		c := &book.Contacts[i]
		address := stampAddress(c)
		if c.IsGroup() || address == "" {
			continue
		}
		for _, alias := range c.Aliases {
			key := aliasKey(alias)
			if key == "" {
				continue
			}
			if _, seen := out[key]; seen {
				continue
			}
			out[key] = userAlias{Alias: alias, Address: address, Name: c.Name, ID: c.ID}
		}
	}
	return out
}

// stampAddress is the address c's aliases are stamped with: its first one
// that parses, since an imported contact may list text that is not an address
// and an entry naming it would never match the book again.
func stampAddress(c *Contact) string {
	for _, raw := range c.Emails {
		if normalizeAliasAddr(raw) != "" {
			return raw
		}
	}
	return ""
}

// sameAliasKey reports whether two spellings are one entry of the stamp table.
// EqualFold is looser: it takes the Greek σ and ς for one letter, and a
// deletion of one entry would then remove the other's alias.
func sameAliasKey(a, b string) bool {
	return aliasKey(a) == aliasKey(b)
}

// aliasKey is the stamp table's key for an alias.
func aliasKey(alias string) string { return strings.ToLower(alias) }

// sameAliasAddress reports whether two stamps name one mailbox, however its
// case is written.
func sameAliasAddress(a, b string) bool {
	return a == b || normalizeAliasAddr(a) != "" && normalizeAliasAddr(a) == normalizeAliasAddr(b)
}

// matches reports whether the book satisfies e. A live entry answers when a
// non-group contact answering to its alias (through Aliases or Nicknames)
// holds its address in any position of Emails. A deleted entry answers when
// no person still has e.Alias among their own Aliases (a group is not in the
// table, so its name is not the deletion's business); a source nickname does
// not keep a deletion alive.
func matches(book *Book, e AliasStamp) bool {
	if book == nil {
		return false
	}
	if e.Deleted {
		for i := range book.Contacts {
			if c := &book.Contacts[i]; !c.IsGroup() && hasOwnAlias(c, e.Alias) {
				return false
			}
		}
		return true
	}
	want := normalizeAliasAddr(e.Address)
	if want == "" {
		return false
	}
	for i := range book.Contacts {
		c := &book.Contacts[i]
		if c.IsGroup() || !hasNickname(c, e.Alias) {
			continue
		}
		if holdsNormalized(c, want) {
			return true
		}
	}
	return false
}

func hasOwnAlias(c *Contact, alias string) bool {
	for _, a := range c.Aliases {
		if sameAliasKey(a, alias) {
			return true
		}
	}
	return false
}

func holdsNormalized(c *Contact, want string) bool {
	for _, raw := range c.Emails {
		if normalizeAliasAddr(raw) == want {
			return true
		}
	}
	return false
}

// liveEntryMatches reports whether the table holds a live entry for key
// with spelling alias that the book still satisfies. The entry's address
// may sit in any position of the contact's Emails, so a reorder or a new
// primary address alone leaves the entry unchanged.
func liveEntryMatches(book *Book, table *AliasStamps, key, alias string) bool {
	e, ok := table.Entries[key]
	return ok && !e.Deleted && e.Alias == alias && matches(book, e)
}

// seedStamps makes the first stamp table: every current user alias is
// recorded at the zero time, because seeding is not an edit.
func seedStamps(book *Book) {
	table := &AliasStamps{}
	table.Format = AliasStampsFormat
	table.Entries = map[string]AliasStamp{}
	table.Pending = map[string]AliasStamp{}
	for key, ua := range userAliases(book) {
		table.Entries[key] = AliasStamp{Alias: ua.Alias, Address: ua.Address, Name: ua.Name}
	}
	book.AliasStamps = table
}

// ensureStamps seeds a missing table and returns whether one already existed.
func ensureStamps(book *Book) bool {
	if book.AliasStamps == nil {
		seedStamps(book)
		return false
	}
	if book.AliasStamps.Format == 0 {
		book.AliasStamps.Format = AliasStampsFormat
	}
	if book.AliasStamps.Entries == nil {
		book.AliasStamps.Entries = map[string]AliasStamp{}
	}
	if book.AliasStamps.Pending == nil {
		book.AliasStamps.Pending = map[string]AliasStamp{}
	}
	return true
}

// newStampTime is now, or one microsecond after prev when prev is ahead, so
// a local edit always moves forward -- unless prev is absurdly ahead (>24h),
// where now is used as it is.
func newStampTime(prev time.Time) time.Time {
	now := stampNow()
	if !prev.IsZero() && prev.After(now.Add(stampFutureLimit)) {
		return now
	}
	if !prev.IsZero() {
		if next := prev.Add(time.Microsecond); next.After(now) {
			return next
		}
	}
	return now
}

func priorTime(table *AliasStamps, key string) time.Time {
	if e, ok := table.Entries[key]; ok {
		return e.Time
	}
	return time.Time{}
}

func liveStamp(ua userAlias, prev time.Time) AliasStamp {
	return AliasStamp{
		Alias: ua.Alias, Address: ua.Address, Name: ua.Name,
		Time: newStampTime(prev), Host: stampHost,
	}
}

func deletedStamp(alias string, prev time.Time) AliasStamp {
	return AliasStamp{Alias: alias, Deleted: true, Time: newStampTime(prev), Host: stampHost}
}

// reconcileStamps records changes made to the book outside Update: a user
// alias the table lacks or disagrees with, and a live entry the book no
// longer satisfies with no user alias to explain it. Pending keys are left
// alone: they are a remote winner waiting to be applied, not an outside
// edit. One warning names every key reconciled.
func reconcileStamps(book *Book) []string {
	table := book.AliasStamps
	uals := userAliases(book)
	var changed []string
	reconcileAddedAliases(book, table, uals, &changed)
	reconcileMissingAliases(book, table, uals, &changed)
	slices.Sort(changed)
	if len(changed) > 0 {
		fmt.Fprintln(os.Stderr, "aliases changed outside feral: "+strings.Join(changed, ", "))
	}
	return changed
}

func reconcileAddedAliases(book *Book, table *AliasStamps, uals map[string]userAlias, changed *[]string) {
	for key, ua := range uals {
		if _, pending := table.Pending[key]; pending {
			continue
		}
		if liveEntryMatches(book, table, key, ua.Alias) {
			continue
		}
		table.Entries[key] = liveStamp(ua, priorTime(table, key))
		*changed = append(*changed, key)
	}
}

func reconcileMissingAliases(book *Book, table *AliasStamps, uals map[string]userAlias, changed *[]string) {
	for key, e := range table.Entries {
		if e.Deleted {
			continue
		}
		if _, pending := table.Pending[key]; pending {
			continue
		}
		if _, ok := uals[key]; ok {
			continue
		}
		// Still there, on a contact with no usable address: not a deletion.
		if matches(book, e) || !matches(book, AliasStamp{Alias: e.Alias, Deleted: true}) {
			continue
		}
		table.Entries[key] = deletedStamp(e.Alias, e.Time)
		*changed = append(*changed, key)
	}
}

// aliasUnionKeys is the sorted union of keys in before and after.
func aliasUnionKeys(before, after map[string]userAlias) []string {
	keys := make(map[string]bool, len(before)+len(after))
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	out := make([]string, 0, len(keys))
	for k := range keys {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// aliasChanged reports whether before and after differ in presence, alias
// spelling or address; a name change alone does not stamp an alias.
func aliasChanged(b, a userAlias, hasB, hasA bool) bool {
	if !hasB && !hasA {
		return false
	}
	if !hasB || !hasA {
		return true
	}
	return b.Alias != a.Alias || b.Address != a.Address
}

// stampChanges stamps every key the change altered, and drops it from
// Pending because this local edit now supersedes it.
func stampChanges(book *Book, before, after map[string]userAlias) {
	table := book.AliasStamps
	for _, key := range aliasUnionKeys(before, after) {
		b, hasB := before[key]
		a, hasA := after[key]
		if !aliasChanged(b, a, hasB, hasA) {
			continue
		}
		// A reorder, or a new primary address, on the same holder leaves
		// the stamp alone; a merge moves the alias to another contact.
		if hasA && hasB && b.ID == a.ID && liveEntryMatches(book, table, key, a.Alias) {
			continue
		}
		prev := priorTime(table, key)
		if hasA {
			table.Entries[key] = liveStamp(a, prev)
		} else {
			table.Entries[key] = deletedStamp(b.Alias, prev)
		}
		delete(table.Pending, key)
	}
}

// parkUnmatchedStamps is UpdateNoStamp's replacement for stamping: an entry
// the change left unsatisfied keeps its stamp and a copy goes to Pending.
func parkUnmatchedStamps(book *Book, before, after map[string]userAlias) map[string]bool {
	parked := map[string]bool{}
	table := book.AliasStamps
	for _, key := range aliasUnionKeys(before, after) {
		b, hasB := before[key]
		a, hasA := after[key]
		if !aliasChanged(b, a, hasB, hasA) {
			continue
		}
		if hasA && hasB && b.ID == a.ID && liveEntryMatches(book, table, key, a.Alias) {
			continue
		}
		if e, ok := table.Entries[key]; ok && !e.Deleted {
			table.Pending[key] = e
			parked[key] = true
		}
	}
	for _, key := range slices.Sorted(maps.Keys(table.Entries)) {
		e := table.Entries[key]
		if e.Deleted || parked[key] || matches(book, e) {
			continue
		}
		if _, pending := table.Pending[key]; pending {
			continue
		}
		table.Pending[key] = e
		parked[key] = true
	}
	return parked
}

// retryPending applies each pending winner by adding only, never displacing
// another contact; one that still refuses stays pending.
func retryPending(book *Book) {
	retryPendingSkipping(book, nil)
}

func retryPendingSkipping(book *Book, skip map[string]bool) {
	table := book.AliasStamps
	if table == nil || len(table.Pending) == 0 {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(table.Pending)) {
		if skip[key] {
			continue
		}
		e := table.Pending[key]
		if err := applyStamp(book, e, false); err != nil {
			continue
		}
		if matches(book, e) {
			delete(table.Pending, key)
		}
	}
}

// applyStamp applies one winner to the book. A deletion clears the alias
// where the user gave it; a live winner is added without dropping anyone
// else's alias unless allowMove, when the stamp says the user moved it.
func applyStamp(book *Book, e AliasStamp, allowMove bool) error {
	if e.Deleted {
		dropAlias(book, e.Alias)
		return nil
	}
	if allowMove {
		moveAliasHolder(book, e.Alias, e.Address)
	}
	if _, _, err := SetAlias(book, e.Address, e.Name, "", e.Alias); err != nil {
		return err
	}
	respellOwnAlias(book, e.Address, e.Alias)
	return nil
}

// respellOwnAlias gives the contact's own alias the winner's spelling when
// it already answered to the same alias in another case, so the book and
// its stamp agree and the next reconcile does not read it as an outside edit.
func respellOwnAlias(book *Book, address, alias string) {
	c := FindByAddress(book, address)
	if c == nil {
		return
	}
	for i, a := range c.Aliases {
		if strings.EqualFold(a, alias) && a != alias {
			c.Aliases[i] = alias
		}
	}
}

// moveAliasHolder drops alias from every person's own Aliases other than the
// one holding the winner's address, before SetAlias gives it there. A group
// keeps its name: SetAlias then refuses the winner, which waits in Pending.
func moveAliasHolder(book *Book, alias, address string) {
	target := normalizeAliasAddr(address)
	targetIdx := -1
	if target != "" {
		for i := range book.Contacts {
			if holdsPerson(&book.Contacts[i], target) {
				targetIdx = i
				break
			}
		}
	}
	for i := range book.Contacts {
		c := &book.Contacts[i]
		if i == targetIdx || c.IsGroup() {
			continue
		}
		c.Aliases = slices.DeleteFunc(c.Aliases, func(a string) bool { return strings.EqualFold(a, alias) })
	}
}

// UpdateNoStamp is Update for a change that comes from a contact's source
// rather than from the user: it seeds and reconciles, applies change, parks
// each live entry the change left unsatisfied in Pending instead of stamping
// it, and then retries older pending entries.
func UpdateNoStamp(path string, change func(*Book) error) (*Book, error) {
	return updateBook(path, func(book *Book) error {
		if ensureStamps(book) {
			reconcileStamps(book)
		}
		before := userAliases(book)
		if err := change(book); err != nil {
			return err
		}
		after := userAliases(book)
		parked := parkUnmatchedStamps(book, before, after)
		retryPendingSkipping(book, parked)
		return nil
	})
}

// UpdateWithStamps merges incoming stamps into the book's table and applies
// each changed winner to the book. A live winner may move an alias held in
// another contact's Aliases (the stamp says the user moved it); any winner
// the book refuses is kept in Pending. Returns the keys whose changed winner
// was applied and the keys refused.
func UpdateWithStamps(path string, incoming map[string]AliasStamp) (changed, refused []string, err error) {
	_, err = updateBook(path, func(book *Book) error {
		changed, refused = updateWithStampsBook(book, incoming)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return changed, refused, nil
}

func updateWithStampsBook(book *Book, incoming map[string]AliasStamp) (changed, refused []string) {
	if ensureStamps(book) {
		reconcileStamps(book)
	}
	table := book.AliasStamps
	previous := maps.Clone(table.Entries)
	table.Entries = MergeStamps(table.Entries, incoming)
	for _, key := range deletionsFirst(table.Entries) {
		winner := table.Entries[key]
		if old, ok := previous[key]; ok && sameAliasTarget(old, winner) {
			// Only who made the change, when or the name differs: nothing for
			// the book to do, and an entry waiting in Pending goes on waiting
			// -- applying it as a move would take the alias off its contact.
			if _, pending := table.Pending[key]; pending {
				table.Pending[key] = winner
			}
			continue
		}
		before := cloneContacts(book.Contacts)
		if err := applyStamp(book, winner, true); err != nil || !matches(book, winner) {
			book.Contacts = before
			table.Pending[key] = winner
			refused = append(refused, key)
			continue
		}
		delete(table.Pending, key)
		changed = append(changed, key)
	}
	return changed, refused
}

// deletionsFirst orders the keys of entries with the deletions before the live
// ones, so that a rename arriving as both cannot delete what it just gave.
func deletionsFirst(entries map[string]AliasStamp) []string {
	var deleted, live []string
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		if entries[key].Deleted {
			deleted = append(deleted, key)
		} else {
			live = append(live, key)
		}
	}
	return append(deleted, live...)
}

// sameAliasTarget reports whether two stamps ask the same of the book.
func sameAliasTarget(a, b AliasStamp) bool {
	return a.Alias == b.Alias && a.Deleted == b.Deleted && sameAliasAddress(a.Address, b.Address)
}

// MergeStamps is the pure join of two stamp tables: per key the later Time
// wins, ties broken by a total order (deleted before live, then spelling,
// address, name and host), so it is commutative, associative and idempotent.
func MergeStamps(local, remote map[string]AliasStamp) map[string]AliasStamp {
	out := make(map[string]AliasStamp, len(local)+len(remote))
	for k, e := range local {
		out[k] = e
	}
	for k, e := range remote {
		if cur, ok := out[k]; !ok || stampOrder(e, cur) > 0 {
			out[k] = e
		}
	}
	return out
}

// stampOrder compares stamps for MergeStamps' total order.
func stampOrder(a, b AliasStamp) int {
	if cmp := a.Time.Compare(b.Time); cmp != 0 {
		return cmp
	}
	if a.Deleted != b.Deleted {
		if a.Deleted {
			return -1
		}
		return 1
	}
	for _, pair := range [][2]string{
		{a.Alias, b.Alias}, {a.Address, b.Address}, {a.Name, b.Name}, {a.Host, b.Host},
	} {
		if cmp := strings.Compare(pair[0], pair[1]); cmp != 0 {
			return cmp
		}
	}
	ta := a.Time.Format(time.RFC3339Nano) + "|" + a.Time.Location().String()
	tb := b.Time.Format(time.RFC3339Nano) + "|" + b.Time.Location().String()
	return strings.Compare(ta, tb)
}

// ValidateStamps checks incoming stamps against the book's limits. Valid
// entries are returned, with controls stripped from each Name; refused keys
// are omitted. A map over the entry limit is refused whole.
func ValidateStamps(m map[string]AliasStamp, now time.Time) (ok map[string]AliasStamp, refused []string) {
	if len(m) > stampMaxEntries {
		return map[string]AliasStamp{}, slices.Sorted(maps.Keys(m))
	}
	ok = make(map[string]AliasStamp, len(m))
	for _, key := range slices.Sorted(maps.Keys(m)) {
		e, valid := validStamp(key, m[key], now)
		if !valid {
			refused = append(refused, key)
			continue
		}
		ok[key] = e
	}
	return ok, refused
}

func validStamp(key string, e AliasStamp, now time.Time) (AliasStamp, bool) {
	if key != strings.ToLower(e.Alias) || e.Alias == "" {
		return e, false
	}
	if hasStampControl(e.Alias) || hasStampControl(e.Address) {
		return e, false
	}
	e.Name = stripStampControls(e.Name)
	if len(e.Alias) > stampMaxFieldBytes || len(e.Address) > stampMaxFieldBytes || len(e.Name) > stampMaxFieldBytes {
		return e, false
	}
	if !e.Deleted && normalizeAliasAddr(e.Address) == "" {
		return e, false
	}
	if e.Time.After(now.Add(stampFutureLimit)) {
		return e, false
	}
	return e, true
}

func hasStampControl(s string) bool {
	return strings.IndexFunc(s, isStampControl) >= 0
}

func stripStampControls(s string) string {
	return strings.Map(func(r rune) rune {
		if isStampControl(r) {
			return -1
		}
		return r
	}, s)
}

func isStampControl(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}

// updateBook runs the shared locking, load, manifest raise and save around
// one variant's change.
func updateBook(path string, change func(*Book) error) (*Book, error) {
	if cfg_g.LocalWritesForbidden() {
		return nil, fmt.Errorf("contacts %s: %w", path, cfg_g.ErrLocalWriteForbidden)
	}
	release, err := dirlock.GuardFile(path)
	defer release()
	if err != nil {
		return nil, fmt.Errorf("lock contacts file %s: %w", path, err)
	}
	book, err := LoadBook(path)
	if err != nil {
		return nil, err
	}
	if err := change(book); err != nil {
		return nil, err
	}
	if err := raiseContactsManifest(path, book); err != nil {
		return nil, err
	}
	if err := SaveBook(path, book); err != nil {
		return nil, err
	}
	return book, nil
}

func raiseContactsManifest(path string, book *Book) error {
	if book.AliasStamps == nil {
		return nil
	}
	return meta.RaiseDir(filepath.Dir(path), meta.ConfigDirFile, app.Version)
}
