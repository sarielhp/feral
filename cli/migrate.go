package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mute"

	"github.com/sarielhp/clihelp"
)

// MigrateCmd returns the clihelp.Command for the migrate command.
func MigrateCmd(session *Session) clihelp.Command {
	return clihelp.Command{
		Name:            "migrate",
		Group:           "Setup",
		Description:     "Copy config and credentials via SSH.",
		LongDescription: "Copy configuration and credentials to a remote machine via SSH/SCP.",
		UsageLine:       "feral account migrate [user@]host",
		Parameters: []clihelp.Param{
			{Name: "[user@]host", Description: "Destination host, as [user@]host"},
		},
		Examples: []clihelp.Example{
			{Line: "feral account migrate myserver.local"},
			{Line: "feral account migrate user@myserver.local"},
		},
		Args: clihelp.ExactArgs(1),
		Run: func(ctx *clihelp.Context) error {
			return migrateRun(session, ctx.Args[0])
		},
	}
}

func resolveSSHTarget(target string) (string, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return "", fmt.Errorf("migrate: target cannot be empty")
	}
	if strings.HasPrefix(trimmed, "-") {
		return "", fmt.Errorf("migrate: invalid target %q: leading hyphens not permitted", target)
	}
	if strings.Count(trimmed, "@") > 1 {
		return "", fmt.Errorf("migrate: invalid target %q: multiple '@' not permitted", target)
	}
	if strings.ContainsAny(trimmed, " \t\n\r`$&;|<>(){}[]\\\"'") {
		return "", fmt.Errorf("migrate: invalid target %q: contains invalid characters", target)
	}

	userPart, host := parseTarget(trimmed)
	if strings.HasPrefix(userPart, "-") {
		return "", fmt.Errorf("migrate: invalid user %q: leading hyphens not permitted", userPart)
	}
	if strings.HasPrefix(host, "-") || host == "" {
		return "", fmt.Errorf("migrate: invalid host %q", host)
	}

	if userPart != "" {
		return fmt.Sprintf("%s@%s", userPart, host), nil
	}
	current, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("migrate: cannot determine current user: %w", err)
	}
	if current.Username == "root" {
		return "", fmt.Errorf("migrate: cannot use root as default user; specify user@host instead")
	}
	return fmt.Sprintf("%s@%s", current.Username, host), nil
}

// Enumerate the configured identities, never every file under accounts or
// every token matching a glob. An inactive account can still have files.
func collectMigrationFiles(configDir string, ops AccountOps) ([]string, error) {
	configPath := filepath.Join(configDir, "config.json")
	fc, err := cfg_g.LoadConfigFile(configPath)
	if err != nil {
		return nil, err
	}
	if err := checkTokenOwners(ops, configDir, *fc.Accounts); err != nil {
		return nil, err
	}
	candidates := []string{configPath, filepath.Join(configDir, "contacts.json")}
	parts := slices.Concat(cfg_g.SharedFiles[1:], []string{cfg_g.SignatureFile, mute.FileName})
	for _, acc := range *fc.Accounts {
		dir, err := cfg_g.AccountDirOnDisk(configDir, acc.Name)
		if err != nil {
			return nil, err
		}
		if err := checkMigrationDir(dir); err != nil {
			return nil, err
		}
		for _, name := range parts {
			candidates = append(candidates, filepath.Join(dir, name))
		}
		if strings.EqualFold(acc.Type, "gmail") {
			candidates = append(candidates, filepath.Join(configDir, "credentials.json"))
		}
		for _, p := range ops.TokenFiles(configDir, acc) {
			if !strings.HasSuffix(p, setAsideSuffix) {
				candidates = append(candidates, p)
			}
		}
	}
	return regularMigrationFiles(candidates)
}

func checkMigrationDir(dir string) error {
	for _, path := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() {
			return fmt.Errorf("migrate: cannot verify directory %s", path)
		}
	}
	return nil
}

func regularMigrationFiles(candidates []string) ([]string, error) {
	var files []string
	for _, path := range candidates {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("migrate: %s is not a regular file", path)
		}
		if !slices.Contains(files, path) {
			files = append(files, path)
		}
	}
	return files, nil
}

