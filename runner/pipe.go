package runner

import (
	"bytes"
	"fmt"
	"io"
	"net/mail"
	"os/exec"
	"strings"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/report"
)

// RunPipe pipes a message's content (raw, body-only, or headers-only) to an external command.
func RunPipe(out io.Writer, errOut io.Writer, config *cfg_g.Config, opts cli.PipeOptions, cmdArgs []string, rep report.Reporter) error {
	if len(cmdArgs) == 0 {
		return fmt.Errorf("pipe requires an external command to execute")
	}

	_, _, _, rawBytes, _, err := findMessageAcrossAccounts(config, opts.Account, opts.MessageID, rep)
	if err != nil {
		return err
	}

	payload, err := extractPipePayload(rawBytes, opts)
	if err != nil {
		return fmt.Errorf("extracting message payload: %w", err)
	}

	cmd, err := buildPipeCmd(cmdArgs)
	if err != nil {
		return err
	}
	if config.DryRun {
		report.Or(rep).Infof("[DRY-RUN] Would pipe %d bytes to %s; not run\n", len(payload), strings.Join(cmdArgs, " "))
		return nil
	}

	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stdout = out
	cmd.Stderr = errOut

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("command %q failed: %w", strings.Join(cmdArgs, " "), err)
	}
	return nil
}

func extractPipePayload(rawBytes []byte, opts cli.PipeOptions) ([]byte, error) {
	if opts.BodyOnly && opts.HeadersOnly {
		return nil, fmt.Errorf("choose either body or headers, not both")
	}
	if opts.BodyOnly {
		msg, err := mail.ReadMessage(bytes.NewReader(rawBytes))
		if err != nil {
			return nil, fmt.Errorf("parsing message for body extraction: %w", err)
		}
		text, err := email.ExtractPlainBodyText(msg)
		if err != nil {
			return nil, fmt.Errorf("extracting plain body text: %w", err)
		}
		return []byte(text), nil
	}

	if opts.HeadersOnly {
		return extractHeadersOnly(rawBytes), nil
	}

	return rawBytes, nil
}

func extractHeadersOnly(rawBytes []byte) []byte {
	// Stop at the first empty line, even if line endings change mid-message.
	for start := 0; start < len(rawBytes); {
		length := bytes.IndexByte(rawBytes[start:], '\n')
		if length < 0 {
			break
		}
		if length == 0 || (length == 1 && rawBytes[start] == '\r') {
			return rawBytes[:start+length+1]
		}
		start += length + 1
	}
	return rawBytes
}

func buildPipeCmd(cmdArgs []string) (*exec.Cmd, error) {
	if len(cmdArgs) == 0 {
		return nil, fmt.Errorf("empty command arguments")
	}
	if len(cmdArgs) == 1 && strings.ContainsAny(cmdArgs[0], " \t\n|&;<>()$`\\\"'") {
		return exec.Command("sh", "-c", cmdArgs[0]), nil
	}
	return exec.Command(cmdArgs[0], cmdArgs[1:]...), nil
}
