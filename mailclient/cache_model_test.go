package mailclient

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/testenv"
)

// modelStyle is how a server stores a message that is in two places.
type modelStyle int

const (
	// labelStyle is Gmail's and JMAP's: a copy is the same message, with the
	// same ID, in one more folder.
	labelStyle modelStyle = iota
	// folderStyle is Outlook's: a copy is a new message with an ID of its own.
	folderStyle
)

func (s modelStyle) String() string {
	if s == folderStyle {
		return "folder-style"
	}
	return "label-style"
}

// modelServer is a server with state -- which IDs each folder holds -- and so
// the oracle for the cache. MockMailClient records calls and holds none.
// Folders are named case-insensitively, as on every backend feral supports.
type modelServer struct {
	*MockMailClient
	style   modelStyle
	folders map[string][]email.ID
	minted  int
	// refuse names the messages the next mutation refuses, one by one; fail
	// makes it fail whole, having done nothing.
	refuse map[email.ID]bool
	fail   bool
	// flagged is the star/flag state the server holds, per message.
	// A message no folder holds anymore keeps its entry, as the
	// cache keeps its bit: neither side can tell a deleted flagged
	// message from an unflagged held one by the flag alone.
	flagged map[email.ID]bool
}

func serverKey(f label.Folder) string { return strings.ToLower(f.String()) }

func (s *modelServer) holds(folder string, id email.ID) bool {
	return slices.Contains(s.folders[folder], id)
}

func (s *modelServer) put(folder string, id email.ID) {
	if !s.holds(folder, id) {
		s.folders[folder] = append(s.folders[folder], id)
	}
}

func (s *modelServer) take(folder string, id email.ID) {
	s.folders[folder] = slices.DeleteFunc(slices.Clone(s.folders[folder]), func(x email.ID) bool { return x == id })
}

// apply acts on each distinct message of ids the source folder holds and the
// server does not refuse, and names the rest in a PartialMoveError, as a batch
// backend reports a mixed outcome.
func (s *modelServer) apply(ids []email.ID, from string, act func(email.ID)) error {
	if s.fail {
		return errors.New("server unavailable")
	}
	var failed []email.ID
	seen := make(map[email.ID]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if s.refuse[id] || !s.holds(from, id) {
			failed = append(failed, id)
			continue
		}
		act(id)
	}
	if len(failed) > 0 {
		return &PartialMoveError{Failed: failed, Err: errors.New("refused")}
	}
	return nil
}

