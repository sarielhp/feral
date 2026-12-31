package tui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/sarielhp/feral/keymap"

	tea "github.com/charmbracelet/bubbletea"
)

// The help index: one runtime table the help screen browses and searches.
// It is built from the named actions (listActions, messageActions and
// sharedActions, through the keymap in effect, so a remapped key is the key
// shown), from reservedKeys, and from literalHelpEntries -- the screens that
// still match literal keys (compose, the folder tree, overlays, prompts)
// declared as data in tui_help_data.go. Every entry names its screen and
// group, its action ("" for a literal or reserved key), a one-line
// description and the keys currently bound to it. Whether an entry can run
// from the screen help was opened on is decided in tui_help.go, from the
// entry's runGroup.

// helpScreenDef is one screen of the hierarchy: the top level a person
// steps between with Tab, Shift+Tab, < and >.
type helpScreenDef struct {
	name string // the screen's name in titles and in sectionIndex
	tab  string // the short label the screen tabs show
	desc string // the one line the topics menu shows
}

// helpScreens are the hierarchy's screens, in tab order. The names keep the
// old help sections' names (Messages, Reading, Folders) so sectionIndex and
// the titles that used them still resolve; the tab labels are the names a
// person uses for the screens.
var helpScreens = []helpScreenDef{
	{name: "Messages", tab: "List", desc: "the list: move, act, tag"},
	{name: "Reading", tab: "Message", desc: "the open message"},
	{name: "Compose", tab: "Compose", desc: "writing and sending"},
	{name: "Search", tab: "Search", desc: "filters, fuzzy and remote search"},
	{name: "Folders", tab: "Folder tree", desc: "the tree, accounts, archiving"},
	{name: "Contacts", tab: "Contacts", desc: "aliases and the address picker"},
	{name: "Tools", tab: "Tools", desc: "overlays, panels and the mouse"},
	{name: "General", tab: "General", desc: "help, quitting, read-only"},
}

// sectionIndex is where a named help screen sits in the tab order, or -1.
// The name is set at the top level, so helpSection indexes helpScreens.
func sectionIndex(name string) int {
	for i, scr := range helpScreens {
		if scr.name == name {
			return i
		}
	}
	return -1
}

// helpTabLabel is the tab label of the named screen, or the name itself.
func helpTabLabel(name string) string {
	if i := sectionIndex(name); i >= 0 {
		return helpScreens[i].tab
	}
	return name
}

// helpGroupOrder is each screen's groups, in the order the hierarchy shows
// them. A group an entry names that is not listed sorts after the listed
// ones, in entry order.
var helpGroupOrder = map[string][]string{
	"Messages": {"Navigation", "Reading", "Replying", "Moving", "Tagging", "Spam", "Search", "View", "View editor (Ctrl+v)", "Contacts", "Tools", "General"},
	"Reading":  {"Navigation", "Reading", "Replying", "Moving", "Tagging", "Spam", "Search", "Contacts", "Tools", "General"},
	"Compose":  {"Sending", "Editing", "Attachments", "Security", "Pickers"},
	"Search":   {"Search", "Navigation"},
	"Folders":  {"Navigation", "Accounts"},
	"Contacts": {"Picker", "Aliases"},
	"Tools":    {"Overlays"},
	"General":  {"General"},
}

// helpActionInfo is the help group and one-line description of a named
// action. The side table is keyed by action name, with per-group overrides
// for the actions the list and a message describe differently (search). A
// test fails on an action with no entry here.
type helpActionInfo struct {
	group, desc string
}

