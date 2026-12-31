package spam

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_g"
)

const bogofilterTimeout = 30 * time.Second

// TrainHam registers an email as legitimate (HAM) in the local Bogofilter database.
func TrainHam(emailBytes []byte) error {
	if cfg_g.LocalWritesForbidden() {
		return fmt.Errorf("bogofilter ham training: %w", cfg_g.ErrLocalWriteForbidden)
	}
	return trainBogofilter(emailBytes, "-n", "ham")
}

// TrainSpam registers an email as spam in the local Bogofilter database.
func TrainSpam(emailBytes []byte) error {
	return trainBogofilter(emailBytes, "-s", "spam")
}

// trainBogofilter feeds emailBytes to bogofilter with flag (-n for ham, -s for
// spam), naming the training kind in any error so the two callers stay distinct.
func trainBogofilter(emailBytes []byte, flag, kind string) error {
	ctx, cancel := context.WithTimeout(context.Background(), bogofilterTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bogofilter", flag)
	cmd.Stdin = bytes.NewReader(emailBytes)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf

	err := cmd.Run()
	if ctx.Err() != nil {
		return fmt.Errorf("bogofilter %s training timed out after %s", kind, bogofilterTimeout)
	}
	if err != nil {
		return fmt.Errorf("bogofilter %s training failed: %w (stderr: %s)", kind, err, strings.TrimSpace(errBuf.String()))
	}
	return nil
}

// ParseBogofilterOutput reads bogofilter -v's X-Bogosity verdict token
// (Spam, Ham or Unsure) and its spamicity score. The verdict is the header's
// token itself, never a substring of the whole output: only "Spam" is spam;
// "Unsure" (0.52 on an unknown token) and "Ham" are not.
func ParseBogofilterOutput(output string) (verdict string, score float32) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "X-Bogosity:") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, "X-Bogosity:"))
		if comma := strings.IndexByte(rest, ','); comma >= 0 {
			rest = rest[:comma]
		}
		verdict = strings.TrimSpace(rest)
		break
	}
	return verdict, parseSpamicity(output)
}

func parseSpamicity(output string) float32 {
	if idx := strings.Index(output, "spamicity="); idx != -1 {
		sub := output[idx+10:]
		if endIdx := strings.IndexAny(sub, ", \r\n"); endIdx != -1 {
			sub = sub[:endIdx]
		}
		if val, errParse := strconv.ParseFloat(strings.TrimSpace(sub), 64); errParse == nil {
			return float32(val)
		}
	}
	return 0.0
}

// CheckSpamScore evaluates an email with Bogofilter and returns its spam score and verdict.
func CheckSpamScore(emailBytes []byte) (float32, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), bogofilterTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bogofilter", "-v")
	cmd.Stdin = bytes.NewReader(emailBytes)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	runErr := cmd.Run()
	if ctx.Err() != nil {
		return 0, false, fmt.Errorf("bogofilter timed out after %s", bogofilterTimeout)
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			return 0, false, fmt.Errorf("running bogofilter: %w (stderr: %s)", runErr, strings.TrimSpace(errBuf.String()))
		}
	}

	outStr := outBuf.String()
	verdict, score := ParseBogofilterOutput(outStr)
	return score, verdict == "Spam", nil
}
