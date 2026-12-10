package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
)

const desktopClientJSON = `{"installed":{"client_id":"123-abc.apps.googleusercontent.com","project_id":"feral-test01","client_secret":"s3cret","redirect_uris":["http://localhost"]}}`

// gmailSetupFake replaces every outward effect of the guide. gcloud fails the
// test unless the test installs its own, so no test can create a project.
type gmailSetupFake struct {
	gcloudCalls [][]string
	opened      []string
	browsers    []string
	downloads   string
}

// init makes the package default fail loudly: a test that reaches the guide
// without installing the fake must not run gcloud or open a browser.
func init() {
	gmailSetup.gcloudPath = func() (string, error) { return "", os.ErrNotExist }
	gmailSetup.gcloud = func(args ...string) ([]byte, error) { panic(fmt.Sprintf("test ran gcloud %v", args)) }
	gmailSetup.openURL = func(_, url string) error { panic("test opened " + url) }
	gmailSetup.downloadsDir = func() string { panic("test read the downloads directory") }
}

func installGmailSetupFake(t *testing.T, terminal bool, start time.Time) *gmailSetupFake {
	t.Helper()
	fake := &gmailSetupFake{downloads: t.TempDir()}
	old := gmailSetup
	t.Cleanup(func() { gmailSetup = old })
	gmailSetup = gmailSetupSeams{
		gcloudPath: func() (string, error) { return "", os.ErrNotExist },
		gcloud: func(args ...string) ([]byte, error) {
			t.Fatalf("gcloud called unexpectedly: %v", args)
			return nil, nil
		},
		openURL: func(browserCmd, url string) error {
			fake.browsers = append(fake.browsers, browserCmd)
			fake.opened = append(fake.opened, url)
			return nil
		},
		isTerminal:   func() bool { return terminal },
		downloadsDir: func() string { return fake.downloads },
		now:          func() time.Time { return start },
	}
	return fake
}

// feedStdin answers the prompts with input.
func feedStdin(t *testing.T, input string) {
	t.Helper()
	old := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; _ = r.Close() })
	go func() {
		defer w.Close()
		_, _ = w.WriteString(input)
	}()
}

func writeDownload(t *testing.T, dir, name, content string, mtime time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return path
}

func guideSession(dir string) *Session {
	return &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: dir}}}
}

