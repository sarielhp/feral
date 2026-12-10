package cli

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/browser"
)

// Guided Gmail credentials: the one-time Google Cloud setup every Gmail user
// does before the first sign-in, walked through by `account setup`.
//
// Google offers no API for creating a Desktop OAuth client, so the wizard
// cannot do it all. What it can: create the project and enable the APIs
// through gcloud when the user has it and agrees, open each console page with
// the project selected (printing the click path beside every link, so a moved
// page still leaves instructions), and pick up the JSON the console downloads.
//
// The gcloud path creates a real Cloud project, so it is offered only at a
// terminal, defaults to No, and is never taken under --read-only or
// --dry-run. Every outward effect goes through the seams below, which a test
// replaces.

// googleAPIs are the services feral calls: mail, contact suggestions and
// calendar invitations.
var googleAPIs = []string{"gmail.googleapis.com", "people.googleapis.com", "calendar-json.googleapis.com"}

// gmailSetupSeams are the program, browser and terminal the guide reaches.
type gmailSetupSeams struct {
	gcloudPath   func() (string, error)
	gcloud       func(args ...string) ([]byte, error)
	openURL      func(browserCmd, url string) error
	isTerminal   func() bool
	downloadsDir func() string
	now          func() time.Time
}

var gmailSetup = gmailSetupSeams{
	gcloudPath: func() (string, error) { return exec.LookPath("gcloud") },
	gcloud: func(args ...string) ([]byte, error) {
		return exec.Command("gcloud", args...).CombinedOutput()
	},
	openURL:      openInBrowser,
	isTerminal:   func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
	downloadsDir: defaultDownloadsDir,
	now:          time.Now,
}

// openInBrowser uses the configured browser, else the platform's.
func openInBrowser(browserCmd, url string) error {
	if browserCmd != "" && browser.OpenWith(browserCmd, url) == nil {
		return nil
	}
	return browser.Open(url)
}

// consolePage is one stop in the console, with how to reach it by hand.
type consolePage struct {
	url   string
	where string
}

// enableAPIPages are one page per API, in the form Google's Gmail quickstart
// links (apis/enableflow;apiid=), which documents an enable link for a single
// API, never for several joined.
func enableAPIPages() []consolePage {
	pages := make([]consolePage, 0, len(googleAPIs))
	for _, api := range googleAPIs {
		pages = append(pages, consolePage{
			url:   "https://console.cloud.google.com/apis/enableflow;apiid=" + api,
			where: "APIs & Services > Library > " + api + " > Enable",
		})
	}
	return pages
}

var (
	brandingPage = consolePage{"https://console.developers.google.com/auth/branding", "Menu > Google Auth platform > Branding"}
	audiencePage = consolePage{"https://console.developers.google.com/auth/audience", "Menu > Google Auth platform > Audience"}
	clientsPage  = consolePage{"https://console.developers.google.com/auth/clients", "Menu > Google Auth platform > Clients"}
)

// withProject selects the project on a console page, when one is known.
func (p consolePage) withProject(project string) string {
	if project == "" {
		return p.url
	}
	sep := "?"
	if strings.Contains(p.url, "?") {
		sep = "&"
	}
	return p.url + sep + "project=" + project
}

// credentialGuide is one walk through the console.
type credentialGuide struct {
	w       io.Writer
	session *Session
	project string
}

// visit prints a page and its click path, then opens it on the project.
func (g *credentialGuide) visit(p consolePage) {
	url := p.withProject(g.project)
	fmt.Fprintf(g.w, "    %s\n    (%s)\n", url, p.where)
	if err := gmailSetup.openURL(g.session.Config.Browser, url); err != nil {
		fmt.Fprintf(g.w, "%s Could not open a browser (%v); open the link above.\n", app.PrefixWarn, err)
	}
}

