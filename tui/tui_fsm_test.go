package tui

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sarielhp/feral/testenv"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/llm"
	"github.com/sarielhp/feral/mailclient"
)

// The TUI as a state machine: screen.go names its screens and how to tell
// which one is in front; this file reaches every screen by the keys a person
// would press, then presses random keys from there, checking after every
// message that the model is in a state it can be in (stateProblems) and that
// neither Update nor View panics.
//
// It runs in-process against a mock account, so it is fast enough for the
// gate and safe by construction: PATH is an empty directory, so nothing the
// model starts -- an editor, a browser, a shell behind the pipe prompt -- can
// run, and HOME, the config directory and the cache are temporary.

// fsmPaths is the transition table: the keys that reach each screen from the
// message list a fresh model opens on.
var fsmPaths = map[screen][]string{
	scrList:          {},
	scrMessage:       {"enter"},
	scrListSearch:    {"/"},
	scrMessageSearch: {"enter", "/"},
	scrFolderTree:    {"f"},
	scrFolderSearch:  {"f", "/"},
	scrPipePrompt:    {"|"},
	scrTagPattern:    {"T"},
	scrTagPrefix:     {";"},
	scrSaveName:      {"t", ";", "v"},
	scrMovePrompt:    {"t", ";", "a"},
	scrSnoozePrompt:  {"H"},
	// The follow-up prompt applies only to sent mail: home selects the
	// oldest visible message (m1, from s1), which the fsm account's
	// username names as its own.
	scrFollowupPrompt:  {"home", "Q"},
	scrRemoteSearch:    {"ctrl+f"},
	scrQuitConfirm:     {"esc"},
	scrHelp:            {"f1"},
	scrHelpSearch:      {"ctrl+p"},
	scrCompose:         {"c"},
	scrSendLaterPrompt: {"c", "ctrl+y"},
	scrSaveToFolder:    {"s"},
	scrMenu:            {"m"},
	scrSpamMenu:        {"f5"},
	scrDiag:            {"ctrl+d"},
	scrDeadlines:       {"D"},
	scrBlock:           {"B"},
	scrRemoveConfirm:   {"d"},
	scrUnsubscribe:     {"X"},
	scrAliases:         {"f6"},
	scrAccounts:        {"f3"},
	scrSort:            {"o"},
	scrSavedSearches:   {"f7"},
	scrRecent:          {"f8"},
	scrAttachmentList:  {"/", "a", "t", "t", "a", "c", "h", "enter", "v"},
	scrTriage:          {"I"},
	scrAttFinder:       {"A"},
	scrRuleForm:        {"K"},
	scrRuleFolderPick:  {"K", "tab", "tab", "ctrl+g"},
	scrScreener:        {";", "n"},
	scrViewEditor:      {"ctrl+v"},
}

// fsmKeys is what the random walk presses. In-process nothing can escape, so
// it includes the keys the kitty monkey leaves out: compose, reply, the pipe
// prompt, sign-in and quit.
var fsmKeys = func() []string {
	keys := []string{
		"up", "down", "left", "right", "enter", "esc", "tab", "pgup", "pgdown", "home", "end",
		"backspace", " ", "shift+left", "shift+right", "shift+tab", "f1", "f2", "f3", "f4", "f5", "f6", "f7",
		"f8", "ctrl+a", "ctrl+u", "ctrl+d", "ctrl+e", "ctrl+f", "ctrl+o", "ctrl+p", "ctrl+q", "ctrl+c", "ctrl+y", "ctrl+r", "ctrl+t", "ctrl+v",
		"alt+v", "alt+V",
	}
	for _, r := range "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/~!;+-?|.,=<>*שלום" {
		keys = append(keys, string(r))
	}
	return keys
}()

