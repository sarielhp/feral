package interactive

// effect is what a command changes when it is run for real. A command may
// have more than one.
type effect int

const (
	reads    effect = 0         // changes nothing but the cache
	local    effect = 1 << iota // files that are this user's: settings, records, drafts, the filter
	server                      // asks the mail server for a change
	external                    // starts a program, or reaches a host that is not the mail server
)

// commandEffect is one command: what it changes, and arguments that make it.
// {name} stands for a value effectsHome sets up. Where why is set the command
// cannot show its effect here, and is only checked to change nothing under
// --read-only and --dry-run; skip is why it cannot be run at all.
type commandEffect struct {
	args  string
	does  effect
	why   string
	skip  string
	first string // a command to run before it, for real
	in    string // what is typed on standard input
	asks  bool   // has to ask another machine even to say what it would do
	// decides: the record is the user's own judgment of a message, true whether
	// or not the message moves, so --read-only keeps it
	decides bool
}

const (
	needsTerminal = "takes over the terminal; the TUI's own tests and the live monkey cover it"
	gmailOnly     = "only a Gmail account has it, and there is no fake Gmail for a whole run"
)

// commandEffects is every command by its full path. A command missing here
// fails TestEveryCommandDeclaresItsEffect.
var commandEffects = map[string]commandEffect{
	"scan":   {args: "%inbox"},
	"search": {args: "alpha"},
	"write":  {skip: needsTerminal}, "tui": {skip: needsTerminal}, "tui write": {skip: needsTerminal},
	"watch": {skip: "runs until stopped; watcher's own tests cover it"},

	"msg show":                {args: "{m1}"},
	"msg send":                {args: "-s hello --body text bob@example.com", does: server | local},
	"msg reply":               {args: "--headless --body thanks {m1}", does: server | local},
	"msg compose":             {skip: needsTerminal},
	"msg drafts ls":           {},
	"msg drafts rm":           {args: "{draft}", does: local},
	"msg drafts server ls":    {},
	"msg drafts server rm":    {args: "{d1}", does: server},
	"msg drafts server prune": {does: server},
	"msg last":                {args: "3"},
	"msg export":              {args: "-o {home}/thread.mbox {m1}", does: local},
	"msg pipe":                {args: "{m1} less", does: external, why: "the program here only records that it was started"},
	"msg outbox ls":           {},
	"msg outbox flush":        {does: server | local},
	"msg outbox retry":        {args: "{held}", does: local},
	"msg outbox rm":           {args: "{queued}", does: local},
	"msg archive":             {args: "{m1}", does: server | local},
	"msg flag":                {args: "{m1}", does: server},
	"msg unflag":              {args: "{m1}", does: server},
	"msg block":               {args: "{m1}", does: server | local},
	"msg snooze":              {args: "--until +2h {m1}", does: server | local},
	"msg followup":            {args: "--by +3d {t1}", does: local},
	"msg unsub":               {args: "--yes {m2}", does: server | local},
	"msg mute":                {args: "{m1}", does: local},
	"msg unmute":              {args: "{m5}", does: local},
	"msg muted":               {},

	"label list":          {},
	"label print":         {},
	"label rename":        {args: "Projects Work", does: server | local},
	"label repair":        {does: server, why: "a JMAP server keeps the hierarchy itself"},
	"label rm":            {args: "%Projects --yes", does: server},
	"label search":        {args: "inb"},
	"label cache update":  {},
	"label create":        {args: "Fresh", does: server},
	"label count":         {args: "%inbox"},
	"label archive":       {args: "%inbox", does: server},
	"label download":      {args: "%inbox {home}/inbox.mbox", does: local},
	"label upload":        {args: "%Projects {mbox}", does: server},
	"label sort":          {args: "%inbox --move -f sorted", does: server},
	"label sort examples": {},
	"label move":          {args: "%inbox Alpha %Projects --do", does: server},

	"mbox check":  {args: "{mbox}"},
	"mbox save":   {args: "{home}/saved.mbox %inbox", does: local},
	"mbox merge":  {args: "{mbox} other.mbox", does: local},
	"mbox info":   {args: "{mbox}"},
	"mbox view":   {skip: needsTerminal},
	"mbox import": {args: "{mbox} %Projects", does: server},

	"spam":               {},
	"spam empty":         {args: "--yes", does: server},
	"spam sweep":         {does: server | local},
	"spam learn":         {does: server | local},
	"spam pol audit":     {},
	"spam pol unsub":     {does: server | local},
	"spam allow add":     {args: "new@example.com", does: local},
	"spam allow rm":      {args: "ok@example.com", does: local},
	"spam allow list":    {},
	"spam block add":     {args: "new@example.com", does: local},
	"spam block rm":      {args: "bad@example.com", does: local},
	"spam block list":    {},
	"spam unmark":        {args: "{m4}", does: server | local, decides: true, first: "scan %Junk"},
	"spam unmark folder": {args: "%Junk", does: server | local, decides: true},
	"spam reset":         {does: local},
	"spam mark":          {args: "{m1}", does: server | local},
	"spam forget":        {args: "{s1}", does: local, first: "spam unmark s1"},

	"rule":              {},
	"rule add":          {args: "new@example.com %Projects", does: local},
	"rule add-title":    {args: "Weekly %Projects", does: local},
	"rule add-by-title": {args: "Weekly %Projects", does: local},
	"rule add-list":     {args: "list.example.com %Projects", does: local},
	"rule add-domain":   {args: "{m1} %Projects", does: local},
	"rule rm":           {args: "ruled@example.com", does: local},
	"rule delete":       {args: "ruled@example.com", does: local},
	"rule list":         {},
	"rule tidy":         {does: local, why: "no rule here is a duplicate"},
	"rule rm-all":       {args: "--yes", does: local},
	"rule delete-all":   {args: "--yes", does: local},
	"rule del-all":      {args: "--yes", does: local},
	"rule update":       {does: local, why: "every blocked sender here has a rule"},
	"rule push":         {does: server, why: gmailOnly},
	"rule remote list":  {},
	"rule remote rm":    {args: "x", does: server, why: gmailOnly},

	"calendar add":     {args: "{m3}", does: external, why: gmailOnly},
	"calendar week":    {why: gmailOnly},
	"calendar add-all": {does: external, why: gmailOnly},
	"calendar sync":    {does: external, why: gmailOnly},

	"contacts":              {},
	"contacts list":         {},
	"contacts tui":          {skip: needsTerminal},
	"contacts pick":         {skip: needsTerminal},
	"contacts lookup":       {args: "ann"},
	"contacts search":       {args: "ann"},
	"contacts suggest":      {args: "ann"},
	"contacts harvest":      {does: local},
	"contacts import-mutt":  {args: "{mutt}", does: local},
	"contacts sync":         {does: local, why: gmailOnly},
	"contacts check":        {args: "--fix", does: local, why: "nothing here needs repair"},
	"contacts alias set":    {args: "ann@example.com annie", does: local},
	"contacts alias rm":     {args: "old", does: local},
	"contacts alias export": {},
	"contacts alias import": {does: local, why: "takes the stamps on standard input"},
	"contacts alias sync":   {args: "other", does: local | external, asks: true, why: "the other machine does not answer"},
	"contacts alias log":    {},
	"contacts rename":       {args: "ann@example.com Annabel", does: local},
	"contacts path":         {},

	"account list":           {},
	"account add":            {args: "jmap second", does: local, in: "me2@example.com\ntoken\n\n\n"},
	"account link":           {args: "alpha al", does: local},
	"account test":           {args: "alpha"},
	"account calendar":       {args: "alpha", does: local},
	"account login":          {args: "alpha", does: local | external, why: gmailOnly},
	"account rename":         {args: "alpha gamma", does: local},
	"account display-name":   {args: "alpha Label", does: local},
	"account send-as add":    {args: "me@other.example --wait 1s", does: server | local, why: "its check message never arrives here"},
	"account send-as import": {does: local},
	"account send-as list":   {},
	"account send-as rm":     {args: "as@example.com", does: local, first: "account send-as import"},
	"account send-as test":   {args: "--to alpha --wait 1s", does: server, why: "its test message never arrives here"},
	"account signature":      {args: "alpha --clear", does: local},
	"account default":        {args: "alpha", does: local},
	"account user-name":      {args: "alpha Someone", does: local},
	"account user-email":     {args: "alpha me@example.com", does: local},
	"account stale":          {why: "no account here is a relay"},
	"account inbox-max-age":  {args: "alpha 1h", does: local},
	"account screener":       {args: "alpha on", does: local},
	"account rm":             {args: "alpha --yes", does: local},
	"account setup":          {skip: "asks its questions on the terminal"},
	"account migrate":        {args: "me@host.example", does: external, why: "the other machine does not answer"},

	"link add":  {args: "mt --dir {home} -- msg muted", does: local},
	"link list": {},
	"link rm":   {args: "seeded --dir {home}", does: local},

	"config":              {},
	"config show":         {},
	"config get":          {args: "limit"},
	"config set":          {args: "badge Y", does: local},
	"config add-email":    {args: "me2@example.com", does: local},
	"config remove-email": {args: "me@example.com", does: local},
	"config emails":       {},
	"config unset":        {args: "browser", does: local},
	"config check":        {args: "--fix"},
	"config pull":         {args: "me@host.example", does: local | external, asks: true, why: "the other machine does not answer"},
	"config sync":         {args: "--init {home}/shared", does: local},
	"config machine add":  {args: "third --ssh me@third.example", does: local},
	"config machine set":  {args: "other --description X", does: local},
	"config machine rm":   {args: "other", does: local},
	"config machine list": {},
	"config llm test":     {why: "no model is configured"},

	"utils cache prune":       {args: "1"},
	"utils cache clear":       {args: "--yes", does: local},
	"utils cache repair":      {},
	"utils cache outlook-ids": {does: local, why: "only an Outlook account has it"},
	"utils color":             {},
	"utils doctor":            {does: server, why: gmailOnly},
	"utils doctor run":        {does: server, why: gmailOnly},
	"utils keys":              {},

	"ss":      {},
	"sb":      {does: server | local},
	"archive": {args: "{m1}", does: server | local},
	"version": {},
}

// aliasPrefixes are the hidden shortcuts and older spellings that hold the
// same command as another path, so its row covers both.
var aliasPrefixes = map[string]string{
	"tools": "utils", "cache": "utils cache", "color": "utils color", "doctor": "utils doctor",
	"last": "msg last", "send": "msg send", "show": "msg show", "drafts": "msg drafts",
	"reply": "msg reply", "export": "msg export", "compose": "msg compose",
	"setup": "account setup", "migrate": "account migrate", "llm": "config llm",
	"wlist": "spam allow", "blist": "spam block",
	"completion": "utils completion", "manpage": "utils manpage",
}