// guideGmailCredentials puts credentials.json in place, if it is missing.
// Skipping is allowed: the account is saved, and sign-in says what is missing.
func guideGmailCredentials(session *Session, configDir, address string) error {
	credPath := filepath.Join(configDir, "credentials.json")
	if _, err := os.Stat(credPath); err == nil {
		return nil
	}
	w := session.out()
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Gmail needs an OAuth client of your own (credentials.json), made once in")
	fmt.Fprintln(w, "Google Cloud and shared by every Gmail account you add. docs/setup/gmail.md")
	fmt.Fprintln(w, "has the steps.")
	if session.Config.DryRun {
		fmt.Fprintf(w, "%s --dry-run saves no credentials.json; run setup without it to make one.\n", app.PrefixInfo)
		return nil
	}
	if !gmailSetup.isTerminal() {
		promptCredentialsPath(w, credPath)
		return nil
	}
	if !promptYesNo("Set it up now, step by step?", true) {
		printCredentialsLater(w, credPath)
		return nil
	}
	g := &credentialGuide{w: w, session: session}
	started := gmailSetup.now()
	g.setUpProject()
	g.consentSteps(address)
	g.collectCredentials(credPath, started)
	return nil
}

// printCredentialsLater says how to finish without the guide.
func printCredentialsLater(w io.Writer, credPath string) {
	fmt.Fprintf(w, "  Later: save the Desktop client's JSON as %s,\n", credPath)
	fmt.Fprintln(w, "  then run `feral account login <name>`.")
}

// promptCredentialsPath is the scripted form: one path, or nothing.
func promptCredentialsPath(w io.Writer, credPath string) {
	path, err := promptUser("Path to downloaded credentials.json (Enter to skip)", "")
	if err != nil || strings.TrimSpace(path) == "" {
		return
	}
	if err := installCredentials(strings.TrimSpace(path), credPath); err != nil {
		fmt.Fprintf(w, "%s Could not install credentials.json: %v\n", app.PrefixWarn, err)
		return
	}
	fmt.Fprintf(w, "%s Saved credentials.json to %s\n", app.PrefixSuccess, credPath)
}

// setUpProject settles the project the console pages open on: one gcloud
// made, one the user names, or none (the console's current one).
func (g *credentialGuide) setUpProject() {
	fmt.Fprintln(g.w)
	fmt.Fprintln(g.w, "Step 1 of 4: a Google Cloud project with the Gmail, People and Calendar APIs.")
	project, enabled := g.projectByGcloud()
	if enabled {
		g.project = project
		return
	}
	if project == "" {
		fmt.Fprintln(g.w, "  Create a project (New Project in the project picker), then enable each API:")
	} else {
		fmt.Fprintf(g.w, "  Enable each API on project %s:\n", project)
	}
	g.project = project
	for _, page := range enableAPIPages() {
		g.visit(page)
	}
	if project != "" {
		return
	}
	answer, err := promptUser("  Project ID, as the console shows it (Enter if you do not know it)", "")
	if err == nil {
		g.project = strings.TrimSpace(answer)
	}
}

// projectByGcloud creates the project and enables the APIs, if gcloud is
// installed and signed in, the run may act, and the user says yes. It
// returns the project once created, even if enabling the APIs then failed.
func (g *credentialGuide) projectByGcloud() (project string, enabled bool) {
	if _, err := gmailSetup.gcloudPath(); err != nil {
		return "", false
	}
	if g.session.Config.ReadOnly {
		fmt.Fprintln(g.w, "  gcloud is installed, but --read-only creates nothing; using the console.")
		return "", false
	}
	out, err := gmailSetup.gcloud("auth", "list", "--filter=status:ACTIVE", "--format=value(account)")
	active := strings.TrimSpace(string(out))
	if err != nil || active == "" {
		fmt.Fprintln(g.w, "  gcloud is installed but not signed in (run `gcloud auth login` to use it next time).")
		return "", false
	}
	project = newProjectID()
	enable := append(append([]string{"services", "enable"}, googleAPIs...), "--project="+project)
	fmt.Fprintf(g.w, "  gcloud is signed in as %s. It can run:\n", active)
	fmt.Fprintf(g.w, "    gcloud projects create %s --name=feral\n", project)
	fmt.Fprintf(g.w, "    gcloud %s\n", strings.Join(enable, " "))
	if !promptYesNo("  Create this project with gcloud?", false) {
		return "", false
	}
	if !g.runGcloud("projects", "create", project, "--name=feral") {
		return "", false
	}
	if !g.runGcloud(enable...) {
		return project, false
	}
	fmt.Fprintf(g.w, "%s Project %s created, APIs enabled.\n", app.PrefixSuccess, project)
	return project, true
}