// FetchAndDownloadEmails lists a folder and indexes it, as every backend does.
func (s *modelServer) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	ids := slices.Clone(s.folders[serverKey(folder)])
	if len(ids) > 0 {
		if err := folderindex.ReplaceAll(s.Cfg.AccountCache, folder.String(), ids); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func (s *modelServer) MoveEmail(ids []email.ID, source, dest label.Folder) error {
	from, to := serverKey(source), serverKey(dest)
	return s.apply(ids, from, func(id email.ID) {
		s.take(from, id)
		s.put(to, id)
	})
}

func (s *modelServer) MoveToInbox(ids []email.ID, source label.Folder) error {
	return s.MoveEmail(ids, source, s.InboxFolder())
}

// CopyEmail copies; a folder-style server mints each copy an ID and, as
// Outlook does, indexes it under the destination itself.
func (s *modelServer) CopyEmail(ids []email.ID, source, dest label.Folder) error {
	to := serverKey(dest)
	var minted []email.ID
	err := s.apply(ids, serverKey(source), func(id email.ID) {
		if s.style == folderStyle {
			s.minted++
			id = email.ID("copy" + strconv.Itoa(s.minted))
			minted = append(minted, id)
		}
		s.put(to, id)
	})
	if indexErr := folderindex.AppendBatch(s.Cfg.AccountCache, dest.String(), minted); indexErr != nil {
		return indexErr
	}
	return err
}

// SetFlagged sets the star on messages the server holds somewhere,
// refusing the rest by name, as a batch backend does.
func (s *modelServer) SetFlagged(ids []email.ID, flagged bool) error {
	if s.fail {
		return errors.New("server unavailable")
	}
	if s.flagged == nil {
		s.flagged = map[email.ID]bool{}
	}
	var failed []email.ID
	seen := make(map[email.ID]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if s.refuse[id] || !s.exists(id) {
			failed = append(failed, id)
			continue
		}
		s.flagged[id] = flagged
	}
	if len(failed) > 0 {
		what := "unflagged"
		if flagged {
			what = "flagged"
		}
		return &PartialMoveError{Failed: failed, Err: errors.New("refused"), What: what}
	}
	return nil
}

// exists reports whether any folder holds id on the server.
func (s *modelServer) exists(id email.ID) bool {
	for _, list := range s.folders {
		if slices.Contains(list, id) {
			return true
		}
	}
	return false
}

// folderServer is a folder-style modelServer, which says so as Outlook does.
type folderServer struct{ *modelServer }

func (folderServer) IndexesCopies() {}

// DeleteMessages deletes permanently: the message is gone from every folder.
func (s *modelServer) DeleteMessages(ids []email.ID, folder label.Folder) error {
	return s.apply(ids, serverKey(folder), func(id email.ID) {
		for f := range s.folders {
			s.take(f, id)
		}
	})
}

// ReportSpam files messages into the spam folder, as every backend does.
func (s *modelServer) ReportSpam(ids []email.ID, source label.Folder) error {
	from := serverKey(source)
	return s.apply(ids, from, func(id email.ID) {
		s.take(from, id)
		s.put("spam", id)
	})
}

// refuseSpam is the shared shape of MoveAllSpam and DeleteAllSpam on the
// model server: act on each spam message the server does not refuse and
// name the rest in a PartialMoveError, or fail whole when fail is armed.
func (s *modelServer) actOnSpam(act func(email.ID)) error {
	if s.fail {
		return errors.New("server unavailable")
	}
	var failed []email.ID
	for _, id := range slices.Clone(s.folders["spam"]) {
		if s.refuse[id] {
			failed = append(failed, id)
			continue
		}
		act(id)
	}
	if len(failed) > 0 {
		return &PartialMoveError{Failed: failed, Err: errors.New("refused")}
	}
	return nil
}

func (s *modelServer) MoveAllSpam(dest label.Folder) error {
	to := serverKey(dest)
	return s.actOnSpam(func(id email.ID) {
		s.take("spam", id)
		s.put(to, id)
	})
}

func (s *modelServer) DeleteAllSpam() error {
	return s.actOnSpam(func(id email.ID) {
		for f := range s.folders {
			s.take(f, id)
		}
	})
}

// RenameLabel moves a folder's contents to the new name on the server.
func (s *modelServer) RenameLabel(oldF, newF label.Folder) error {
	if s.fail {
		return errors.New("server unavailable")
	}
	from, to := serverKey(oldF), serverKey(newF)
	if from == to {
		return nil
	}
	for _, id := range slices.Clone(s.folders[from]) {
		s.put(to, id)
	}
	delete(s.folders, from)
	return nil
}

// DeleteLabel removes the folder on the server; its messages survive under
// their other folders.
func (s *modelServer) DeleteLabel(f label.Folder) error {
	if s.fail {
		return errors.New("server unavailable")
	}
	delete(s.folders, serverKey(f))
	return nil
}

// modelFolders are spellings of five server folders: two differ only by
// case, one needs escaping, one is Hebrew, and one ends in ".deltas", which
// the index's own file names use.
var modelFolders = []string{"INBOX", "Inbox", "Archive", "archive", "Lists/Vendor Mail", "עבודה", "a.deltas", "Spam"}

// modelRun drives a CheckingMailClient over a modelServer with random
// operations and checks the folder index against the server after each.
type modelRun struct {
	t      *testing.T
	rng    *rand.Rand
	server *modelServer
	client MailClient
	acct   cachedir.Account
	// synced holds the folders listed since the run began and not since
	// forgotten: their index must equal the server's. A forgotten folder has
	// no index and counts as not listed (unknown), never as a listing that
	// must match. Any other index may hold only what the server does, except
	// spamPhantoms below.
	synced map[string]bool
	// spamPhantoms holds IDs a bulk spam delete removed from the server that
	// the spam index did not know when it ran, so another folder's index may
	// still list them until that folder is next listed. They never return to
	// the server in a run: bulk delete takes an ID from every folder, and a
	// copy mints a new one.
	spamPhantoms map[email.ID]bool
	readOnly     bool
	trace        []string
}

func newModelRun(t *testing.T, seed uint64, style modelStyle, readOnly bool) *modelRun {
	dir := t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: cachedir.At(dir), ReadOnly: readOnly}
	server := &modelServer{
		MockMailClient: &MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"},
		style:          style,
		folders:        map[string][]email.ID{},
		flagged:        map[email.ID]bool{},
	}
	r := &modelRun{t: t, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)), server: server,
		acct: cfg.AccountCache, synced: map[string]bool{}, spamPhantoms: map[email.ID]bool{}, readOnly: readOnly}
	for i := 1; i <= 12; i++ {
		id := email.ID(fmt.Sprintf("m%d", i))
		server.put(r.folderKey(), id)
		if style == labelStyle && r.rng.IntN(3) == 0 {
			server.put(r.folderKey(), id)
		}
	}
	var delegate MailClient = server
	if style == folderStyle {
		delegate = folderServer{server}
	}
	if readOnly {
		delegate = NewReadOnlyMailClient(delegate, "acct")
	}
	r.client = NewCheckingMailClient(delegate, "acct", &cache.DiskCacheStore{Dir: cachedir.At(dir)})
	return r
}