var helpActionInfoByName = map[string]helpActionInfo{
	// Navigation and reading.
	actDown:          {group: "Navigation", desc: "Move down"},
	actUp:            {group: "Navigation", desc: "Move up"},
	actOpen:          {group: "Reading", desc: "Read full email"},
	actSplit:         {group: "Reading", desc: "Toggle split preview"},
	actScrollDown:    {group: "Reading", desc: "Scroll the message down"},
	actScrollUp:      {group: "Reading", desc: "Scroll the message up"},
	actFocusPane:     {group: "Reading", desc: "Focus the invitation pane"},
	actHidePane:      {group: "Reading", desc: "Hide the invitation pane"},
	actHeaders:       {group: "Reading", desc: "Headers: brief / every address / all"},
	"search":         {group: "Search", desc: "Search/filter emails"},
	"fuzzy_all":      {group: "Search", desc: "Fuzzy search (every cached folder, this account)"},
	"fuzzy_folder":   {group: "Search", desc: "Fuzzy search (this folder)"},
	"filter_list":    {group: "Search", desc: "Only this list (or /list:<id>)"},
	"server_search":  {group: "Search", desc: "Search the server (newest 25)"},
	"load_more":      {group: "Search", desc: "In search results: load more"},
	"saved_searches": {group: "Search", desc: "Saved searches"},
	// Replying and composing.
	"reply":      {group: "Replying", desc: "Reply to sender"},
	"reply_all":  {group: "Replying", desc: "Reply all"},
	"reply_list": {group: "Replying", desc: "Reply to list"},
	"forward":    {group: "Replying", desc: "Forward email"},
	"compose":    {group: "Replying", desc: "Compose new email"},
	// Moving messages.
	"archive":        {group: "Moving", desc: "Archive email"},
	"delete":         {group: "Moving", desc: "Delete message"},
	"undo":           {group: "Moving", desc: "Undo last move (last ten)"},
	"snooze":         {group: "Moving", desc: "Hide (snooze) until a time"},
	"mute":           {group: "Moving", desc: "Mute / unmute the thread"},
	"save_to_folder": {group: "Moving", desc: "Copy to folder/label"},
	// Tagging.
	"flag":        {group: "Tagging", desc: "Flag / unflag (star)"},
	"tag":         {group: "Tagging", desc: "Tag the message"},
	"tag_pattern": {group: "Tagging", desc: "Tag by pattern"},
	"tag_prefix":  {group: "Tagging", desc: "Tagged-set menu (; then an action key)"},
	"tag_all":     {group: "Tagging", desc: "Tag all visible"},
	"clear_tags":  {group: "Tagging", desc: "Clear tags"},
	// Spam and blocking.
	"spam":        {group: "Spam", desc: "Mark as spam"},
	actUnspam:     {group: "Spam", desc: "Unspam / undo spam"},
	"spam_menu":   {group: "Spam", desc: "Spam & copy menu"},
	"block":       {group: "Spam", desc: "Block sender (Spam/Trash)"},
	"unsubscribe": {group: "Spam", desc: "Unsubscribe from the list"},
	// Reading state and view.
	"toggle_read":       {group: "Reading", desc: "Toggle read / unread"},
	"conversation":      {group: "Reading", desc: "Open the conversation around this message"},
	"thread_summary":    {group: "Reading", desc: "Summarize the whole thread (LLM)"},
	"mark_all_read":     {group: "Reading", desc: "Mark all in folder read"},
	"browser":           {group: "Reading", desc: "Open in web browser"},
	actAttachments:      {group: "Reading", desc: "Attachments & parts"},
	"attachment_finder": {group: "Reading", desc: "Find attachments in this folder"},
	actSort:             {group: "View", desc: "Sort folder"},
	actSortReverse:      {group: "View", desc: "Reverse-sort folder"},
	actNextView:         {group: "View", desc: "Next list view"},
	actPrevView:         {group: "View", desc: "Previous list view"},
	actEditViews:        {group: "View", desc: "Edit list views"},
	"triage":            {group: "View", desc: "Triage: one message at a time"},
	"refresh":           {group: "View", desc: "Refresh folder"},
	"lock_folder":       {group: "View", desc: "Lock folder (read-only)"},
	// Contacts.
	"aliases":      {group: "Contacts", desc: "Aliases — view, add & edit"},
	"alias_sender": {group: "Contacts", desc: "Alias the sender"},
	// Tools and general.
	"menu":              {group: "Tools", desc: "Menu bar (Mail, Message, View)"},
	"pipe":              {group: "Tools", desc: "Pipe message to a command"},
	"deadlines":         {group: "Tools", desc: "Upcoming deadlines"},
	"rule_from_message": {group: "Moving", desc: "Make a rule from this message"},
	"meeting_ics":       {group: "Tools", desc: "Meeting time to .ics (LLM)"},
	"followup":          {group: "Tools", desc: "Remind me if no reply by a time"},
	"help_search":       {group: "General", desc: "Search help (synonyms understood)"},
}