// runGcloud runs one gcloud command and reports a failure with its output.
func (g *credentialGuide) runGcloud(args ...string) bool {
	out, err := gmailSetup.gcloud(args...)
	if err == nil {
		return true
	}
	fmt.Fprintf(g.w, "%s gcloud %s %s failed: %v\n%s\n", app.PrefixWarn, args[0], args[1], err, strings.TrimSpace(string(out)))
	fmt.Fprintln(g.w, "  Continuing in the console.")
	return false
}

// newProjectID is a fresh project ID: Google wants 6-30 characters, lower
// case letters, digits and hyphens, starting with a letter, unique worldwide.
func newProjectID() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "feral-" + string(b)
}

// consentSteps covers what no API does: the consent screen, and publishing
// it, without which Google expires the sign-in every seven days.
func (g *credentialGuide) consentSteps(address string) {
	fmt.Fprintln(g.w)
	fmt.Fprintln(g.w, "Step 2 of 4: the consent screen. Click Get started and enter:")
	fmt.Fprintln(g.w, "    App name: feral")
	fmt.Fprintf(g.w, "    User support email and contact email: %s\n", address)
	fmt.Fprintln(g.w, "    Audience: External")
	g.visit(brandingPage)
	_, _ = promptUser("  Press Enter when it is saved", "")

	fmt.Fprintln(g.w)
	fmt.Fprintln(g.w, "Step 3 of 4: publish it. Under Publishing status click Publish app.")
	fmt.Fprintln(g.w, "  Left in Testing, Google ends the sign-in after 7 days and you must log in")
	fmt.Fprintln(g.w, "  again every week. Google's verification is not needed for your own use; at")
	fmt.Fprintln(g.w, "  sign-in it warns the app is unverified: Advanced > Go to feral.")
	g.visit(audiencePage)
	_, _ = promptUser("  Press Enter when it is published", "")
}

// collectCredentials has the user create the Desktop client, then finds the
// JSON the console downloaded.
func (g *credentialGuide) collectCredentials(credPath string, started time.Time) {
	fmt.Fprintln(g.w)
	fmt.Fprintln(g.w, "Step 4 of 4: the client. Click Create client, choose Application type")
	fmt.Fprintln(g.w, "  Desktop app, name it feral, click Create, then Download JSON in the dialog.")
	g.visit(clientsPage)
	dir := gmailSetup.downloadsDir()
	for range 5 {
		answer, err := promptUser("  Press Enter once it is downloaded, type its path, or s to skip", "")
		if err != nil || strings.EqualFold(strings.TrimSpace(answer), "s") {
			break
		}
		src := strings.TrimSpace(answer)
		if src == "" {
			src, err = findDownloadedCredentials(dir, started)
			if err != nil {
				fmt.Fprintf(g.w, "%s %v\n", app.PrefixWarn, err)
				continue
			}
		}
		if confirmAndInstall(g.w, src, credPath) {
			return
		}
	}
	printCredentialsLater(g.w, credPath)
}