// remoteConfigDirScript names the remote's configuration directory, relative
// to its home, the way cfg_g.ConfigDirIn does locally: feral's when it exists
// or the old one does not, else mail_cli's. Copying into a new feral directory
// beside a real mail_cli one would leave the remote with two, which every run
// there refuses.
var remoteConfigDirScript = fmt.Sprintf(
	"if [ -e .config/%[1]s ] || [ ! -d .config/%[2]s ]; then echo .config/%[1]s; else echo .config/%[2]s; fi",
	app.AppName, cfg_g.LegacyAppName)

// remoteConfigDir asks the remote which configuration directory it uses.
func remoteConfigDir(sshTarget string) (string, error) {
	// Through sh: the remote's login shell may be fish. The script holds no
	// single quote.
	cmd := exec.Command("ssh", "--", sshTarget, "sh -c '"+remoteConfigDirScript+"'")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("migrate: failed to find the remote config directory: %w", err)
	}
	dir := strings.TrimSpace(string(out))
	if dir != filepath.Join(".config", app.AppName) && dir != filepath.Join(".config", cfg_g.LegacyAppName) {
		return "", fmt.Errorf("migrate: unexpected answer from the remote: %q", dir)
	}
	return dir, nil
}

func copyFilesOverSSH(w io.Writer, sshTarget, configDir string, files []string) error {
	remoteDir, err := remoteConfigDir(sshTarget)
	if err != nil {
		return err
	}
	mkdir := []string{"--", sshTarget, "mkdir", "-p", remoteDir}
	for _, src := range files {
		rel, _ := filepath.Rel(configDir, filepath.Dir(src))
		if rel != "." && !slices.Contains(mkdir, remoteDir+"/"+rel) {
			mkdir = append(mkdir, remoteDir+"/"+filepath.ToSlash(rel))
		}
	}
	sshCmd := exec.Command("ssh", mkdir...)
	sshCmd.Stderr = os.Stderr
	if err := sshCmd.Run(); err != nil {
		return fmt.Errorf("migrate: failed to create remote config directory: %w", err)
	}

	for _, src := range files {
		rel, _ := filepath.Rel(configDir, src)
		dst := fmt.Sprintf("%s:%s/%s", sshTarget, remoteDir, rel)

		scpCmd := exec.Command("scp", "--", src, dst)
		scpCmd.Stderr = os.Stderr
		if err := scpCmd.Run(); err != nil {
			return fmt.Errorf("migrate: failed to copy %s: %w", rel, err)
		}
		fmt.Fprintf(w, "  ✓ %s\n", rel)
	}
	return nil
}

func migrateRun(session *Session, target string) error {
	if os.Geteuid() == 0 {
		return fmt.Errorf("migrate: refusing to run as root")
	}

	sshTarget, err := resolveSSHTarget(target)
	if err != nil {
		return err
	}

	if _, sshErr := exec.LookPath("ssh"); sshErr != nil {
		return fmt.Errorf("migrate: ssh not found in PATH")
	}
	if _, scpErr := exec.LookPath("scp"); scpErr != nil {
		return fmt.Errorf("migrate: scp not found in PATH")
	}

	configDir := session.Config.ConfigDir
	files, err := collectMigrationFiles(configDir, session.accounts())
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("migrate: no files found to copy in %s", configDir)
	}

	// Copying credentials to another machine is the opposite of read-only. It
	// used to run under --read-only and --dry-run alike.
	if session.Config.ReadOnly || session.Config.DryRun {
		fmt.Fprintf(session.out(), "[DRY-RUN] would copy %d file(s) to %s:~/.config/%s (or ~/.config/%s where only that exists):\n",
			len(files), sshTarget, app.AppName, cfg_g.LegacyAppName)
		for _, src := range files {
			rel, _ := filepath.Rel(configDir, src)
			fmt.Fprintf(session.out(), "  %s\n", rel)
		}
		return nil
	}
	if err := copyFilesOverSSH(session.out(), sshTarget, configDir, files); err != nil {
		return err
	}

	fmt.Fprintln(session.out())
	fmt.Fprintln(session.out(), "Migration complete. Run the following on the remote machine to verify:")
	fmt.Fprintf(session.out(), "  %s test\n", app.AppName)

	return nil
}

func parseTarget(raw string) (string, string) {
	if strings.Contains(raw, "@") {
		parts := strings.SplitN(raw, "@", 2)
		return parts[0], parts[1]
	}
	return "", raw
}