func fsmKey(name string) tea.KeyMsg {
	named := map[string]tea.KeyType{
		"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
		"enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab, "pgup": tea.KeyPgUp,
		"pgdown": tea.KeyPgDown, "home": tea.KeyHome, "end": tea.KeyEnd, "backspace": tea.KeyBackspace,
		" ": tea.KeySpace, "shift+left": tea.KeyShiftLeft, "shift+right": tea.KeyShiftRight, "shift+tab": tea.KeyShiftTab,
		"f1": tea.KeyF1, "f2": tea.KeyF2, "f3": tea.KeyF3, "f4": tea.KeyF4, "f5": tea.KeyF5,
		"f6": tea.KeyF6, "f7": tea.KeyF7, "f8": tea.KeyF8, "ctrl+a": tea.KeyCtrlA, "ctrl+u": tea.KeyCtrlU,
		"ctrl+d": tea.KeyCtrlD, "ctrl+e": tea.KeyCtrlE, "ctrl+f": tea.KeyCtrlF, "ctrl+o": tea.KeyCtrlO, "ctrl+p": tea.KeyCtrlP, "ctrl+q": tea.KeyCtrlQ, "ctrl+c": tea.KeyCtrlC,
		"ctrl+y": tea.KeyCtrlY, "ctrl+r": tea.KeyCtrlR, "ctrl+t": tea.KeyCtrlT, "ctrl+v": tea.KeyCtrlV,
	}
	if kt, ok := named[name]; ok {
		return tea.KeyMsg{Type: kt}
	}
	if rest, ok := strings.CutPrefix(name, "alt+"); ok && len([]rune(rest)) == 1 {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(rest), Alt: true}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
}

// fsmMailbox is the mock account: nested folders, a thread, a Hebrew subject,
// HTML, and a message with a PDF and a calendar invitation.
type fsmMailbox struct {
	// client is the current program's backend, a copy of template made at
	// each reset; template itself is never handed to a program.
	client   *mailclient.MockMailClient
	template *mailclient.MockMailClient
	dir      string
	// second is another account's backend, for a walk over two.
	second *fsmSecondAccount
}

// fresh gives the next program a backend of its own. A command a walk left
// running past its wait still holds the previous one, and used to race the
// reset that replaced the shared mock's Cfg under it.
func (b *fsmMailbox) fresh(cfg *cfg_g.Config) *mailclient.MockMailClient {
	t := b.template
	downloaded := make(map[string][]email.ID, len(t.DownloadedIDs))
	for folder, ids := range t.DownloadedIDs {
		downloaded[folder] = slices.Clone(ids)
	}
	b.client = &mailclient.MockMailClient{RawMessages: maps.Clone(t.RawMessages), DownloadedIDs: downloaded,
		Labels: slices.Clone(t.Labels), LabelItems: slices.Clone(t.LabelItems), Cfg: cfg, InboxFolderVal: "INBOX"}
	return b.client
}

func fsmRaw(i int, subject, extra, body string) []byte {
	date := time.Date(2026, 1, 1+i%28, 9, i%60, 0, 0, time.UTC).Format(time.RFC1123Z)
	return []byte(fmt.Sprintf("Message-ID: <m%d@fsm.example>\r\nDate: %s\r\nFrom: Sender %d <s%d@fsm.example>\r\n"+
		"To: Owner <owner@fsm.example>\r\nSubject: %s\r\n%sMIME-Version: 1.0\r\n", i, date, i%7, i%7, subject, extra) + body)
}

func fsmAttachmentBody() string {
	pdf := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 fake"))
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:fsm-1@fsm.example\r\nSUMMARY:FSM meeting\r\n" +
		"DTSTART:20260901T140000Z\r\nDTEND:20260901T150000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	return "Content-Type: multipart/mixed; boundary=B\r\n\r\n--B\r\nContent-Type: text/plain\r\n\r\nSee attached.\r\n" +
		"--B\r\nContent-Type: application/pdf; name=r.pdf\r\nContent-Disposition: attachment; filename=r.pdf\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + pdf + "\r\n--B\r\nContent-Type: text/calendar; method=REQUEST; name=i.ics\r\n" +
		"Content-Disposition: attachment; filename=i.ics\r\n\r\n" + ics + "--B--\r\n"
}

