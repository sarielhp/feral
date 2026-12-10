package scan

import (
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/spam"
	"log/slog"
)

// TrainHamLocally trains Bogofilter that the given message is legitimate (HAM).
// Under --dry-run it does not: bogofilter training writes the wordlist
// database, which is not a re-derivable cache fact, and the decorator
// cannot see this exec.
func TrainHamLocally(id email.ID, emailBytes []byte, config *cfg_g.Config) {
	if config != nil && config.DryRun {
		return
	}
	if err := spam.TrainHam(emailBytes); err != nil {
		slog.Warn("Failed to run bogofilter HAM training", slog.String("message_id", string(id)), slog.String("error", err.Error()))
	} else {
		slog.Info("Trained bogofilter that whitelisted sender address is HAM", slog.String("message_id", string(id)))
	}
}