// helpActionInfoOverrides are the actions whose description differs between
// the list and the open message, keyed by keymap group then action name.
var helpActionInfoOverrides = map[string]map[string]helpActionInfo{
	groupMessage: {
		"search": {group: "Search", desc: "Search the body"},
	},
}

// actionHelpInfo is the help group and description of an action in a keymap
// group, and whether it has one.
func actionHelpInfo(runGroup, action string) (helpActionInfo, bool) {
	if byAction, ok := helpActionInfoOverrides[runGroup]; ok {
		if info, ok := byAction[action]; ok {
			return info, true
		}
	}
	info, ok := helpActionInfoByName[action]
	return info, ok
}

// helpEntry is one row of the index: an action, a literal key, or a reserved
// key, on one screen in one group.
type helpEntry struct {
	screen   string   // help screen name (Messages, Reading, ...)
	group    string   // the group within the screen
	action   string   // named action, or "" for a literal/reserved key
	desc     string   // one-line description
	keys     []string // keys as bubbletea spells them, currently bound
	keyText  string   // keys as the help shows them
	runGroup string   // keymap group that runs it ("list"/"message"), or ""
	view     string   // a view the entry opens (the Flagged view), or ""
	seq      int      // building order, the tie-break within a group
	synonym  string   // search only: the query word matched only by synonym, or ""
}

// helpEntries builds the index in effect: named actions with the keymap's
// bound keys, the literal screens' data, and the reserved keys. Entries are
// ordered by screen, then group, then building order, which is the order
// search ties break in.
func (m *tuiModel) helpEntries() []helpEntry {
	entries := m.namedHelpEntries()
	literals := m.literalHelpEntries()
	entries = append(entries, literals...)
	entries = append(entries, reservedHelpEntries(literals)...)
	// The Flagged view has no key of its own -- `*` flags one message
	// at a time -- so it is an entry, not an action: searchable as
	// "flag", "flagged" or "starred", and Enter opens it.
	entries = append(entries, helpEntry{
		screen: "Messages", group: "View",
		desc: "Open Flagged view (starred messages)", view: flaggedViewName,
		keys: []string{"f"}, keyText: "f → Flagged", seq: 3000,
	})
	slices.SortStableFunc(entries, compareHelpEntries)
	return entries
}

// compareHelpEntries orders entries screen by screen, group by group.
func compareHelpEntries(a, b helpEntry) int {
	if c := screenOrderOf(a.screen) - screenOrderOf(b.screen); c != 0 {
		return c
	}
	ga, gb := groupOrderOf(a.screen, a.group), groupOrderOf(b.screen, b.group)
	if ga != gb {
		return ga - gb
	}
	return a.seq - b.seq
}

// screenOrderOf is a screen's place in the tab order; an unknown screen
// sorts after the known ones.
func screenOrderOf(name string) int {
	if i := sectionIndex(name); i >= 0 {
		return i
	}
	return len(helpScreens)
}

// groupOrderOf is a group's place in its screen's order; an unlisted group
// sorts after the listed ones.
func groupOrderOf(screen, group string) int {
	if i := slices.Index(helpGroupOrder[screen], group); i >= 0 {
		return i
	}
	return len(helpGroupOrder[screen])
}

