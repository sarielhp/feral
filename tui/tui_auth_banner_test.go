package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
)

func authBannerModel(t *testing.T, err error) *tuiModel {
	t.Helper()
	cfg := &cfg_g.Config{
		Paths:           cfg_g.Paths{CacheRoot: t.TempDir()},
		AccountCache:    cachedir.At(t.TempDir()),
		Accounts:        []cfg_acc.AccountConfig{{Name: "work", Type: "outlook"}},
		SelectedAccount: "work",
	}
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	m.width, m.height = 160, 30
	m.err, m.showError = err, true
	return m
}

// An expired sign-in used to show the generic banner -- "Press R to retry" --
// so the 'L' that signs in from inside the TUI was never discovered.
func TestErrorBannerOffersSignInForAuthErrors(t *testing.T) {
	authErr := fmt.Errorf("fetch: %w: run `feral account login work` from a terminal",
		mailclient.ErrInteractiveAuthRequired)
	banner := renderErrorBanner(authBannerModel(t, authErr))
	if !strings.Contains(banner, "Press L to sign in") || !strings.Contains(banner, "work") {
		t.Errorf("auth banner does not offer sign-in for the account: %q", banner)
	}

	plain := renderErrorBanner(authBannerModel(t, errors.New("connection refused")))
	if strings.Contains(plain, "Press L") || !strings.Contains(plain, "Press R to retry") {
		t.Errorf("an ordinary error got the sign-in banner: %q", plain)
	}
}

// The warning glyph in the error banner is two cells in lipgloss and the
// terminal; cutting the banner at 40, 60 and 80 columns must keep the
// ellipsis and leave a line exactly the screen's width.
func TestErrorBannerEndsInEllipsisAtNarrowWidths(t *testing.T) {
	for _, width := range []int{40, 60, 80} {
		m := authBannerModel(t, errors.New(strings.Repeat("something failed. ", 12)))
		m.width = width
		plain := ansi.Strip(renderErrorBanner(m))
		if got := ansi.StringWidth(plain); got != width {
			t.Errorf("width %d: banner is %d cells: %q", width, got, plain)
		}
		if got := terminal.Cells(plain); got != width {
			t.Errorf("width %d: terminal.Cells = %d: %q", width, got, plain)
		}
		if !strings.HasSuffix(plain, "…") {
			t.Errorf("width %d: banner does not end in an ellipsis: %q", width, plain)
		}
	}
}

// 'L' on the sign-in banner runs `account login` for the current account; on
// any other error it is not consumed as a login.
func TestLOnAuthBannerStartsLogin(t *testing.T) {
	m := authBannerModel(t, mailclient.ErrInteractiveAuthRequired)
	_, cmd, handled := m.handleAuthErrorLogin("L")
	if !handled || cmd == nil || m.showError {
		t.Fatalf("L on an auth error: handled=%v cmd=%v showError=%v", handled, cmd != nil, m.showError)
	}

	other := authBannerModel(t, errors.New("connection refused"))
	if _, _, handled := other.handleAuthErrorLogin("L"); handled {
		t.Error("L on an ordinary error was taken as a login")
	}
}
