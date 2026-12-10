package runner

import (
	"errors"
	"strings"
	"testing"

	gcal "github.com/sarielhp/feral/calendar/google"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
)

const readOnlyAccountICS = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:ro-1@example.com\r\n" +
	"SUMMARY:Read-only probe\r\nDTSTART:20260901T140000Z\r\nDTEND:20260901T150000Z\r\n" +
	"END:VEVENT\r\nEND:VCALENDAR\r\n"

// Calendar writes never pass through the mail client, so they carry their
// own guard. That guard must also refuse when the calendar-manager account
// itself is marked read-only, not only under the session flags.
func TestCalendarAddICSOnReadOnlyAccountRefused(t *testing.T) {
	cfgDir := t.TempDir()
	config := &cfg_g.Config{
		SelectedAccount: "work",
		Accounts: []cfg_acc.AccountConfig{
			{Name: "work", Type: "gmail", Username: "w@example.com", ReadOnly: true, CalendarManager: true},
		},
	}
	config.ConfigDir = cfgDir
	config.CacheRoot = t.TempDir()

	_, _, err := (CalendarService{Rep: report.Discard()}).AddICS(config, []byte(readOnlyAccountICS))
	if !errors.Is(err, gcal.ErrCalendarWriteBlocked) &&
		(err == nil || !strings.Contains(err.Error(), "blocked") && !strings.Contains(err.Error(), "read-only")) {
		t.Errorf("calendar write through a read-only calendar-manager account: err = %v; want a calendar-write refusal", err)
	}
}