// namedHelpEntries are the list's and the message's named actions, each on
// its own screen, with the keys the keymap in effect binds them to.
func (m *tuiModel) namedHelpEntries() []helpEntry {
	screens := map[string]string{groupList: "Messages", groupMessage: "Reading"}
	var out []helpEntry
	seq := 0
	for _, g := range keyTable.Groups {
		for _, b := range g.Bindings {
			info, _ := actionHelpInfo(g.Name, b.Action)
			keys := slices.Clone(m.keys().Keys(g.Name, b.Action))
			out = append(out, helpEntry{
				screen: screens[g.Name], group: info.group, action: b.Action,
				desc: info.desc, keys: keys, keyText: keymap.DisplayKeys(keys),
				runGroup: g.Name, seq: seq,
			})
			seq++
		}
	}
	return out
}

// literalHelpEntries resolves the literal table: an entry linked to a named
// action shows that action's bound keys and runs in its group; a plain
// literal shows the keys it was declared with and never runs from help.
func (m *tuiModel) literalHelpEntries() []helpEntry {
	out := make([]helpEntry, 0, len(literalHelpEntries))
	for i, lit := range literalHelpEntries {
		e := helpEntry{
			screen: lit.screen, group: lit.group, action: lit.action,
			desc: lit.desc, seq: 1000 + i,
		}
		switch {
		case lit.action != "":
			e.keys = slices.Clone(m.keys().Keys(lit.linkGroup, lit.action))
			e.runGroup = lit.linkGroup
			e.keyText = keymap.DisplayKeys(e.keys)
		default:
			e.keys = lit.keys
			e.keyText = keymap.DisplayKeys(lit.keys)
		}
		if lit.action == "menu" {
			// The menu also opens on Alt, which no binding names: its
			// cell is the bound keys plus Alt, so a remapped menu key
			// shows here too instead of the defaults.
			e.keyText = menuKeyText(e.keys)
		} else if lit.cell != "" {
			e.keyText = lit.cell
		}
		out = append(out, e)
	}
	return out
}

// menuKeyText is the Tools menu entry's cell: the keys bound to the menu
// action, plus Alt, which opens it without a binding.
func menuKeyText(keys []string) string {
	if len(keys) == 0 {
		return "Alt"
	}
	return keymap.DisplayKeys(keys) + " / Alt"
}

// reservedHelpOrder is the order the reserved keys are listed in on the
// General screen; a reserved key missing here sorts after them, by name.
var reservedHelpOrder = []string{
	"f1", "h", "?", quitKey, "ctrl+c", "ctrl+d", mouseToggleKey,
	"q", "esc", "tab", "f", "F", "f2", "f3", "f4", keyRecentFolders,
	keyBack, keyForward, "enter", "alt",
	"up", "down", "left", "right", "pgup", "pgdown", "home", "end",
}

// reservedHelpEntries are the keys no action may take (reservedKeys), each
// on the General screen with what the key does. A literal entry that already
// carries the key on that screen (the q row, say) keeps its wording, so the
// reserved entry for it is skipped rather than duplicated.
func reservedHelpEntries(literals []helpEntry) []helpEntry {
	reserved := reservedKeys()
	ordered := make([]string, 0, len(reserved))
	for _, k := range reservedHelpOrder {
		if _, ok := reserved[k]; ok {
			ordered = append(ordered, k)
			delete(reserved, k)
		}
	}
	rest := make([]string, 0, len(reserved))
	for k := range reserved {
		rest = append(rest, k)
	}
	slices.Sort(rest)
	ordered = append(ordered, rest...)
	var out []helpEntry
	for i, k := range ordered {
		if hasLiteralKey(literals, k) {
			continue
		}
		out = append(out, helpEntry{
			screen: "General", group: "General",
			desc: reservedHelpDesc(reservedHelpText(k)), keys: []string{k},
			keyText: keymap.Display(k), seq: 2000 + i,
		})
	}
	return out
}

