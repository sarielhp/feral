package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/contactsui"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/report"
)

// ContactService implements cli.ContactOps to manage local contacts and aliases.
type ContactService struct {
	Rep report.Reporter
	Out io.Writer
}

func (s ContactService) out() io.Writer {
	if s.Out != nil {
		return s.Out
	}
	return os.Stdout
}

func (s ContactService) rep() report.Reporter {
	return report.Or(s.Rep)
}

// loadContactBook reads the contact book at config's default path.
func loadContactBook(config *cfg_g.Config) (*contacts.Book, error) {
	return contacts.LoadBook(contacts.DefaultPath(config))
}

// printContacts loads the contact book and prints the table produced by
// selectRows, which picks the rows to show: Filter for a plain listing, Search
// for a field query.
func (s ContactService) printContacts(config *cfg_g.Config, selectRows func(*contacts.Book, string) []contacts.Contact, arg string) error {
	book, err := loadContactBook(config)
	if err != nil {
		return err
	}
	return contacts.FormatTable(s.out(), selectRows(book, arg))
}

// List displays stored contacts matching an optional filter.
func (s ContactService) List(config *cfg_g.Config, filter string) error {
	return s.printContacts(config, contacts.Filter, filter)
}

// Search queries stored contacts across all fields.
func (s ContactService) Search(config *cfg_g.Config, query string) error {
	return s.printContacts(config, contacts.Search, query)
}

// Lookup prints, in full, the contacts and harvested addresses best
// matching query, at most limit of them (all for zero or less), and says how
// many more matched.
func (s ContactService) Lookup(config *cfg_g.Config, query string, limit int) error {
	book, history, err := contactStore(config).Load()
	if err != nil {
		return err
	}
	shown, total := contacts.Lookup(book, history, query, limit)
	if total == 0 {
		fmt.Fprintf(s.out(), "No contacts match %q.\n", query)
		return nil
	}
	contacts.FormatCards(s.out(), shown)
	if total > len(shown) {
		s.rep().Infof("%d of %d matches shown; -a shows them all, -n N shows N.\n", len(shown), total)
	}
	return nil
}

// Check reports what is wrong in the contact book and, with fix, repairs
// what it can, under the book's lock. Under --read-only or --dry-run the
// repairs are worked out in memory and reported, and nothing is saved.
func (s ContactService) Check(config *cfg_g.Config, fix bool) error {
	path := contacts.DefaultPath(config)
	book, err := contacts.LoadBook(path)
	if err != nil {
		return err
	}
	problems := contacts.Check(book)
	if !fix || !slices.ContainsFunc(problems, contacts.Problem.Fixable) {
		outcomes := make([]contacts.Outcome, len(problems))
		for i, p := range problems {
			outcomes[i] = contacts.Outcome{Problem: p}
		}
		contacts.FormatCheck(s.out(), outcomes, contacts.CheckReport)
		return nil
	}
	if config != nil && (config.ReadOnly || config.DryRun) {
		contacts.FormatCheck(s.out(), contacts.Fix(book), contacts.CheckPreview)
		return nil
	}
	var outcomes []contacts.Outcome
	if _, err := contacts.Update(path, func(b *contacts.Book) error {
		outcomes = contacts.Fix(b)
		return nil
	}); err != nil {
		return err
	}
	contacts.FormatCheck(s.out(), outcomes, contacts.CheckApplied)
	return nil
}

// ImportMutt parses a Mutt alias file and updates mutt contacts in the book.
func (s ContactService) ImportMutt(config *cfg_g.Config, customPath string) error {
	targetPath := customPath
	if targetPath == "" && config != nil {
		targetPath = config.Paths.MuttAliases
	}
	if targetPath == "" {
		return fmt.Errorf("no mutt alias file specified: provide a path or run 'feral config set paths.mutt_aliases <path>'")
	}

	newContacts, err := contacts.ParseMuttFile(targetPath)
	if err != nil {
		return err
	}

	bookPath := contacts.DefaultPath(config)
	if localWritesDryRun(config) {
		s.rep().Infof("[DRY-RUN] Would import %d contacts from %s into %s; nothing written\n", len(newContacts), targetPath, bookPath)
		return nil
	}
	if _, err := contacts.UpdateNoStamp(bookPath, func(book *contacts.Book) error {
		contacts.UpdateSource(book, "mutt", newContacts)
		return nil
	}); err != nil {
		return err
	}

	s.rep().Successf("Imported %d contacts from %s into %s\n", len(newContacts), targetPath, bookPath)
	return nil
}

// SyncGoogle fetches contacts from Google People API for a specific or active account.
func (s ContactService) SyncGoogle(config *cfg_g.Config, accountName string) error {
	targetAcc := accountName
	if targetAcc == "" && config != nil {
		targetAcc = string(config.SelectedAccount)
	}

	var accounts []cfg_acc.AccountConfig
	if config != nil {
		accounts = config.Accounts
	}
	acc, err := cfg_g.Lookup(accounts, targetAcc)
	if err != nil {
		return err
	}
	if acc.Type != "gmail" {
		return fmt.Errorf("account %q is type %q; google contacts sync requires a gmail account", acc.Name, acc.Type)
	}
	if localWritesDryRun(config) {
		s.rep().Infof("[DRY-RUN] Would sync Google contacts for account %q; nothing fetched or written\n", acc.Name)
		return fmt.Errorf("contacts sync for %q refused under --dry-run: it fetches and writes the contacts book", acc.Name)
	}

	httpClient, err := mailops.NewGoogleOAuthClient(s.rep(), cfg_g.WithAccount(config, *acc))
	if err != nil {
		return fmt.Errorf("failed to authorize Google client for %q: %w", acc.Name, err)
	}

	newContacts, err := contacts.FetchGoogleContacts(context.Background(), httpClient, acc.Name)
	if err != nil {
		return err
	}

	source := fmt.Sprintf("google:%s", acc.Name)
	bookPath := contacts.DefaultPath(config)
	if _, err := contacts.UpdateNoStamp(bookPath, func(book *contacts.Book) error {
		contacts.UpdateSource(book, source, newContacts)
		return nil
	}); err != nil {
		return err
	}

	s.rep().Successf("Synced %d Google contacts for account %q into %s\n", len(newContacts), acc.Name, bookPath)
	return nil
}