func TestCheckClientSecret(t *testing.T) {
	tests := []struct {
		name, data, wantErr string
	}{
		{"desktop client", desktopClientJSON, ""},
		{"web client", `{"web":{"client_id":"1.apps.googleusercontent.com","client_secret":"x"}}`, "Desktop app"},
		{"not json", `hello`, "not an OAuth client file"},
		{"no client", `{"type":"service_account"}`, "no \"installed\" client"},
		{"foreign id", `{"installed":{"client_id":"abc","client_secret":"x"}}`, "no Google client ID"},
		{"no secret", `{"installed":{"client_id":"1.apps.googleusercontent.com"}}`, "no Google client ID"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, err := checkClientSecret([]byte(tc.data))
			if tc.wantErr == "" {
				if err != nil || client.ProjectID != "feral-test01" {
					t.Fatalf("checkClientSecret = %+v, %v; want the desktop client", client, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestFindDownloadedCredentials_TakesOnlyANewDownload(t *testing.T) {
	dir := t.TempDir()
	start := time.Now().Add(-time.Hour)
	writeDownload(t, dir, "client_secret_old.json", desktopClientJSON, start.Add(-time.Minute))
	writeDownload(t, dir, "notes.json", "{}", start.Add(time.Minute))

	if _, err := findDownloadedCredentials(dir, start); err == nil {
		t.Fatal("a download older than the guide was picked up")
	}
	writeDownload(t, dir, "client_secret_a.json", desktopClientJSON, start.Add(time.Minute))
	newest := writeDownload(t, dir, "client_secret_b.json", desktopClientJSON, start.Add(2*time.Minute))
	got, err := findDownloadedCredentials(dir, start)
	if err != nil || got != newest {
		t.Fatalf("findDownloadedCredentials = %q, %v; want %q", got, err, newest)
	}
}

func TestInstallCredentials_PrivateAndNeverReplaces(t *testing.T) {
	dir := t.TempDir()
	src := writeDownload(t, dir, "client_secret.json", desktopClientJSON, time.Now())
	dst := filepath.Join(dir, "credentials.json")

	if err := installCredentials(src, dst); err != nil {
		t.Fatalf("installCredentials: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credentials.json mode = %v, %v; want 0600", info.Mode().Perm(), err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Errorf("the download was removed: %v", err)
	}
	if err := installCredentials(src, dst); err == nil {
		t.Error("an existing credentials.json was replaced")
	}

	web := writeDownload(t, dir, "web.json", `{"web":{"client_id":"1.apps.googleusercontent.com","client_secret":"x"}}`, time.Now())
	other := filepath.Join(dir, "other.json")
	if err := installCredentials(web, other); err == nil {
		t.Error("a Web client was installed")
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Errorf("a refused client left a file behind: %v", err)
	}
}

// Piped answers keep their old meaning: one path, or nothing.
func TestGuideGmailCredentials_ScriptedTakesOnePath(t *testing.T) {
	dir := t.TempDir()
	fake := installGmailSetupFake(t, false, time.Now())
	src := writeDownload(t, fake.downloads, "client_secret.json", desktopClientJSON, time.Now())
	feedStdin(t, src+"\n")

	if err := guideGmailCredentials(guideSession(dir), dir, "me@example.com"); err != nil {
		t.Fatalf("guideGmailCredentials: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "credentials.json")); err != nil {
		t.Fatalf("credentials.json not installed: %v", err)
	}
	if len(fake.opened) != 0 {
		t.Errorf("a scripted run opened %v", fake.opened)
	}
}

func TestGuideGmailCredentials_GcloudCreatesProjectAndPicksUpDownload(t *testing.T) {
	dir := t.TempDir()
	start := time.Now().Add(-time.Minute)
	fake := installGmailSetupFake(t, true, start)
	gmailSetup.gcloudPath = func() (string, error) { return "/usr/bin/gcloud", nil }
	gmailSetup.gcloud = func(args ...string) ([]byte, error) {
		fake.gcloudCalls = append(fake.gcloudCalls, args)
		if args[0] == "auth" {
			return []byte("me@example.com\n"), nil
		}
		return nil, nil
	}
	writeDownload(t, fake.downloads, "client_secret_x.json", desktopClientJSON, time.Now())
	// set up now, create with gcloud, consent saved, published, downloaded, use it
	feedStdin(t, "y\ny\n\n\n\ny\n")

	if err := guideGmailCredentials(guideSession(dir), dir, "me@example.com"); err != nil {
		t.Fatalf("guideGmailCredentials: %v", err)
	}
	if len(fake.gcloudCalls) != 3 || fake.gcloudCalls[1][0] != "projects" || fake.gcloudCalls[2][0] != "services" {
		t.Fatalf("gcloud calls = %v; want auth list, projects create, services enable", fake.gcloudCalls)
	}
	project := fake.gcloudCalls[1][2]
	if !slices.Contains(fake.gcloudCalls[2], "--project="+project) {
		t.Errorf("services enable %v is not on project %s", fake.gcloudCalls[2], project)
	}
	if len(fake.opened) != 3 {
		t.Fatalf("opened %v; want branding, audience and clients", fake.opened)
	}
	for _, url := range fake.opened {
		if !strings.HasSuffix(url, "?project="+project) {
			t.Errorf("%s does not select project %s", url, project)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "credentials.json")); err != nil {
		t.Fatalf("credentials.json not installed: %v", err)
	}
}

// Creating a Cloud project is the default only when the user says so.
func TestGuideGmailCredentials_GcloudDefaultsToNo(t *testing.T) {
	dir := t.TempDir()
	fake := installGmailSetupFake(t, true, time.Now())
	gmailSetup.gcloudPath = func() (string, error) { return "/usr/bin/gcloud", nil }
	gmailSetup.gcloud = func(args ...string) ([]byte, error) {
		fake.gcloudCalls = append(fake.gcloudCalls, args)
		if args[0] != "auth" {
			t.Fatalf("gcloud %v ran without a yes", args)
		}
		return []byte("me@example.com\n"), nil
	}
	// set up now, Enter at the gcloud question, no project ID, then skip
	feedStdin(t, "y\n\n\n\n\ns\n")

	if err := guideGmailCredentials(guideSession(dir), dir, "me@example.com"); err != nil {
		t.Fatalf("guideGmailCredentials: %v", err)
	}
	if len(fake.opened) < 3 {
		t.Fatalf("opened %v; want the three API pages first", fake.opened)
	}
	for i, api := range googleAPIs {
		if fake.opened[i] != "https://console.cloud.google.com/apis/enableflow;apiid="+api {
			t.Errorf("page %d = %s; want the enable page of %s", i, fake.opened[i], api)
		}
	}
}

func TestGuideGmailCredentials_DryRunCreatesAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	fake := installGmailSetupFake(t, true, time.Now().Add(-time.Minute))
	gmailSetup.gcloudPath = func() (string, error) { return "/usr/bin/gcloud", nil }
	writeDownload(t, fake.downloads, "client_secret_x.json", desktopClientJSON, time.Now())
	session := guideSession(dir)
	session.Config.DryRun = true
	feedStdin(t, "")

	if err := guideGmailCredentials(session, dir, "me@example.com"); err != nil {
		t.Fatalf("guideGmailCredentials: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "credentials.json")); !os.IsNotExist(err) {
		t.Errorf("--dry-run wrote credentials.json: %v", err)
	}
	if len(fake.opened) != 0 {
		t.Errorf("--dry-run walked the console: %v", fake.opened)
	}
}

func TestGuideGmailCredentials_ExistingCredentialsAskNothing(t *testing.T) {
	dir := t.TempDir()
	fake := installGmailSetupFake(t, true, time.Now())
	writeDownload(t, dir, "credentials.json", desktopClientJSON, time.Now())

	if err := guideGmailCredentials(guideSession(dir), dir, "me@example.com"); err != nil {
		t.Fatalf("guideGmailCredentials: %v", err)
	}
	if len(fake.opened) != 0 {
		t.Errorf("opened %v with credentials.json already in place", fake.opened)
	}
}

// A project gcloud created is kept when enabling the APIs fails: the console
// pages open on it, never on whatever project the console had selected.
func TestGuideGmailCredentials_KeepsProjectWhenEnablingFails(t *testing.T) {
	dir := t.TempDir()
	fake := installGmailSetupFake(t, true, time.Now())
	gmailSetup.gcloudPath = func() (string, error) { return "/usr/bin/gcloud", nil }
	gmailSetup.gcloud = func(args ...string) ([]byte, error) {
		fake.gcloudCalls = append(fake.gcloudCalls, args)
		switch args[0] {
		case "auth":
			return []byte("me@example.com\n"), nil
		case "services":
			return []byte("PERMISSION_DENIED"), os.ErrPermission
		}
		return nil, nil
	}
	session := guideSession(dir)
	session.Config.Browser = "my-browser"
	// set up now, create with gcloud, consent saved, published, skip
	feedStdin(t, "y\ny\n\n\ns\n")

	if err := guideGmailCredentials(session, dir, "me@example.com"); err != nil {
		t.Fatalf("guideGmailCredentials: %v", err)
	}
	project := fake.gcloudCalls[1][2]
	if len(fake.opened) != 6 {
		t.Fatalf("opened %v; want three API pages, branding, audience, clients", fake.opened)
	}
	for _, url := range fake.opened {
		if !strings.HasSuffix(url, "project="+project) {
			t.Errorf("%s does not select the created project %s", url, project)
		}
	}
	for _, b := range fake.browsers {
		if b != "my-browser" {
			t.Errorf("opened with %q, not the configured browser", b)
		}
	}
}

// Desktops keep the download directory in user-dirs.dirs, a renamed or
// translated folder included; the environment rarely has it.
func TestUserDirsDownload(t *testing.T) {
	home := "/home/u"
	tests := []struct{ name, dirs, want string }{
		{"under home", "# comment\nXDG_DESKTOP_DIR=\"$HOME/Desktop\"\nXDG_DOWNLOAD_DIR=\"$HOME/Téléchargements\"\n", "/home/u/Téléchargements"},
		{"absolute", `XDG_DOWNLOAD_DIR="/data/dl"`, "/data/dl"},
		{"disabled", `XDG_DOWNLOAD_DIR="$HOME/"`, ""},
		{"relative is invalid", `XDG_DOWNLOAD_DIR="dl"`, ""},
		{"absent", `XDG_MUSIC_DIR="$HOME/Music"`, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := userDirsDownload(tc.dirs, home); got != tc.want {
				t.Errorf("userDirsDownload = %q, want %q", got, tc.want)
			}
		})
	}
}

// The guide writes through the session, as every command does, not to the
// process's stdout.
func TestGuideGmailCredentials_WritesThroughTheSession(t *testing.T) {
	dir := t.TempDir()
	installGmailSetupFake(t, false, time.Now())
	feedStdin(t, "\n")
	var out strings.Builder
	session := guideSession(dir)
	session.Out = &out

	if err := guideGmailCredentials(session, dir, "me@example.com"); err != nil {
		t.Fatalf("guideGmailCredentials: %v", err)
	}
	if !strings.Contains(out.String(), "OAuth client of your own") {
		t.Errorf("the session's writer got %q", out.String())
	}
}