// reservedHelpText is what reservedKeys says key k does.
func reservedHelpText(k string) string {
	return reservedKeys()[k]
}

// reservedHelpDesc is a reserved key's description as the help words it.
func reservedHelpDesc(what string) string {
	if what == "help" {
		return "Open help"
	}
	r := []rune(what)
	if len(r) == 0 {
		return what
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// hasLiteralKey reports whether a literal General entry already shows key.
func hasLiteralKey(entries []helpEntry, key string) bool {
	for _, e := range entries {
		if e.screen == "General" && slices.Contains(e.keys, key) {
			return true
		}
	}
	return false
}

// searchHelpEntries is the entries matching query, ranked: an exact key or
// action-name match first, then a word-prefix match, then a substring
// match, then a match through a synonym (tui_help_synonyms.go: "trash"
// finds delete). Every word of the query must match somewhere --
// description words, the action name and the key names are all searched --
// ignoring case, so "snooze", "archive", "ctrl+f" and "f5" each find their
// actions. An empty query matches everything, in index order. A hit that
// matched only through a synonym carries the query word in its synonym
// field, for the row's marker; the entries passed in are not changed.
func searchHelpEntries(entries []helpEntry, query string) []helpEntry {
	fields := strings.Fields(strings.ToLower(query))
	if len(fields) == 0 {
		return entries
	}
	type scored struct {
		entry helpEntry
		tier  int
	}
	var hits []scored
	for _, e := range entries {
		if tier, synonym, ok := helpEntryTier(e, fields); ok {
			e.synonym = synonym
			hits = append(hits, scored{e, tier})
		}
	}
	slices.SortStableFunc(hits, func(a, b scored) int { return a.tier - b.tier })
	out := make([]helpEntry, len(hits))
	for i, h := range hits {
		out[i] = h.entry
	}
	return out
}

// helpEntryTier is an entry's ranking tier for query fields whose every word
// matches it: 0 exact, 1 word prefix, 2 substring, 3 synonym (the word
// matched only through a synonym, tui_help_synonyms.go); and whether it
// matches, with the first query word that matched only by synonym. The
// tier is earned on the entry's own words -- action name, keys and
// description; a word that matches only its screen or group (searching
// "spam" must not crown every entry in the Spam group) ranks at the
// substring tier, above a synonym but below a word of its own. A word with
// a direct hit -- primary or secondary -- is never expanded through a
// synonym for this entry, so no entry is counted twice for one word.
func helpEntryTier(e helpEntry, fields []string) (int, string, bool) {
	primary, secondary := e.primaryTokens(), e.secondaryTokens()
	tier, synonym := 0, ""
	for _, f := range fields {
		best := tokenTier(primary, f)
		if best == 4 {
			switch {
			case tokenTier(secondary, f) != 4:
				best = 2
			case synonymMatch(primary, f):
				best = 3
				if synonym == "" {
					synonym = f
				}
			default:
				return 0, "", false
			}
		}
		tier = max(tier, best)
	}
	return tier, synonym, true
}

// tokenTier is f's best match tier over tokens: 0 exact, 1 prefix,
// 2 substring, 4 none. Tier 3 is the synonym tier, which a bare token
// match never earns (see helpEntryTier).
func tokenTier(tokens []string, f string) int {
	best := 4
	for _, tok := range tokens {
		switch {
		case tok == f:
			return 0
		case strings.HasPrefix(tok, f):
			best = min(best, 1)
		case strings.Contains(tok, f):
			best = min(best, 2)
		}
	}
	return best
}

// primaryTokens are the words an entry earns its tier on: its action name
// and the words in it, its description's words, and its keys in every
// spelling a person might type ("ctrl+f", "f5", "space").
func (e helpEntry) primaryTokens() []string {
	var tokens []string
	tokens = tokenize(tokens, e.action)
	tokens = tokenize(tokens, e.desc)
	tokens = tokenize(tokens, e.keyText)
	for _, k := range e.keys {
		tokens = tokenize(tokens, k)
		tokens = tokenize(tokens, keymap.Display(k))
	}
	return tokens
}

// secondaryTokens are an entry's screen and group words: they match a
// search, but at the lowest tier.
func (e helpEntry) secondaryTokens() []string {
	var tokens []string
	tokens = tokenize(tokens, e.screen)
	tokens = tokenize(tokens, helpTabLabel(e.screen))
	tokens = tokenize(tokens, e.group)
	return tokens
}

// tokenize adds s whole (lowercased) and each word in it to tokens.
func tokenize(tokens []string, s string) []string {
	s = strings.ToLower(s)
	if s == "" {
		return tokens
	}
	tokens = append(tokens, s)
	return append(tokens, strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})...)
}