// confirmAndInstall shows which project the file belongs to and installs it.
func confirmAndInstall(w io.Writer, src, credPath string) bool {
	data, err := os.ReadFile(src)
	if err != nil {
		fmt.Fprintf(w, "%s %v\n", app.PrefixWarn, err)
		return false
	}
	client, err := checkClientSecret(data)
	if err != nil {
		fmt.Fprintf(w, "%s %s: %v\n", app.PrefixWarn, src, err)
		return false
	}
	if !promptYesNo(fmt.Sprintf("  Use %s (project %s)?", src, client.ProjectID), true) {
		return false
	}
	if err := installCredentials(src, credPath); err != nil {
		fmt.Fprintf(w, "%s %v\n", app.PrefixWarn, err)
		return false
	}
	fmt.Fprintf(w, "%s Saved credentials.json to %s\n", app.PrefixSuccess, credPath)
	fmt.Fprintf(w, "  %s holds the client secret; you may delete it.\n", src)
	return true
}

// oauthClientFile is the part of a downloaded client_secret JSON we check.
type oauthClientFile struct {
	Installed *oauthClient `json:"installed"`
	Web       *oauthClient `json:"web"`
}

type oauthClient struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	ProjectID    string `json:"project_id"`
}

// checkClientSecret accepts a Desktop app client and nothing else: a Web
// client's redirect rules do not fit a sign-in on this machine.
func checkClientSecret(data []byte) (*oauthClient, error) {
	var f oauthClientFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("not an OAuth client file: %w", err)
	}
	if f.Installed == nil && f.Web != nil {
		return nil, errors.New("this is a Web application client; create a Desktop app client instead")
	}
	if f.Installed == nil {
		return nil, errors.New("not an OAuth client file (no \"installed\" client)")
	}
	if !strings.HasSuffix(f.Installed.ClientID, ".apps.googleusercontent.com") || f.Installed.ClientSecret == "" {
		return nil, errors.New("the client has no Google client ID or secret")
	}
	return f.Installed, nil
}

// installCredentials copies a checked client file into place, readable only
// by the user. It never replaces a credentials.json that is already there.
func installCredentials(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if _, err = checkClientSecret(data); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(dst)
		return err
	}
	return f.Close()
}

// findDownloadedCredentials is the newest client_secret*.json in dir that
// appeared after the guide started, so an old download is never picked up.
func findDownloadedCredentials(dir string, since time.Time) (string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "client_secret*.json"))
	if err != nil {
		return "", err
	}
	newest, newestTime := "", since
	for _, m := range matches {
		info, statErr := os.Stat(m)
		if statErr != nil || !info.Mode().IsRegular() || !info.ModTime().After(newestTime) {
			continue
		}
		newest, newestTime = m, info.ModTime()
	}
	if newest == "" {
		return "", fmt.Errorf("no new client_secret*.json in %s; type the file's path instead", dir)
	}
	return newest, nil
}

// defaultDownloadsDir is where the browser saves the console's JSON:
// $XDG_DOWNLOAD_DIR if the environment has it, else the XDG_DOWNLOAD_DIR line
// of user-dirs.dirs -- where desktops keep it, a renamed or translated folder
// included; the environment rarely has it -- else ~/Downloads.
func defaultDownloadsDir() string {
	if dir := os.Getenv("XDG_DOWNLOAD_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	if data, readErr := os.ReadFile(filepath.Join(configHome, "user-dirs.dirs")); readErr == nil {
		if dir := userDirsDownload(string(data), home); dir != "" {
			return dir
		}
	}
	return filepath.Join(home, "Downloads")
}

// userDirsDownload is the XDG_DOWNLOAD_DIR of a user-dirs.dirs file: a quoted
// value, absolute or starting with $HOME. "" when the file has none, or names
// the home directory itself, which is how the file disables a directory.
func userDirsDownload(dirs, home string) string {
	for _, line := range strings.Split(dirs, "\n") {
		value, found := strings.CutPrefix(strings.TrimSpace(line), "XDG_DOWNLOAD_DIR=")
		if !found {
			continue
		}
		value = strings.Trim(value, `"`)
		if rest, underHome := strings.CutPrefix(value, "$HOME"); underHome {
			value = home + rest
		}
		value = filepath.Clean(value)
		if !filepath.IsAbs(value) || value == filepath.Clean(home) {
			return ""
		}
		return value
	}
	return ""
}