func (r *modelRun) spelling() string { return modelFolders[r.rng.IntN(len(modelFolders))] }

func (r *modelRun) folderKey() string { return strings.ToLower(r.spelling()) }

// pick chooses some of what folder holds on the server, now and then a
// message it does not hold, and now and then one twice.
func (r *modelRun) pick(folder string) []email.ID {
	var ids []email.ID
	for _, id := range r.server.folders[strings.ToLower(folder)] {
		if r.rng.IntN(3) == 0 {
			ids = append(ids, id)
		}
	}
	if r.rng.IntN(6) == 0 {
		ids = append(ids, email.ID(fmt.Sprintf("m%d", 1+r.rng.IntN(12))))
	}
	if len(ids) > 0 && r.rng.IntN(8) == 0 {
		ids = append(ids, ids[0])
	}
	return ids
}

// arm sets how the next mutation fails: now and then wholly, more often for
// one message.
func (r *modelRun) arm(ids []email.ID) {
	r.server.fail = r.rng.IntN(12) == 0
	r.server.refuse = map[email.ID]bool{}
	for _, id := range ids {
		if r.rng.IntN(8) == 0 {
			r.server.refuse[id] = true
		}
	}
}

// step runs one random operation; its error is the server's to give, so only
// the cache's state is judged.
func (r *modelRun) step() {
	from, to := r.spelling(), r.spelling()
	ids := r.pick(from)
	r.arm(ids)
	src, dst := label.FromServer(from), label.FromServer(to)
	var op string
	var err error
	switch r.rng.IntN(11) {
	case 0:
		op = "fetch " + from
		_, err = r.client.FetchAndDownloadEmails(src, "")
		r.synced[strings.ToLower(from)] = true
	case 1:
		op = fmt.Sprintf("move %v %s -> %s", ids, from, to)
		err = r.client.MoveEmail(ids, src, dst)
	case 2:
		op = fmt.Sprintf("move-to-inbox %v %s", ids, from)
		err = r.client.MoveToInbox(ids, src)
	case 3:
		op = fmt.Sprintf("copy %v %s -> %s", ids, from, to)
		err = r.client.CopyEmail(ids, src, dst)
	case 4:
		op = fmt.Sprintf("delete %v %s", ids, from)
		err = r.client.DeleteMessages(ids, src)
	case 5:
		op = fmt.Sprintf("report-spam %v %s", ids, from)
		err = r.client.ReportSpam(ids, src)
	case 6:
		r.arm(slices.Clone(r.server.folders["spam"]))
		op = fmt.Sprintf("move-all-spam -> %s", to)
		spamSynced, destSynced := r.synced["spam"], r.synced[strings.ToLower(to)]
		err = r.client.MoveAllSpam(dst)
		if !r.readOnly {
			// Spam is forgotten, and dest is on error. On success dest's
			// index gained only the IDs the spam index knew, so it is
			// complete only if both indexes were.
			r.synced["spam"] = false
			r.synced[strings.ToLower(to)] = err == nil && strings.ToLower(to) != "spam" && destSynced && spamSynced
		}
	case 7:
		r.arm(slices.Clone(r.server.folders["spam"]))
		op = "delete-all-spam"
		spamServer := slices.Clone(r.server.folders["spam"])
		spamIndexed, _ := folderindex.IDs(r.acct, "Spam")
		err = r.client.DeleteAllSpam()
		if !r.readOnly {
			r.noteBulkDeletedUnknown(spamServer, spamIndexed, err)
			r.synced["spam"] = false
		}
	case 8:
		op = fmt.Sprintf("rename %s -> %s", from, to)
		err = r.client.RenameLabel(src, dst)
		if err == nil && !r.readOnly && !strings.EqualFold(from, to) {
			// Both only as synced as they were: the new folder's index is
			// the union of the two indexes, complete only if both were.
			r.synced[strings.ToLower(to)] = r.synced[strings.ToLower(from)] && r.synced[strings.ToLower(to)]
			r.synced[strings.ToLower(from)] = false
		}
	case 9:
		op = fmt.Sprintf("delete-label %s", from)
		err = r.client.DeleteLabel(src)
		if err == nil && !r.readOnly {
			r.synced[strings.ToLower(from)] = false
		}
	case 10:
		flag := r.rng.IntN(2) == 0
		op = fmt.Sprintf("set-flagged %v %v", flag, ids)
		err = r.client.SetFlagged(ids, flag)
	}
	r.trace = append(r.trace, fmt.Sprintf("%s (fail=%v refuse=%v): %v", op, r.server.fail, r.server.refuse, err))
}