// fsmUnsubscribeHeaders are the ways a list asks to be left -- one-click, a
// mailto, a web link -- so X opens its dialog on most messages and a walk
// that presses y reaches each method (the POST is replaced in fsmIsolate).
var fsmUnsubscribeHeaders = []string{
	"List-Unsubscribe: <https://lists.fsm.example/u?t=1>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n",
	"List-Unsubscribe: <mailto:leave@lists.fsm.example?subject=unsubscribe>\r\n",
	"List-Unsubscribe: <https://lists.fsm.example/manage>\r\n",
}

func newFSMMailbox(t *testing.T) *fsmMailbox {
	t.Helper()
	dir := t.TempDir()
	account := cachedir.ForAccount(dir, fsmAccount)
	folders := map[string][]int{"INBOX": nil, "Archive/2025/Q1": nil, "Projects/Alpha": nil, "Spam": nil}
	raws := map[email.ID][]byte{}
	for i := 0; i < 40; i++ {
		folder := []string{"INBOX", "INBOX", "INBOX", "Archive/2025/Q1", "Projects/Alpha", "Spam"}[i%6]
		subject, extra, body := fmt.Sprintf("Note %d about item %d", i, i*7), "", "Content-Type: text/plain\r\n\r\nBody of note.\r\n"
		switch i {
		case 0:
			subject, body = "Attachments inside", fsmAttachmentBody()
		case 1:
			subject = "=?utf-8?B?" + base64.StdEncoding.EncodeToString([]byte("שלום עולם mixed")) + "?="
		case 2:
			body = "Content-Type: text/html\r\n\r\n<p>Hello <a href=\"https://fsm.example/x\">link</a></p>\r\n"
		case 6, 12:
			subject, extra = "Re: Note 0 about item 0", "In-Reply-To: <m0@fsm.example>\r\nReferences: <m0@fsm.example>\r\n"
		default:
			extra = fsmUnsubscribeHeaders[i%len(fsmUnsubscribeHeaders)]
		}
		id := email.ID(fmt.Sprintf("m%d", i))
		raws[id] = fsmRaw(i, subject, extra, body)
		if err := msg.Store(account, id, raws[id], time.Now()); err != nil {
			t.Fatal(err)
		}
		folders[folder] = append(folders[folder], i)
	}
	client := &mailclient.MockMailClient{RawMessages: raws, DownloadedIDs: map[string][]email.ID{}}
	for folder, nums := range folders {
		ids := make([]email.ID, 0, len(nums))
		for _, n := range nums {
			ids = append(ids, email.ID(fmt.Sprintf("m%d", n)))
		}
		if err := folderindex.ReplaceAll(account, folder, ids); err != nil {
			t.Fatal(err)
		}
		client.DownloadedIDs[folder] = ids
	}
	for _, f := range []string{"INBOX", "Archive", "Archive/2025", "Archive/2025/Q1", "Projects", "Projects/Alpha", "Spam", "Sent", "Drafts"} {
		client.Labels = append(client.Labels, f)
		client.LabelItems = append(client.LabelItems, cfg_acc.Item{Name: f[strings.LastIndex(f, "/")+1:], FullName: f, IsLabel: true})
	}
	return &fsmMailbox{client: client, template: client, dir: dir}
}

