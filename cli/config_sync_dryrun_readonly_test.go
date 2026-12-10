package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
)

// `config sync` is refused under --read-only but previews under
// --dry-run (its own help, and AGENTS.md: "under --dry-run it takes no
// lock either"). cliBeforeRun folds --dry-run into ReadOnly=true as
// well, so gating on ReadOnly alone refuses the dry-run preview every
// real run asks for. The direct-call test for dry-run sync sets DryRun
// alone, a state no real --dry-run run is ever in; with both flags set
// (the real state) the command must still preview, as msg mute does
// with its ReadOnly && !DryRun gate.
func TestConfigSyncDryRunWithReadOnlyPreviews(t *testing.T) {
	gitEnv(t)
	bare := filepath.Join(t.TempDir(), "shared.git")
	git(t, filepath.Dir(bare), "init", "-q", "--bare", bare)
	h := newSyncHost(t, "a", bare, `{"format":1,"limit":50,"accounts":[]}`)
	// The state cliBeforeRun produces for --dry-run: both flags set.
	h.session.Config.ReadOnly = true
	h.session.Config.DryRun = true
	cfg_g.ForbidConfigWrites(true)

	flagSyncInit = h.clone
	err := runConfigSync(h.session, nil, nil)
	if err != nil {
		t.Fatalf("--dry-run config sync refused (%v); want the preview it documents", err)
	}
	if !strings.Contains(h.out.String(), "[DRY-RUN] Would sync with") {
		t.Errorf("report:\n%s\nwant a [DRY-RUN] preview", h.out)
	}
}
