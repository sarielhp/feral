package cache_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/testenv"
)

// workerEnv tells a re-run of this test binary that it is one of the writers
// TestCache_ConcurrentProcessesLoseNoUpdate started: "<cache dir>|<number>".
const workerEnv = "FERAL_CACHE_WORKER"

var crossFolders = []string{"INBOX", "Archive", "Lists/Vendor Mail", "Spam"}

// workerModel is what one writer believes it left in the cache for the
// messages it owns; no other writer touches them.
type workerModel struct {
	Folder   map[email.ID]string       `json:"folder"`
	Override map[email.ID]msg.Override `json:"override"`
	Stored   map[email.ID]bool         `json:"stored"`
	Read     map[email.ID]bool         `json:"read"`
}

func newWorkerModel() *workerModel {
	return &workerModel{Folder: map[email.ID]string{}, Override: map[email.ID]msg.Override{},
		Stored: map[email.ID]bool{}, Read: map[email.ID]bool{}}
}

// actor is one goroutine of a writer: its own messages, its own model.
type actor struct {
	acct  cachedir.Account
	rng   *rand.Rand
	ids   []email.ID
	model *workerModel
}

func (a *actor) in(folder string) []email.ID {
	var out []email.ID
	for _, id := range a.ids {
		if a.model.Folder[id] == folder {
			out = append(out, id)
		}
	}
	return out
}

func (a *actor) place(ids []email.ID, folder string) {
	for _, id := range ids {
		a.model.Folder[id] = folder
	}
}

// step makes one change to the cache and records it in the model.
func (a *actor) step() error {
	id := a.ids[a.rng.IntN(len(a.ids))]
	f, to := crossFolders[a.rng.IntN(len(crossFolders))], crossFolders[a.rng.IntN(len(crossFolders))]
	switch a.rng.IntN(8) {
	case 0:
		batch := a.in(f)
		a.place(batch, to)
		return folderindex.MoveBatch(a.acct, batch, f, to)
	case 1:
		batch := a.in("")
		a.place(batch, f)
		return folderindex.AppendBatch(a.acct, f, batch)
	case 2:
		if a.model.Folder[id] != "" {
			return nil
		}
		a.place([]email.ID{id}, f)
		return folderindex.Add(a.acct, f, id)
	case 3:
		batch := a.in(f)
		a.place(batch, "")
		return folderindex.RemoveBatch(a.acct, f, batch)
	case 4:
		a.place([]email.ID{id}, "")
		return folderindex.PurgeIDs(a.acct, []email.ID{id})
	case 5:
		a.model.Stored[id] = true
		return msg.Store(a.acct, id, []byte("Subject: "+string(id)+"\r\n\r\nbody\r\n"), time.Date(2026, 11, 1+a.rng.IntN(20), 9, 0, 0, 0, time.UTC))
	case 6:
		if !a.model.Stored[id] {
			return nil
		}
		o := msg.Override(a.rng.IntN(3))
		a.model.Override[id] = o
		return msg.SetOverride(a.acct, id, o)
	default:
		read := a.rng.IntN(2) == 0
		a.model.Read[id] = read
		if read {
			return cache.MarkIDsRead(a.acct, []email.ID{id}, nil)
		}
		return cache.MarkIDsUnread(a.acct, []email.ID{id})
	}
}