// fsmFrames is the frame View must record for each drawn screen: the mouse
// reads clicks against it, so a stale one sends a click to a screen that is
// not there.
var fsmFrames = map[screen]string{
	scrList: frameBase, scrMessage: frameBase, scrLoading: frameLoading, scrHelp: frameHelp, scrHelpSearch: frameHelp,
	scrAliases: frameAliases, scrCompose: frameCompose, scrSendLaterPrompt: frameCompose, scrDraftPrompt: frameCompose, scrContacts: frameContacts,
	scrAccounts: frameAccount, scrDeadlines: frameDeadlines, scrFileBrowser: frameFiles,
	scrSaveToFolder: frameTree, scrAttachmentList: frameAttList, scrICS: frameICS,
	scrAttachment: frameAttModal, scrAttachmentHelp: frameAttHelp, scrSummary: frameSummary,
	scrDiag: frameDiag, scrSavedSearches: frameVirtual, scrRecent: frameRecent,
	scrFolderTree: frameTree, scrBlock: frameBlock, scrRemoveConfirm: frameConfirm, scrUnsubscribe: frameUnsub, scrSort: frameSort, scrSpamMenu: frameSpam,
	scrQuitConfirm: frameQuit, scrSaveHelp: frameSaveHelp, scrTriage: frameTriage, scrAttFinder: frameAttFinder,
	scrRuleForm: frameRuleBox, scrRuleFolderPick: frameTree, scrScreener: frameScreener, scrViewEditor: frameViewEditor,
}

// fsmDriver feeds a model keys and the messages its commands produce.
type fsmDriver struct {
	t     *testing.T
	box   *fsmMailbox
	m     *tuiModel
	trail []string
	seen  map[string][]string // problem -> the first trail that showed it
	msgs  int                 // messages delivered for the current key
	// late holds some answers back until after a later key, as a slow server
	// does; nil delivers each at once. held are the answers waiting.
	late       *rand.Rand
	held       []tea.Msg
	inSequence bool
	// keys is what the walk presses, fsmKeys unless set; restart begins a new
	// program after that many keys, so a walk returns to where it can act.
	keys    []string
	restart int
	// What a two-account walk did: the messages changed on each server, of
	// which counted by the current program, and the answers delivered late.
	changes     [2]int
	counted     [2]int
	lateAnswers int
}

func newFSMDriver(t *testing.T, box *fsmMailbox) *fsmDriver {
	d := &fsmDriver{t: t, box: box, seen: map[string][]string{}, keys: fsmKeys}
	d.reset()
	return d
}

// reset starts a fresh program on the mailbox.
func (d *fsmDriver) reset() {
	cfgDir := d.t.TempDir()
	cfg := &cfg_g.Config{
		Paths:        cfg_g.Paths{CacheRoot: d.box.dir, ConfigDir: cfgDir},
		AccountCache: cachedir.ForAccount(d.box.dir, fsmAccount),
		Prefs:        cfg_g.Prefs{Browser: "/nonexistent/browser", Editor: "/nonexistent/editor"},
		// A writable type: the mock accepts every change, and a screen
		// that asks before changing (send later) must be reachably open,
		// which an imap account -- read-only by construction -- refuses.
		Accounts: []cfg_acc.AccountConfig{{Name: fsmAccount, Type: "gmail", Username: "s1@fsm.example"}},
	}
	client := d.box.fresh(cfg)
	// The folders resolve, so archive, delete and their undo (z) act on the
	// mock instead of failing before they start.
	backend := &Backend{Folders: stubFolders{
		ArchiveFn: fixedFolder("Archive"), TrashFn: fixedFolder("Trash"), SpamFn: fixedFolder("Spam")}}
	folder := "INBOX"
	if d.box.second != nil {
		folder = UnifiedInboxFolder
		backend.Clients = d.box.second.join(cfg, client)
	}
	d.held, d.counted = nil, [2]int{}
	d.m = newTuiModel(client, folder, backend)
	d.m.width, d.m.height = 120, 40
	d.trail = nil
	d.deliver(tea.WindowSizeMsg{Width: 120, Height: 40})
	d.run(d.m.Init(), 0)
	d.run(d.m.loadEmailsCmd(folder), 0)
}

// press sends one key, delivers what follows from it, and checks the state.
// In a file browser a path is being typed, so the keys that could leave the
// test directory -- an absolute path, "..", the home directory -- become a
// plain letter: a walk once saved messages into the repository through "../".
func (d *fsmDriver) press(key string) {
	if s := d.m.keyScreen(); (s == scrFileBrowser || s == scrSaveToDisk) && strings.ContainsAny(key, "/.~") {
		key = "x"
	}
	d.trail = append(d.trail, key)
	d.msgs = 0
	d.deliver(fsmKey(key))
	d.releaseHeld()
}