// Path prints the location of the local contacts file.
func (s ContactService) Path(config *cfg_g.Config) error {
	path := contacts.DefaultPath(config)
	fmt.Fprintln(s.out(), path)
	return nil
}

// Suggest queries ranked recipient suggestions from curated contacts and cache history.
func (s ContactService) Suggest(config *cfg_g.Config, query string) error {
	bookPath := contacts.DefaultPath(config)
	book, _ := contacts.LoadBook(bookPath)

	historyPath := contacts.DefaultHistoryPath(config)
	history, _ := contacts.LoadHistory(historyPath)

	var blacklist []string
	if config != nil {
		blacklist = config.Policy.Blacklist
	}

	results := contacts.Suggest(book, history, blacklist, query, 15)
	return contacts.FormatSuggestTable(s.out(), results)
}

// Harvest scans cached messages across all accounts to build the suggested recipient cache.
func (s ContactService) Harvest(config *cfg_g.Config) error {
	if config == nil {
		return fmt.Errorf("configuration is required for harvest")
	}

	targetMap := make(map[string]*contacts.ScoredContact)
	totalMsgs := 0
	blacklist := config.Policy.Blacklist

	if len(config.Accounts) > 0 {
		for _, acc := range config.Accounts {
			accDir := config.AccountCacheFor(acc)
			if meta.Check(accDir, acc.Type) != nil {
				continue // a cache this build does not understand
			}
			count, err := contacts.HarvestAccountCache(accDir, acc.Name, blacklist, targetMap)
			if err == nil {
				totalMsgs += count
			}
		}
	}

	history := &contacts.HistoryBook{
		Updated: time.Now().UTC(),
		Entries: make([]contacts.ScoredContact, 0, len(targetMap)),
	}
	for _, entry := range targetMap {
		history.Entries = append(history.Entries, *entry)
	}

	historyPath := contacts.DefaultHistoryPath(config)
	if localWritesDryRun(config) {
		s.rep().Infof("[DRY-RUN] Would harvest %d messages; indexed %d suggested recipients into %s; nothing written\n", totalMsgs, len(history.Entries), historyPath)
		return nil
	}
	if err := contacts.SaveHistory(historyPath, history); err != nil {
		return err
	}

	s.rep().Successf("Harvested %d messages; indexed %d suggested recipients into %s\n", totalMsgs, len(history.Entries), historyPath)
	return nil
}

// Purge removes an email address from the suggestion history.
func (s ContactService) Purge(config *cfg_g.Config, email string) error {
	historyPath := contacts.DefaultHistoryPath(config)
	if localWritesDryRun(config) {
		s.rep().Infof("[DRY-RUN] Would purge %s from %s; nothing written\n", email, historyPath)
		return nil
	}
	return contacts.PurgeAddress(historyPath, email)
}

// localWritesDryRun reports whether this call must not write local records:
// the config says --dry-run, or the process-wide promise the CLI sets from
// it on every run is in force (which also reaches the contacts library
// functions that take no config).
func localWritesDryRun(config *cfg_g.Config) bool {
	return cfg_g.LocalWritesForbidden() || (config != nil && config.DryRun)
}

// contactStore is the contacts files of config.
func contactStore(config *cfg_g.Config) contactsui.FileStore {
	return contactsui.FileStore{
		BookPath:    contacts.DefaultPath(config),
		HistoryPath: contacts.DefaultHistoryPath(config),
	}
}

// Pick runs the full-screen picker on the terminal and prints the chosen
// contacts on stdout. Nothing chosen is app.ErrCancelled, with no output.
func (s ContactService) Pick(config *cfg_g.Config, opts cli.PickOptions) error {
	book, history, err := contactStore(config).Load()
	if err != nil {
		return err
	}
	var blacklist []string
	if config != nil {
		blacklist = config.Policy.Blacklist
	}
	tty, err := contactsui.OpenTTY()
	if err != nil {
		return err
	}
	defer tty.Close()
	picker := contactsui.NewPicker(book, history, contactsui.PickerOptions{
		Title:     opts.Title,
		Query:     opts.Query,
		Preselect: opts.Preselect,
		Single:    opts.Single,
		Blacklist: blacklist,
	})
	if _, err := contactsui.Run(picker, tty); err != nil {
		return err
	}
	picked, cancelled := picker.Result()
	if cancelled {
		return app.ErrCancelled
	}
	return contactsui.WriteChoices(s.out(), picked, opts.Format, opts.ExpandGroups, book)
}

// Manage runs the full-screen contacts manager on the terminal.
func (s ContactService) Manage(config *cfg_g.Config) error {
	var opts contactsui.ManagerOptions
	if config != nil {
		opts = contactsui.ManagerOptions{ReadOnly: config.ReadOnly, DryRun: config.DryRun}
	}
	manager, err := contactsui.NewManager(contactStore(config), opts)
	if err != nil {
		return err
	}
	tty, err := contactsui.OpenTTY()
	if err != nil {
		return err
	}
	defer tty.Close()
	_, err = contactsui.Run(manager, tty)
	return err
}