// noteBulkDeletedUnknown records the IDs a bulk spam delete actually
// removed that the spam index did not know: another folder's index may
// still list them until that folder is next listed.
func (r *modelRun) noteBulkDeletedUnknown(spamServer, spamIndexed []email.ID, err error) {
	deleted := spamServer
	if err != nil {
		deleted = movedDespite(spamServer, err)
	}
	for _, id := range deleted {
		if !slices.Contains(spamIndexed, id) {
			r.spamPhantoms[id] = true
		}
	}
}

// check compares every folder's index with the server, and reports the
// first divergence with the operations that led to it.
func (r *modelRun) check() bool {
	r.t.Helper()
	for _, spelling := range modelFolders {
		key := strings.ToLower(spelling)
		indexed, err := folderindex.IDs(r.acct, spelling)
		if errors.Is(err, os.ErrNotExist) {
			// No index: forgotten (by a bulk spam operation or a label
			// change) or never listed. That is unknown, not a listing
			// that must match the server.
			r.synced[key] = false
			continue
		}
		if err != nil {
			return r.fail("reading %s: %v", spelling, err)
		}
		if problem := indexProblem(indexed, r.server.folders[key], r.synced[key], r.spamPhantoms); problem != "" {
			return r.fail("%s: %s (index %v, server %v)", spelling, problem, indexed, r.server.folders[key])
		}
	}
	return r.checkFlagged()
}

// checkFlagged compares the flag state the cache index holds with the
// server's, for every message either side knows: the cache must
// record exactly what the server accepted -- a refused flag, a
// whole-failure flag and a read-only simulated flag all leave the
// bit at its old value, which the server's map also keeps.
func (r *modelRun) checkFlagged() bool {
	want := map[email.ID]bool{}
	for i := 1; i <= 12; i++ {
		want[email.ID(fmt.Sprintf("m%d", i))] = false
	}
	for id, flagged := range r.server.flagged {
		want[id] = flagged
	}
	msg.ForEachID(r.acct, func(id email.ID) bool {
		if _, ok := want[id]; !ok {
			want[id] = false
		}
		return false
	})
	for id, w := range want {
		got := false
		if info, err := msg.GetInfo(r.acct, id); err == nil {
			got = info.Flagged
		}
		if got != w {
			return r.fail("flagged state of %s in cache = %v, server holds %v", id, got, w)
		}
	}
	return true
}

func (r *modelRun) fail(format string, args ...any) bool {
	r.t.Helper()
	r.t.Errorf("after:\n  %s\n"+format, append([]any{strings.Join(r.trace, "\n  ")}, args...)...)
	return false
}

// indexProblem says what is wrong with a folder's index against what the
// server holds there: a repeated ID, an ID the server does not hold there
// (except a bulk-delete phantom, below), or -- for a listed folder -- one
// the server holds that the index lost.
func indexProblem(indexed, server []email.ID, synced bool, spamPhantoms map[email.ID]bool) string {
	seen := map[email.ID]bool{}
	for _, id := range indexed {
		if seen[id] {
			return fmt.Sprintf("%s indexed twice", id)
		}
		seen[id] = true
		if !slices.Contains(server, id) && !spamPhantoms[id] {
			return fmt.Sprintf("%s indexed but not on the server", id)
		}
	}
	if !synced {
		return ""
	}
	for _, id := range server {
		if !seen[id] {
			return fmt.Sprintf("%s on the server but not indexed", id)
		}
	}
	return ""
}

// TestCacheModel_IndexFollowsTheServer runs random moves, copies, deletes and
// listings -- with refusals, whole failures, folder names that differ by case
// and need escaping -- through the caching decorator over a server with
// state, and checks after every step that each folder's index holds what the
// server holds. FERAL_CACHE_MODEL_SEED replays one seed; the trace of the
// failing run is printed.
func TestCacheModel_IndexFollowsTheServer(t *testing.T) {
	seeds := []uint64{}
	if s := testenv.Getenv(t, "FERAL_CACHE_MODEL_SEED"); s != "" {
		seed, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			t.Fatalf("FERAL_CACHE_MODEL_SEED=%q: %v", s, err)
		}
		seeds = append(seeds, seed)
	}
	for seed := uint64(1); len(seeds) < 25; seed++ {
		seeds = append(seeds, seed)
	}
	for _, style := range []modelStyle{labelStyle, folderStyle} {
		for _, readOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/read-only=%v", style, readOnly), func(t *testing.T) {
				for _, seed := range seeds {
					r := newModelRun(t, seed, style, readOnly)
					for range 40 {
						r.step()
						if !r.check() {
							t.Fatalf("seed %d", seed)
						}
					}
				}
			})
		}
	}
}