// keyMsgFor builds the key message a bound key string names, so an action
// run from help takes the same path a press of its key would. A key with no
// named form is one rune.
func keyMsgFor(raw string) tea.KeyMsg {
	if kt, ok := namedKeyTypes[raw]; ok {
		if raw == " " {
			return tea.KeyMsg{Type: kt, Runes: []rune{' '}}
		}
		return tea.KeyMsg{Type: kt}
	}
	if rest, ok := strings.CutPrefix(raw, "ctrl+"); ok && len(rest) == 1 {
		if kt, ok := ctrlKeyTypes[rest[0]]; ok {
			return tea.KeyMsg{Type: kt}
		}
	}
	if rest, ok := strings.CutPrefix(raw, "alt+"); ok && len(rest) == 1 {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(rest), Alt: true}
	}
	if r := []rune(raw); len(r) == 1 {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: r}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(raw)}
}

// namedKeyTypes are the named keys a bound key may spell, by their type.
var namedKeyTypes = map[string]tea.KeyType{
	" ": tea.KeySpace, "enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab,
	"backspace": tea.KeyBackspace, "delete": tea.KeyDelete, "insert": tea.KeyInsert,
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
	"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "home": tea.KeyHome, "end": tea.KeyEnd,
	"shift+tab": tea.KeyShiftTab, "shift+left": tea.KeyShiftLeft, "shift+right": tea.KeyShiftRight,
	"f1": tea.KeyF1, "f2": tea.KeyF2, "f3": tea.KeyF3, "f4": tea.KeyF4, "f5": tea.KeyF5,
	"f6": tea.KeyF6, "f7": tea.KeyF7, "f8": tea.KeyF8, "f9": tea.KeyF9, "f10": tea.KeyF10,
	"f11": tea.KeyF11, "f12": tea.KeyF12,
}

// ctrlKeyTypes are Ctrl+letter by its letter.
var ctrlKeyTypes = func() map[byte]tea.KeyType {
	letters := []tea.KeyType{
		tea.KeyCtrlA, tea.KeyCtrlB, tea.KeyCtrlC, tea.KeyCtrlD, tea.KeyCtrlE, tea.KeyCtrlF,
		tea.KeyCtrlG, tea.KeyCtrlH, tea.KeyCtrlI, tea.KeyCtrlJ, tea.KeyCtrlK, tea.KeyCtrlL,
		tea.KeyCtrlM, tea.KeyCtrlN, tea.KeyCtrlO, tea.KeyCtrlP, tea.KeyCtrlQ, tea.KeyCtrlR,
		tea.KeyCtrlS, tea.KeyCtrlT, tea.KeyCtrlU, tea.KeyCtrlV, tea.KeyCtrlW, tea.KeyCtrlX,
		tea.KeyCtrlY, tea.KeyCtrlZ,
	}
	out := make(map[byte]tea.KeyType, len(letters))
	for i, kt := range letters {
		out[byte('a'+i)] = kt
	}
	return out
}()