// TestCacheWorker is one writer: two goroutines, each changing its own
// messages, and then its model written beside the cache. It does nothing
// unless TestCache_ConcurrentProcessesLoseNoUpdate started it.
func TestCacheWorker(t *testing.T) {
	spec := testenv.Getenv(t, workerEnv)
	if spec == "" {
		t.Skip("a writer started by TestCache_ConcurrentProcessesLoseNoUpdate")
	}
	dir, num, _ := strings.Cut(spec, "|")
	w, err := strconv.Atoi(num)
	if err != nil {
		t.Fatalf("%s=%q", workerEnv, spec)
	}
	acct := cachedir.At(dir)
	actors := make([]*actor, 2)
	var wg sync.WaitGroup
	errs := make(chan error, len(actors))
	for g := range actors {
		a := &actor{acct: acct, rng: rand.New(rand.NewPCG(uint64(w), uint64(g))), model: newWorkerModel()}
		for k := range 8 {
			a.ids = append(a.ids, email.ID(fmt.Sprintf("w%dg%dm%d", w, g, k)))
		}
		actors[g] = a
		wg.Go(func() {
			for range 200 {
				if err := a.step(); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	writeModels(t, dir, w, actors)
}

func writeModels(t *testing.T, dir string, w int, actors []*actor) {
	merged := newWorkerModel()
	for _, a := range actors {
		for _, id := range a.ids {
			merged.Folder[id] = a.model.Folder[id]
			merged.Override[id] = a.model.Override[id]
			merged.Stored[id] = a.model.Stored[id]
			merged.Read[id] = a.model.Read[id]
		}
	}
	data, err := json.Marshal(merged)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("model-%d.json", w)), data, 0600); err != nil {
		t.Fatal(err)
	}
}

// TestCache_ConcurrentProcessesLoseNoUpdate starts four feral-like
// processes, two goroutines each, on one account cache -- the TUI's watcher
// beside a CLI command is the everyday case -- each moving, appending,
// removing and purging its own messages in shared folder indexes, storing
// bodies, setting overrides and read marks. Then every writer's last word
// must be what the cache holds: a lost update is a message in the wrong
// folder, an override or read mark undone, a body missing.
func TestCache_ConcurrentProcessesLoseNoUpdate(t *testing.T) {
	dir := t.TempDir()
	const workers = 4
	cmds := make([]*exec.Cmd, workers)
	outs := make([]*bytes.Buffer, workers)
	for w := range workers {
		cmds[w] = exec.Command(os.Args[0], "-test.run=^TestCacheWorker$", "-test.count=1")
		cmds[w].Env = append(os.Environ(), fmt.Sprintf("%s=%s|%d", workerEnv, dir, w))
		outs[w] = &bytes.Buffer{}
		cmds[w].Stdout, cmds[w].Stderr = outs[w], outs[w]
		if err := cmds[w].Start(); err != nil {
			t.Fatal(err)
		}
	}
	for w, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("writer %d: %v\n%s", w, err, outs[w])
		}
	}
	acct := cachedir.At(dir)
	indexed := map[string][]email.ID{}
	for _, f := range crossFolders {
		indexed[f], _ = folderindex.IDs(acct, f)
	}
	read := cache.LoadReadState(acct)
	for w := range workers {
		data, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("model-%d.json", w)))
		if err != nil {
			t.Fatal(err)
		}
		model := newWorkerModel()
		if err := json.Unmarshal(data, model); err != nil {
			t.Fatal(err)
		}
		checkWorker(t, acct, model, indexed, read)
	}
}

func checkWorker(t *testing.T, acct cachedir.Account, m *workerModel, indexed map[string][]email.ID, read map[email.ID]bool) {
	t.Helper()
	for id, want := range m.Folder {
		var in []string
		for _, f := range crossFolders {
			for _, got := range indexed[f] {
				if got == id {
					in = append(in, f)
				}
			}
		}
		if (want == "" && len(in) > 0) || (want != "" && (len(in) != 1 || in[0] != want)) {
			t.Errorf("%s is indexed in %q, want %q", id, in, want)
		}
		if read[id] != m.Read[id] {
			t.Errorf("%s read = %v, want %v", id, read[id], m.Read[id])
		}
		if !m.Stored[id] {
			continue
		}
		info, err := msg.GetInfo(acct, id)
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		if info.Override != m.Override[id] {
			t.Errorf("%s override = %v, want %v", id, info.Override, m.Override[id])
		}
	}
}