// click sends a mouse event at a random cell: a left click (press and
// release), a right click or a wheel turn.
func (d *fsmDriver) click(rng *rand.Rand) {
	x, y := rng.IntN(d.m.width), rng.IntN(d.m.height)
	d.msgs = 0
	switch rng.IntN(4) {
	case 0:
		d.trail = append(d.trail, fmt.Sprintf("wheel@%d,%d", x, y))
		d.deliver(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	case 1:
		d.trail = append(d.trail, fmt.Sprintf("right@%d,%d", x, y))
		d.deliver(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonRight, Action: tea.MouseActionPress})
	default:
		d.trail = append(d.trail, fmt.Sprintf("click@%d,%d", x, y))
		d.deliver(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
		d.deliver(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	}
}

func (d *fsmDriver) deliver(message tea.Msg) {
	if d.m.done {
		return
	}
	d.msgs++
	if d.msgs > 60 {
		return // a command chain that keeps producing; enough for one key
	}
	model, cmd := d.safely(func() (tea.Model, tea.Cmd) { return d.m.Update(message) })
	if tm, ok := model.(*tuiModel); ok {
		d.m = tm
	}
	d.safely(func() (tea.Model, tea.Cmd) { d.m.View(); return nil, nil })
	problems := d.m.stateProblems()
	if want, ok := fsmFrames[d.m.drawnScreen()]; ok && d.m.frameKind != want {
		problems = append(problems, fmt.Sprintf("%s is drawn but clicks are read as %q", d.m.drawnScreen(), d.m.frameKind))
	}
	for _, p := range problems {
		if _, ok := d.seen[p]; !ok {
			d.seen[p] = append([]string(nil), d.trail...)
		}
	}
	d.run(cmd, 0)
}

// safely runs f, turning a panic into a recorded problem.
func (d *fsmDriver) safely(f func() (tea.Model, tea.Cmd)) (model tea.Model, cmd tea.Cmd) {
	defer func() {
		if r := recover(); r != nil {
			p := fmt.Sprintf("panic: %v", r)
			if _, ok := d.seen[p]; !ok {
				d.seen[p] = append(append([]string(nil), d.trail...), "\n"+string(debug.Stack()))
			}
			model, cmd = d.m, nil
		}
	}()
	return f()
}

// record notes a problem with the keys that first led to it.
func (d *fsmDriver) record(problem string, detail ...string) {
	if _, ok := d.seen[problem]; !ok {
		d.seen[problem] = append(append([]string(nil), d.trail...), detail...)
	}
}

// commandPanic stands for the message of a command that panicked.
type commandPanic struct {
	value any
	stack string
}

func commandName(cmd tea.Cmd) string {
	return runtime.FuncForPC(reflect.ValueOf(cmd).Pointer()).Name()
}

// fsmCommandWait is how long the walk waits for a non-timer command: as long
// as a busy machine may need, since a dropped answer is a transition not walked.
const fsmCommandWait = 10 * time.Second

// run executes a command and delivers its message; a batch or sequence is
// unpacked. A command that panics or never answers is a problem.
func (d *fsmDriver) run(cmd tea.Cmd, depth int) {
	if cmd == nil || depth > 6 || d.m.done || isTick(cmd) {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- commandPanic{value: r, stack: string(debug.Stack())}
			}
		}()
		done <- cmd()
	}()
	var message tea.Msg
	select {
	case message = <-done:
	case <-time.After(fsmCommandWait):
		d.record("a command never answered: " + commandName(cmd))
		return
	}
	if p, ok := message.(commandPanic); ok {
		d.record(fmt.Sprintf("panic in a command: %v", p.value), p.stack)
		return
	}
	if message == nil {
		return
	}
	if batch, ok := message.(tea.BatchMsg); ok {
		for _, c := range batch {
			d.run(c, depth+1)
		}
		return
	}
	if v := reflect.ValueOf(message); v.Kind() == reflect.Slice && v.Type().Elem() == reflect.TypeOf(tea.Cmd(nil)) {
		// tea.Sequence's unexported message: each waits for the one before.
		defer func(was bool) { d.inSequence = was }(d.inSequence)
		d.inSequence = true
		for i := 0; i < v.Len(); i++ {
			c, _ := v.Index(i).Interface().(tea.Cmd)
			d.run(c, depth+1)
		}
		return
	}
	if d.late != nil && !d.inSequence && d.late.IntN(3) == 0 {
		d.held = append(d.held, message)
		return
	}
	d.deliver(message)
}

