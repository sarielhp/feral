package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

const (
	aliasRemoteTimeout   = 60 * time.Second
	aliasRemoteStdoutCap = 4 << 20
	aliasRemoteStderrCap = 64 << 10
	aliasRemoteStdinCap  = 4 << 20
	aliasRemoteWaitDelay = time.Second
)

// aliasRemote runs feral on m with args, feeding stdin; tests replace it.
var aliasRemote = sshAliasRemote

// sshAliasRemote runs one feral command on another machine over ssh, with
// batch mode, a 60 s deadline and hard caps on its input and output.
func sshAliasRemote(ctx context.Context, m cfg_g.Machine, args []string, stdin []byte) (stdout, stderr []byte, exitCode int, err error) {
	if err = validateAliasRemoteTarget(m); err != nil {
		return nil, nil, 0, err
	}
	if err = validateAliasRemoteArgs(args); err != nil {
		return nil, nil, 0, err
	}
	if len(stdin) > aliasRemoteStdinCap {
		return nil, nil, 0, fmt.Errorf("alias remote stdin is over %d bytes", aliasRemoteStdinCap)
	}
	runCtx, cancel := context.WithTimeout(ctx, aliasRemoteTimeout)
	defer cancel()
	script := aliasRemoteScript(m, args)
	cmd := exec.CommandContext(runCtx, "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "--", m.SSH, "sh -c '"+script+"'")
	cmd.Stdin = bytes.NewReader(stdin)
	outBuf := &aliasCapWriter{limit: aliasRemoteStdoutCap}
	errBuf := &aliasCapWriter{limit: aliasRemoteStderrCap}
	cmd.Stdout, cmd.Stderr = outBuf, errBuf
	// A helper ssh left behind (a ProxyCommand, a ControlPersist master) can
	// hold the output open: stop waiting for it soon after ssh itself is gone.
	cmd.WaitDelay = aliasRemoteWaitDelay
	runErr := cmd.Run()
	if errors.Is(runErr, exec.ErrWaitDelay) {
		runErr = nil // ssh itself exited with success
	}
	stdout, stderr = outBuf.buf.Bytes(), errBuf.buf.Bytes()
	if outBuf.exceeded {
		return stdout, stderr, 0, fmt.Errorf("alias remote stdout is over %d bytes", aliasRemoteStdoutCap)
	}
	if errBuf.exceeded {
		return stdout, stderr, 0, fmt.Errorf("alias remote stderr is over %d bytes", aliasRemoteStderrCap)
	}
	if runErr == nil {
		return stdout, stderr, 0, nil
	}
	if ctxErr := runCtx.Err(); ctxErr != nil {
		return stdout, stderr, 0, fmt.Errorf("alias remote: %w", ctxErr)
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return stdout, stderr, exitErr.ExitCode(), nil
	}
	return stdout, stderr, 0, runErr
}

func validateAliasRemoteTarget(m cfg_g.Machine) error {
	if err := cfg_g.ValidateMachineSSH(m.SSH); err != nil {
		return err
	}
	if err := cfg_g.ValidateMachineFeral(m.Feral); err != nil {
		return err
	}
	if m.SSH == "" {
		return errors.New("machine has no ssh target")
	}
	return nil
}

func validateAliasRemoteArgs(args []string) error {
	for _, arg := range args {
		if arg == "" || !isAliasRemoteArg(arg) {
			return fmt.Errorf("alias remote argument %q is not a command word", arg)
		}
	}
	return nil
}

func isAliasRemoteArg(s string) bool {
	for _, r := range s {
		if (r < 'a' || r > 'z') && r != '-' {
			return false
		}
	}
	return true
}

// aliasCapWriter keeps at most limit bytes and records an overrun instead of
// silently truncating.
type aliasCapWriter struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (w *aliasCapWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > w.limit {
		w.exceeded = true
		return 0, fmt.Errorf("output is over %d bytes", w.limit)
	}
	return w.buf.Write(p)
}

// aliasRemoteScript is the sh script run on m via ssh. It holds no single
// quote, because the remote login shell may be fish. It resolves feral once,
// checks it is executable, checks the remote configuration directory exists,
// checks the feral understands `contacts alias export`, and execs it.
func aliasRemoteScript(m cfg_g.Machine, args []string) string {
	var b strings.Builder
	b.WriteString(aliasRemoteFeralAssignment(m.Feral))
	b.WriteString(`[ -x "$f" ] || exit 4; `)
	fmt.Fprintf(&b, `d=$(%s) && cd "$d" || exit 3; `, remoteConfigDirScript)
	b.WriteString(`"$f" contacts alias export --help >/dev/null 2>&1 || exit 5; `)
	b.WriteString(`exec "$f"`)
	for _, arg := range args {
		fmt.Fprintf(&b, " %s", arg)
	}
	return b.String()
}

func aliasRemoteFeralAssignment(feral string) string {
	if feral == "" {
		return `f=$(command -v feral); [ -n "$f" ] || f="$HOME/bin/feral"; `
	}
	if strings.HasPrefix(feral, "~/") {
		feral = "$HOME/" + feral[2:]
	}
	return "f=" + feral + "; "
}

// aliasRemoteError maps a remote call's outcome to the message the user sees.
// An unknown non-zero exit code is the remote's stderr, with controls removed.
func aliasRemoteError(name string, stderr []byte, exitCode int, callErr error) error {
	if callErr != nil {
		return fmt.Errorf("%s: %w", name, callErr)
	}
	switch exitCode {
	case 0:
		return nil
	case 3:
		return fmt.Errorf("no feral configuration on %s", name)
	case 4:
		return fmt.Errorf("no feral found on %s (set its feral path with config machine set)", name)
	case 5:
		return fmt.Errorf("feral on %s is too old; update it", name)
	case 255:
		return fmt.Errorf("ssh to %s failed", name)
	default:
		msg := strings.TrimSpace(sanitizeAliasRemoteOutput(nil, stderr))
		if msg == "" {
			return fmt.Errorf("machine %s failed with exit code %d", name, exitCode)
		}
		return fmt.Errorf("%s: %s", name, msg)
	}
}

// sanitizeAliasRemoteOutput reports remote output safely: at most 64 KiB of
// stdout then stderr, valid UTF-8, no escape sequences and no controls but
// line breaks.
func sanitizeAliasRemoteOutput(stdout, stderr []byte) string {
	const maxBytes = 64 << 10
	combined := make([]byte, 0, maxBytes)
	for _, chunk := range [][]byte{stdout, stderr} {
		room := maxBytes - len(combined)
		if room <= 0 {
			break
		}
		if len(chunk) > room {
			chunk = chunk[:room]
		}
		combined = append(combined, chunk...)
	}
	s := strings.ToValidUTF8(string(combined), "")
	s = email.SanitizeText(s)
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
