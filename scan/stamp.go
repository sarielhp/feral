package scan

import (
	"context"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/sarielhp/feral/cfg_g"
)

// checksVersion changes whenever the checks themselves change -- a new
// heuristic, a different cutoff -- so evidence computed by an older binary is
// re-scanned rather than trusted.
const checksVersion = 2

// Stamp identifies everything a message's evidence depends on besides the
// message: bogofilter's database, the settings that decide a check, and the
// checks' own version. Evidence carrying another stamp is stale and the
// message is scanned again.
//
// Training changes the database and so the stamp, which is what makes a
// `spam learn` re-judge the rest of the mail instead of leaving every earlier
// verdict standing.
func Stamp(config *cfg_g.Config) uint32 {
	h := fnv.New32a()
	fmt.Fprintf(h, "v=%d|db=%d|cut=%g|pol=%t|lang=%s|bl=%s|wl=%s",
		checksVersion, filterVersion(), config.ScoreThreshold, config.BlockPolitical,
		normalizedList(config.AllowedLanguages), normalizedList(config.Blacklist), normalizedList(config.Whitelist))
	return h.Sum32()
}

// filterVersion identifies the filter the verdicts come from: 0 while it has
// not learned both kinds of mail, since then it gives none.
func filterVersion() int64 {
	if oneSided() {
		return 0
	}
	return wordlistModTime()
}

// sided is oneSided's last answer and the database it was asked about.
var sided struct {
	sync.Mutex
	path    string
	modTime int64
	answer  bool
}

// oneSided reports whether bogofilter's database holds spam only, good mail
// only, or nothing. It asks bogoutil once per change of the database; where
// that cannot say, the filter is taken as trained.
func oneSided() bool {
	path, modTime := wordlistPath(), wordlistModTime()
	if modTime == 0 {
		return false // no database: classifyWithBogofilter says so itself
	}
	sided.Lock()
	defer sided.Unlock()
	if sided.path == path && sided.modTime == modTime {
		return sided.answer
	}
	ctx, cancel := context.WithTimeout(context.Background(), bogofilterTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "bogoutil", "-w", path, ".MSG_COUNT").Output()
	if err != nil {
		return false
	}
	sided.path, sided.modTime, sided.answer = path, modTime, false
	for line := range strings.Lines(string(out)) {
		var token string
		var spam, good int
		if n, _ := fmt.Sscan(line, &token, &spam, &good); n == 3 && token == ".MSG_COUNT" {
			sided.answer = spam == 0 || good == 0
		}
	}
	return sided.answer
}

// wordlistPath is bogofilter's database, which it keeps in $BOGOFILTER_DIR,
// else ~/.bogofilter; empty when there is no home directory.
func wordlistPath() string {
	dir := os.Getenv("BOGOFILTER_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".bogofilter")
	}
	return filepath.Join(dir, "wordlist.db")
}

// wordlistModTime is when bogofilter's database last changed, or 0 when it
// cannot be found.
func wordlistModTime() int64 {
	fi, err := os.Stat(wordlistPath())
	if err != nil {
		return 0
	}
	return fi.ModTime().UnixNano()
}

func normalizedList(items []string) string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, strings.ToLower(strings.TrimSpace(it)))
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}