// fsmIsolate keeps the model from reaching anything outside the test. An
// external program the model hands the terminal to -- the editor, a pipe
// command, a sign-in -- is recorded and reported as having succeeded without
// running, which is what lets a walk pass through compose.
func fsmIsolate(t *testing.T) {
	guardWorkingTree(t)
	t.Chdir(t.TempDir())
	previous := runProgram
	runProgram = func(c *exec.Cmd, fn tea.ExecCallback) tea.Cmd {
		// An editor is handed a file; write a line into it, as a person would.
		if last := c.Args[len(c.Args)-1]; strings.HasSuffix(c.Path, "editor") {
			if f, err := os.OpenFile(last, os.O_APPEND|os.O_WRONLY, 0); err == nil {
				_, _ = f.WriteString("\nTyped in the editor.\n")
				_ = f.Close()
			}
		}
		return func() tea.Msg { return fn(nil) }
	}
	t.Cleanup(func() { runProgram = previous })
	previousPost := unsubscribePost
	unsubscribePost = func(string) error { return nil }
	t.Cleanup(func() { unsubscribePost = previousPost })
	previousMeeting := extractMeeting
	extractMeeting = func(context.Context, cfg_g.LLMConfig, llm.MeetingSource) (llm.Meeting, error) {
		return llm.Meeting{}, llm.ErrNoMeeting
	}
	t.Cleanup(func() { extractMeeting = previousMeeting })
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(logger) })
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("EDITOR", "/nonexistent/editor")
	t.Setenv("VISUAL", "/nonexistent/editor")
	t.Setenv("BROWSER", "/nonexistent/browser")
}

// guardWorkingTree fails the test if anything new appears in the package
// directory or the repository root while it runs: a random walk that saved a
// message to disk once left a hundred files there.
func guardWorkingTree(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dirs := []string{wd, filepath.Dir(wd)}
	before := map[string]bool{}
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			before[filepath.Join(dir, e.Name())] = true
		}
	}
	t.Cleanup(func() {
		for _, dir := range dirs {
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if p := filepath.Join(dir, e.Name()); !before[p] {
					t.Errorf("the walk created %s outside its temporary directory", p)
				}
			}
		}
	})
}

func sortedFSMTargets() []screen {
	targets := make([]screen, 0, len(fsmPaths))
	for target := range fsmPaths {
		targets = append(targets, target)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i] < targets[j] })
	return targets
}

// runFSMTargets invokes fn for each target across a bounded worker pool.
func runFSMTargets(targets []screen, fn func(idx int, target screen)) {
	workers := min(runtime.NumCPU(), len(targets))
	jobs := make(chan int, len(targets))
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				fn(idx, targets[idx])
			}
		}()
	}
	wg.Wait()
}

// Every screen in the table is reached by its keys, so the table -- and the
// random walks that start from it -- describe the program as it is.
func TestFSM_EveryScreenReachable(t *testing.T) {
	fsmIsolate(t)
	targets := sortedFSMTargets()
	type outcome struct {
		target screen
		path   []string
		got    screen
	}
	outcomes := make([]outcome, len(targets))
	runFSMTargets(targets, func(idx int, target screen) {
		path := fsmPaths[target]
		d := newFSMDriver(t, newFSMMailbox(t))
		for _, k := range path {
			d.press(k)
		}
		outcomes[idx] = outcome{target: target, path: path, got: d.m.keyScreen()}
	})
	for _, o := range outcomes {
		if o.got != o.target {
			t.Errorf("%s: keys %q reached %s", o.target, o.path, o.got)
		}
	}
}

