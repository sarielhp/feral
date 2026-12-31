package tui

// The literal half of the help index (tui_help_index.go): the keys of the
// screens that still match literals rather than named actions -- compose,
// the folder tree, the overlays and the prompts -- declared as data, in one
// table. An entry linked to a named action (action set, linkGroup its keymap
// group) shows that action's bound keys and runs in its group; a plain
// literal shows the keys it was declared with and is documented, not run.
// Every row of the old F1 pages lives here or as a named action, so nothing
// the help listed before has disappeared: combined rows ("Reply / group /
// to the list") are now one entry per action, and the fixed navigation keys
// (Home, PgUp, the arrows) are literals on the screens that use them.

// literalHelp is one declared literal entry.
type literalHelp struct {
	screen, group, desc string
	keys                []string // plain literal: keys as bubbletea spells them
	cell                string   // plain literal: keys as shown, when DisplayKeys is not it
	action, linkGroup   string   // linked entry: the named action and its group
}

// literalHelpEntries are the literal screens' keys, grouped as the hierarchy
// shows them.
var literalHelpEntries = []literalHelp{
	// Messages: the list's fixed navigation and view keys.
	{screen: "Messages", group: "Navigation", desc: "Move down / up (arrows)", keys: []string{"up", "down"}},
	{screen: "Messages", group: "Navigation", desc: "First / last email", keys: []string{"home", "end"}},
	{screen: "Messages", group: "Navigation", desc: "Page up / down", keys: []string{"pgup", "pgdown"}},
	{screen: "Messages", group: "Navigation", desc: "Prev / next email (split)", keys: []string{"left", "right"}},
	{screen: "Messages", group: "Navigation", desc: "Scroll preview (split)", keys: []string{"up", "down"}},
	{screen: "Messages", group: "Navigation", desc: "Unfold thread (10 rows) / fold", keys: []string{"tab"}},
	{screen: "Messages", group: "Navigation", desc: "Toggle folder tree", keys: []string{"f", "F"}, cell: "f / F"},
	{screen: "Messages", group: "Navigation", desc: "Back / forward a view", keys: []string{"shift+left", "shift+right"}, cell: "Shift+← / →"},
	{screen: "Messages", group: "View", desc: "Save message (disk / label)", keys: []string{"f2"}},
	{screen: "Messages", group: "View", desc: "Recent folders", keys: []string{"f8"}},
	{screen: "Messages", group: "Tagging", desc: "Save tagged set / to mbox", keys: []string{";", "v", "x"}, cell: "; v / x"},
	{screen: "Messages", group: "Tagging", desc: "Move tagged to acct:folder", keys: []string{";", "a"}, cell: "; a"},
	{screen: "Messages", group: "Tagging", desc: "Move prompt: pick a folder below", keys: []string{"tab", "up", "down", "enter"}, cell: "Tab ↑/↓ Enter"},
	{screen: "Messages", group: "Spam", desc: "Screener: new senders waiting", keys: []string{";", "n"}, cell: "; n"},
	{screen: "Messages", group: "Spam", desc: "Approve sender (in Screener)", keys: []string{"y"}},
	{screen: "Messages", group: "Spam", desc: "Block sender (in Screener)", keys: []string{"B"}},
	{screen: "Messages", group: "Spam", desc: "Later: leave in Screener", keys: []string{"l"}},
	{screen: "Messages", group: "View editor (Ctrl+v)", desc: "Switch column on/off", keys: []string{" "}},
	{screen: "Messages", group: "View editor (Ctrl+v)", desc: "Column width (Shift: 5)", keys: []string{"left", "right"}},
	{screen: "Messages", group: "View editor (Ctrl+v)", desc: "Sender form", keys: []string{"f"}},
	{screen: "Messages", group: "View editor (Ctrl+v)", desc: "New / rename / delete view", keys: []string{"n", "r", "d"}, cell: "n / r / d"},
	// Reading: the open message's fixed navigation.
	{screen: "Reading", group: "Navigation", desc: "Scroll the message (arrows)", keys: []string{"up", "down"}},
	{screen: "Reading", group: "Navigation", desc: "Page the message", keys: []string{"pgup", "pgdown"}},
	{screen: "Reading", group: "Navigation", desc: "Top / bottom", keys: []string{"home", "end"}},
	{screen: "Reading", group: "Navigation", desc: "Prev / next email", keys: []string{"left", "right"}},
	{screen: "Reading", group: "Navigation", desc: "Back to the list", keys: []string{"esc"}},
	{screen: "Reading", group: "View", desc: "Save message (disk / label)", keys: []string{"f2"}},
	{screen: "Reading", group: "View", desc: "Summarize email (LLM)", keys: []string{"f4"}},
	{screen: "Reading", group: "View", desc: "Recent folders", keys: []string{"f8"}},
	{screen: "Reading", group: "View", desc: "Previous / next view", keys: []string{"shift+left", "shift+right"}, cell: "Shift+← / →"},
	// Compose: writing and sending, by literals in handleComposeKey.
	{screen: "Compose", group: "Sending", desc: "Send email", keys: []string{"y"}},
	{screen: "Compose", group: "Sending", desc: "Send later (ask when)", keys: []string{"ctrl+y"}},
	{screen: "Compose", group: "Sending", desc: "Save draft & exit", keys: []string{"q", "esc"}, cell: "q / Esc"},
	{screen: "Compose", group: "Sending", desc: "Save draft & exit", keys: []string{"ctrl+c"}, cell: "Ctrl+C"},
	{screen: "Compose", group: "Sending", desc: "Discard draft", keys: []string{"x"}},
	{screen: "Compose", group: "Editing", desc: "Edit To / Cc / Bcc", keys: []string{"t", "c", "b"}, cell: "t / c / b"},
	{screen: "Compose", group: "Editing", desc: "Edit subject", keys: []string{"s"}},
	{screen: "Compose", group: "Editing", desc: "Suggest a subject (LLM, or guessed)", keys: []string{"f4"}},
	{screen: "Compose", group: "Editing", desc: "Draft a reply with the LLM", keys: []string{"ctrl+r"}},
	{screen: "Compose", group: "Editing", desc: "Edit body ($EDITOR)", keys: []string{"e"}},
	{screen: "Compose", group: "Editing", desc: "Complete recipient / next att.", keys: []string{"tab"}},
	{screen: "Compose", group: "Attachments", desc: "Add / delete / view attachment", keys: []string{"a", "d", "v"}, cell: "a / d / v"},
	{screen: "Compose", group: "Security", desc: "Sign this message (PGP)", keys: []string{"p"}},
	{screen: "Compose", group: "Security", desc: "Encrypt this message (PGP)", keys: []string{"P"}},
	{screen: "Compose", group: "Pickers", desc: "Pick recipients from contacts", keys: []string{"f5"}},
	{screen: "Compose", group: "Pickers", desc: "Aliases — view, search, add, edit", keys: []string{"f6"}},
	{screen: "Compose", group: "Pickers", desc: "Choose sending account or address", keys: []string{"f3"}},
	// Search: the list's search actions, linked to their bindings, plus the
	// search prompt's own keys.
	{screen: "Search", group: "Search", desc: "Search/filter emails", action: "search", linkGroup: groupList},
	{screen: "Search", group: "Search", desc: "Only this list (or /list:<id>)", action: "filter_list", linkGroup: groupList},
	{screen: "Search", group: "Search", desc: "Fuzzy search (every cached folder, this account)", action: "fuzzy_all", linkGroup: groupList},
	{screen: "Search", group: "Search", desc: "Fuzzy search (this folder)", action: "fuzzy_folder", linkGroup: groupList},
	{screen: "Search", group: "Search", desc: "Search the server (newest 25)", action: "server_search", linkGroup: groupList},
	{screen: "Search", group: "Search", desc: "In search results: load more", action: "load_more", linkGroup: groupList},
	{screen: "Search", group: "Navigation", desc: "Return to the active filter", keys: []string{"tab"}},
	{screen: "Search", group: "Navigation", desc: "Clear filter / close", keys: []string{"esc"}},
	// Folders: the tree's literal keys (kFolder), its accounts, and the
	// list actions the old page named here.
	{screen: "Folders", group: "Navigation", desc: "Toggle the folder tree", keys: []string{"f", "F"}, cell: "f / F"},
	{screen: "Folders", group: "Navigation", desc: "Move in the tree", keys: []string{"j", "k", "up", "down"}, cell: "j / k, ↑ / ↓"},
	{screen: "Folders", group: "Navigation", desc: "Open the selected folder", keys: []string{"enter"}},
	{screen: "Folders", group: "Navigation", desc: "Search folders", keys: []string{"/"}},
	{screen: "Folders", group: "Navigation", desc: "Expand folder", keys: []string{"right", "+"}, cell: "→ / +"},
	{screen: "Folders", group: "Navigation", desc: "Collapse folder", keys: []string{"left", "-"}, cell: "← / -"},
	{screen: "Folders", group: "Navigation", desc: "Toggle expansion", keys: []string{" "}},
	{screen: "Folders", group: "Navigation", desc: "Cycle expansion", keys: []string{"tab"}},
	{screen: "Folders", group: "Accounts", desc: "Switch account", keys: []string{"f3"}},
	{screen: "Folders", group: "Accounts", desc: "Recent folders", keys: []string{"f8"}},
	{screen: "Folders", group: "Accounts", desc: "Lock folder (read-only)", action: "lock_folder", linkGroup: groupList},
	{screen: "Folders", group: "Accounts", desc: "Refresh folder", action: "refresh", linkGroup: groupList},
	{screen: "Folders", group: "Accounts", desc: "Save message as .eml", keys: []string{"f2"}},
	// Contacts: the picker and the aliases browser, by literals.
	{screen: "Contacts", group: "Picker", desc: "Pick recipients (compose)", keys: []string{"f5"}},
	{screen: "Contacts", group: "Picker", desc: "Search contacts & history", cell: "type"},
	{screen: "Contacts", group: "Picker", desc: "Move (PgUp / PgDn page)", keys: []string{"up", "down", "pgup", "pgdown"}, cell: "↑ / ↓"},
	{screen: "Contacts", group: "Picker", desc: "Mark one — Enter adds all", keys: []string{" "}},
	{screen: "Contacts", group: "Picker", desc: "Target To → Cc → Bcc", keys: []string{"tab"}},
	{screen: "Contacts", group: "Aliases", desc: "Aliases browser", keys: []string{"f6"}},
	{screen: "Contacts", group: "Aliases", desc: "Search saved aliases", cell: "type"},
	{screen: "Contacts", group: "Aliases", desc: "New alias: address, then name", keys: []string{"ctrl+n"}},
	{screen: "Contacts", group: "Aliases", desc: "Open entry (insert in picker)", keys: []string{"enter"}},
	{screen: "Contacts", group: "Aliases", desc: "Compose / latest mail (entry)", keys: []string{"c", "l"}, cell: "c / l"},
	{screen: "Contacts", group: "Aliases", desc: "Edit alias and name (entry)", keys: []string{"e"}},
	{screen: "Contacts", group: "Aliases", desc: "Edit alias and name (highlighted row)", keys: []string{"ctrl+e"}},
	{screen: "Contacts", group: "Aliases", desc: "Switch name / alias field", keys: []string{"tab", "shift+tab", "up", "down"}, cell: "Tab ↑/↓"},
	{screen: "Contacts", group: "Aliases", desc: "Save, renaming the other holder to _old", keys: []string{"ctrl+o"}},
	{screen: "Contacts", group: "Aliases", desc: "Back — picker or close", keys: []string{"esc"}},
	// Tools: the overlays and panels, linked where they are actions.
	{screen: "Tools", group: "Overlays", desc: "Menu bar (Mail, Message, View)", keys: []string{"m", "alt"}, action: "menu", linkGroup: groupList},
	{screen: "Tools", group: "Overlays", desc: "Summarize email (LLM)", keys: []string{"f4"}},
	{screen: "Tools", group: "Overlays", desc: "Upcoming deadlines", action: "deadlines", linkGroup: groupList},
	{screen: "Tools", group: "Overlays", desc: "Meeting time to .ics (LLM)", action: "meeting_ics", linkGroup: groupList},
	{screen: "Tools", group: "Overlays", desc: "Diagnostics panel", keys: []string{"ctrl+d"}},
	{screen: "Tools", group: "Overlays", desc: "Mouse on/off", keys: []string{"f9"}},
	// General: what the reserved keys do not say in so many words. The
	// reserved entries themselves come from reservedKeys.
	{screen: "General", group: "General", desc: "Search help (synonyms understood)", action: "help_search", linkGroup: groupList},
	{screen: "General", group: "General", desc: "Search help (Esc clears)", keys: []string{"/"}},
	{screen: "General", group: "General", desc: "Close help; outside, quit", keys: []string{"q"}},
	{screen: "General", group: "General", desc: "Read-only: simulated, not an error", cell: "[RO]"},
}

// contextualHelpSection is the screen the current state opens help on,
// checking from the most specific overlay to the plain screens.
func contextualHelpSection(m *tuiModel) int {
	switch {
	case m.contactPick != nil || m.aliasView != nil:
		return sectionIndex("Contacts")
	case m.mode == modeCompose:
		return sectionIndex("Compose")
	case m.treeOpen:
		return sectionIndex("Folders")
	case m.inSearch && m.mode != modeDetail:
		return sectionIndex("Search")
	case m.mode == modeDetail:
		return sectionIndex("Reading")
	default:
		return sectionIndex("Messages")
	}
}