// From every screen, random keys never leave the model in a state it cannot
// be in, and nothing panics.
func TestFSM_RandomWalkFromEveryScreen(t *testing.T) {
	fsmIsolate(t)
	walkFromEveryScreen(t, 150, func(*rand.Rand) *fsmDriver { return newFSMDriver(t, newFSMMailbox(t)) })
}

// walkFromEveryScreen presses steps random keys from each screen in turn, each
// on a driver of its own, and fails on every problem the walks met.
func walkFromEveryScreen(t *testing.T, defaultSteps int, newDriver func(*rand.Rand) *fsmDriver) {
	t.Helper()
	steps := defaultSteps
	if n, err := fmt.Sscan(testenv.Getenv(t, "FERAL_FSM_STEPS"), &steps); n != 1 || err != nil {
		steps = defaultSteps
	}
	seed := uint64(time.Now().UnixNano())
	if n, _ := fmt.Sscan(testenv.Getenv(t, "FERAL_FSM_SEED"), &seed); n == 1 {
		t.Logf("seed %d", seed)
	}
	targets := sortedFSMTargets()
	type walkResult struct {
		visited map[screen]int
		seen    map[string][]string
	}
	results := make([]walkResult, len(targets))
	workers := min(runtime.NumCPU(), len(targets))
	jobs := make(chan int, len(targets))
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				target := targets[idx]
				path := fsmPaths[target]
				rng := rand.New(rand.NewPCG(seed^uint64(idx+1), (seed>>1)^uint64(idx+1)*0x9e3779b97f4a7c15))
				d := newDriver(rng)
				for _, k := range path {
					d.press(k)
				}
				localVisited := map[screen]int{}
				for i := 0; i < steps; i++ {
					if d.m.done || (d.restart > 0 && i%d.restart == d.restart-1) {
						d.reset()
					}
					if rng.IntN(8) == 0 {
						d.click(rng)
					} else {
						d.press(d.keys[rng.IntN(len(d.keys))])
					}
					d.checkAccounts()
					localVisited[d.m.keyScreen()]++
				}
				results[idx] = walkResult{visited: localVisited, seen: d.seen}
			}
		}()
	}
	wg.Wait()

	seen := map[string][]string{}
	visited := map[screen]int{}
	for idx, r := range results {
		target := targets[idx]
		for sc, cnt := range r.visited {
			visited[sc] += cnt
		}
		for p, trail := range r.seen {
			if _, ok := seen[p]; !ok {
				seen[p] = append([]string{"from " + string(target) + ":"}, trail...)
			}
		}
	}
	t.Logf("seed %d; screens visited: %v", seed, visited)
	problems := make([]string, 0, len(seen))
	for p := range seen {
		problems = append(problems, p)
	}
	sort.Strings(problems)
	for _, p := range problems {
		trail := seen[p]
		t.Errorf("%s\n    after %q", p, trail[max(0, len(trail)-25):])
	}
}

// z after E puts the archived message back where the walk found it, and the
// model is in a state it can be in after each key.
func TestFSM_UndoArchive(t *testing.T) {
	fsmIsolate(t)
	box := newFSMMailbox(t)
	d := newFSMDriver(t, box)
	first := d.m.selectedID
	moves := len(box.client.MovedEmails)
	d.press("E")
	d.press("z")
	got := box.client.MovedEmails[moves:]
	if len(got) != 2 || got[1].SourceLabel != "Archive" || got[1].DestLabel != "INBOX" ||
		len(got[1].MessageIDs) != 1 || got[1].MessageIDs[0] != first {
		t.Fatalf("E then z moved %+v; want %s to Archive and back", got, first)
	}
	if d.m.saveStatus != "Undone: Archived 1" {
		t.Errorf("status %q", d.m.saveStatus)
	}
	for p, trail := range d.seen {
		t.Errorf("%s after %q", p, trail)
	}
}
