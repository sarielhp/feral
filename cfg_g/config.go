package cfg_g

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cfg_acc"
)

// AppName is the program's name, used to build the paths of its default
// configuration and cache directories and the prefixes of its temporary files.
const (
	AppName = "feral"
)

// evaluateDirty audits file-based config structures, applying default parameters where necessary and reporting if changes were made.
func evaluateRawFieldDefaults(fc *FileConfig, raw map[string]interface{}, config *Config) bool {
	dirty := false
	if _, ok := raw["imap_host"]; !ok || fc.IMAPHost == "" {
		fc.IMAPHost = config.IMAPHost
		dirty = true
	}
	if _, ok := raw["download_dir"]; !ok || fc.DownloadDir == "" || fc.DownloadDir == "./downloaded_emails" {
		fc.DownloadDir = config.CacheRoot
		dirty = true
	}
	if _, ok := raw["limit"]; !ok || fc.Limit == nil {
		val := config.Limit
		fc.Limit = &val
		dirty = true
	}
	if _, ok := raw["score_threshold"]; !ok || fc.ScoreThreshold == nil {
		val := config.ScoreThreshold
		fc.ScoreThreshold = &val
		dirty = true
	}
	if _, ok := raw["spam_folder"]; !ok || fc.SpamFolder == "" {
		fc.SpamFolder = config.SpamFolder
		dirty = true
	}
	if _, ok := raw["received_folder"]; !ok || fc.ReceivedFolder == "" {
		fc.ReceivedFolder = config.ReceivedFolder
		dirty = true
	}
	if _, ok := raw["spam_learn"]; !ok || fc.SpamLearn == "" {
		fc.SpamLearn = config.SpamLearn
		dirty = true
	}
	if _, ok := raw["unspam_learn"]; !ok || fc.UnspamLearn == "" {
		fc.UnspamLearn = config.UnspamLearn
		dirty = true
	}
	if _, ok := raw["allowed_languages"]; !ok || fc.AllowedLanguages == nil {
		val := config.AllowedLanguages
		fc.AllowedLanguages = &val
		dirty = true
	}
	if _, ok := raw["block_political"]; !ok || fc.BlockPolitical == nil {
		val := config.BlockPolitical
		fc.BlockPolitical = &val
		dirty = true
	}
	if _, ok := raw["auto_unsubscribe"]; !ok || fc.AutoUnsubscribe == nil {
		val := config.AutoUnsubscribe
		fc.AutoUnsubscribe = &val
		dirty = true
	}
	// editor_args belongs to the editor: it is seeded only with the default
	// editor, because an editor the user chose takes no -nw unless asked
	// (editor_args is omitempty, so "no arguments" is a missing key).
	if _, ok := raw["editor"]; !ok || fc.Editor == "" {
		fc.Editor = config.Editor
		if fc.EditorArgs == nil {
			fc.EditorArgs = config.EditorArgs
		}
		dirty = true
	}
	if _, ok := raw["accounts"]; !ok || fc.Accounts == nil {
		val := []cfg_acc.AccountConfig{}
		fc.Accounts = &val
		dirty = true
	}
	return dirty
}

// evaluateAccountDefaults fills each account's missing folders, and turns a
// single-account config -- top-level gmail credentials, from before accounts[]
// -- into an account named "gmail". Without credentials there is nothing to
// migrate -- or only the placeholders older first runs wrote there -- and no
// account is written: a placeholder on disk used to sit beside
// the first real account `account add` made, first in the list, with a settings
// directory that blocked renaming an account to "gmail". The runtime config
// still holds one in memory (applyFileFilterAndToolConfig) for the paths that
// expect an account, and NeedsOnboarding tells it apart.
func evaluateAccountDefaults(fc *FileConfig) bool {
	dirty := false
	if len(*fc.Accounts) == 0 {
		legacy := cfg_acc.AccountConfig{
			Name:           "gmail", // never "default", which is reserved; see ValidateAccountName
			Type:           "gmail",
			Username:       fc.Username,
			Password:       fc.Password,
			IMAPHost:       fc.IMAPHost,
			SpamFolder:     fc.SpamFolder,
			ReceivedFolder: fc.ReceivedFolder,
			SpamLearn:      fc.SpamLearn,
			UnspamLearn:    fc.UnspamLearn,
		}
		// Older first runs wrote the template's username at the top level;
		// that is nothing to migrate either. The password is not consulted:
		// GMAIL_PASS may supply it from the environment.
		if !isPlaceholderUsername(legacy.Username) {
			*fc.Accounts = []cfg_acc.AccountConfig{legacy}
			dirty = true
		}
	}

	for i := range *fc.Accounts {
		acc := &(*fc.Accounts)[i]
		if fillFolderDefaults(acc) {
			dirty = true
		}
		if acc.SpamLearn == "" {
			if strings.EqualFold(acc.Type, "gmail") {
				if acc.SpamFolder != "" {
					acc.SpamLearn = acc.SpamFolder
				} else {
					acc.SpamLearn = "[Gmail]/Spam"
				}
			} else {
				acc.SpamLearn = "LearnSpam"
			}
			dirty = true
		}
		if acc.UnspamLearn == "" {
			acc.UnspamLearn = "LearnUnSpam"
			dirty = true
		}
	}
	return dirty
}

// fillFolderDefaults gives an account with no spam or received folder its
// type's, as `account new` would have. Without them ValidateAccountParams
// refuses the account, and it did so one field at a time -- so an account
// written by an older version, or by hand, failed `account login` once per
// missing folder.
func fillFolderDefaults(acc *cfg_acc.AccountConfig) bool {
	spam, received, ok := cfg_acc.FolderDefaults(acc.Type)
	if !ok {
		return false
	}
	filled := false
	if acc.SpamFolder == "" {
		acc.SpamFolder = spam
		filled = true
	}
	if acc.ReceivedFolder == "" {
		acc.ReceivedFolder = received
		filled = true
	}
	return filled
}

func evaluateCalendarManager(accounts []cfg_acc.AccountConfig) bool {
	calendarManagerCount := 0
	gmailCount := 0
	gmailIndex := -1
	for i, acc := range accounts {
		if acc.CalendarManager {
			calendarManagerCount++
		}
		if strings.EqualFold(acc.Type, "gmail") {
			gmailCount++
			gmailIndex = i
		}
	}

	if calendarManagerCount == 0 {
		if gmailCount == 1 {
			accounts[gmailIndex].CalendarManager = true
			return true
		}
		return false
	}
	if calendarManagerCount > 1 {
		foundFirst := false
		dirty := false
		for i := range accounts {
			if accounts[i].CalendarManager {
				if !foundFirst {
					foundFirst = true
				} else {
					accounts[i].CalendarManager = false
					dirty = true
				}
			}
		}
		return dirty
	}
	return false
}

func migrateGlobalEntities(fc *FileConfig) bool {
	hasGlobalEntities := (fc.Whitelist != nil && len(*fc.Whitelist) > 0) ||
		(fc.Blacklist != nil && len(*fc.Blacklist) > 0) ||
		(fc.Rules != nil && len(*fc.Rules) > 0)
	if !hasGlobalEntities {
		return false
	}

	fmt.Fprintf(os.Stderr, "[*] Migrating global rules/whitelist/blacklist to account-level...\n")
	for i := range *fc.Accounts {
		acc := &(*fc.Accounts)[i]
		if fc.Whitelist != nil && len(*fc.Whitelist) > 0 {
			acc.Whitelist = append(acc.Whitelist, *fc.Whitelist...)
		}
		if fc.Blacklist != nil && len(*fc.Blacklist) > 0 {
			acc.Blacklist = append(acc.Blacklist, *fc.Blacklist...)
		}
		if fc.Rules != nil && len(*fc.Rules) > 0 {
			acc.Rules = append(acc.Rules, *fc.Rules...)
		}
	}
	fc.Whitelist = nil
	fc.Blacklist = nil
	fc.Rules = nil
	return true
}

// evaluateDirty audits file-based config structures, applying default parameters where necessary and reporting if changes were made.
func evaluateDirty(fc *FileConfig, raw map[string]interface{}, config *Config) bool {
	dirty := evaluateRawFieldDefaults(fc, raw, config)
	if evaluateAccountDefaults(fc) {
		dirty = true
	}
	if evaluateCalendarManager(*fc.Accounts) {
		dirty = true
	}
	if migrateGlobalEntities(fc) {
		dirty = true
	}
	// After the account defaults: the aliases are in fc.Accounts, each
	// account's account.json having been folded in by LoadConfigFile.
	if MigrateAliasesToLinks(fc) {
		dirty = true
	}
	return dirty
}

func newDefaultConfig(homeDir string) *Config {
	defaultDownloadDir, errCache := UserCacheDir()
	if errCache != nil {
		defaultDownloadDir = CacheDirIn(filepath.Join(homeDir, ".cache"))
	}

	return &Config{
		SaveSentCopy: true,
		Credentials: Credentials{
			IMAPHost: "imap.gmail.com:993",
			Username: os.Getenv("GMAIL_USER"),
			Password: os.Getenv("GMAIL_PASS"),
		},
		Paths: Paths{CacheRoot: defaultDownloadDir},
		Policy: Policy{
			Limit:            1000,
			ScoreThreshold:   0.0,
			LearnSpam:        false,
			ForceLearn:       false,
			SpamFolder:       "[Gmail]/Spam",
			ReceivedFolder:   "received",
			SpamLearn:        "LearnSpam",
			UnspamLearn:      "LearnUnSpam",
			AllowedLanguages: []string{"english", "hebrew", "german", "french"},
			BlockPolitical:   true,
			AutoUnsubscribe:  false,
			Whitelist:        []string{},
			Blacklist:        []string{},
			Rules:            []cfg_acc.Rule{},
		},
		Prefs: Prefs{
			TuiWatch:     true,
			TuiKeyHints:  true,
			DetachUnread: true,
			Verbose:      false,
			Editor:       DefaultEditor()[0],
			EditorArgs:   DefaultEditor()[1:],
		},
	}
}

// seedFileConfig is the config.json a first run writes, from config's
// defaults.
func seedFileConfig(config *Config) FileConfig {
	return FileConfig{
		IMAPHost:         config.IMAPHost,
		DownloadDir:      config.CacheRoot,
		Limit:            &config.Limit,
		ScoreThreshold:   &config.ScoreThreshold,
		SpamFolder:       config.SpamFolder,
		ReceivedFolder:   config.ReceivedFolder,
		SpamLearn:        config.SpamLearn,
		UnspamLearn:      config.UnspamLearn,
		AllowedLanguages: &config.AllowedLanguages,
		BlockPolitical:   &config.BlockPolitical,
		AutoUnsubscribe:  &config.AutoUnsubscribe,
		Accounts:         &config.Accounts,
	}
}

// SeedFileConfig is the config.json a first run on this machine writes. It
// is built, not loaded, so a save writes it as it is.
func SeedFileConfig() *FileConfig {
	home, _ := os.UserHomeDir()
	fc := seedFileConfig(newDefaultConfig(home))
	if fc.Accounts == nil {
		fc.Accounts = &[]cfg_acc.AccountConfig{}
	}
	return &fc
}

func loadOrInitFileConfig(configPath string, config *Config, noWrite bool) (*FileConfig, error) {
	if !noWrite {
		release, err := dirlock.GuardFile(configPath)
		defer release()
		if err != nil {
			return nil, err
		}
		if err := checkNoPendingRename(filepath.Dir(configPath)); err != nil {
			return nil, err
		}
	}
	return readOrSeedConfig(configPath, config, noWrite)
}

// readOrSeedConfig establishes the initial configuration, including the
// reload check after saving defaults. A writable caller holds the lock.
func readOrSeedConfig(configPath string, config *Config, noWrite bool) (*FileConfig, error) {
	configExists := true
	if _, errStat := os.Stat(configPath); os.IsNotExist(errStat) {
		configExists = false
	}

	var fc FileConfig
	dirty := false

	if !configExists {
		fc = seedFileConfig(config)
		// Run the same auto-fix pass the verifier below will re-run on
		// reload -- not just evaluateAccountDefaults -- so the bytes this
		// writes already match what evaluateDirty expects to find. Seeding
		// only the account (an earlier version of this fix) left
		// evaluateCalendarManager's own auto-fix unseeded: a freshly
		// created single gmail account always gets CalendarManager flipped
		// on by that pass, so the verifier still found the reloaded config
		// dirty and a first run still failed, just from a different field
		// than "accounts": null.
		evaluateDirty(&fc, map[string]interface{}{}, config)
		dirty = true
	} else {
		data, errRead := os.ReadFile(configPath)
		if errRead != nil {
			return nil, fmt.Errorf("error reading config file %s: %w", configPath, errRead)
		}
		loadedFc, errLoad := loadFile(configPath, !noWrite)
		if errLoad != nil {
			return nil, fmt.Errorf("error loading config: %w", errLoad)
		}
		fc = *loadedFc

		var raw map[string]interface{}
		if err := json.Unmarshal(data, &raw); err != nil {
			slog.Warn("failed to parse config for dirty check", slog.Any("error", err))
		}
		if raw == nil {
			raw = make(map[string]interface{})
		}
		// Whether the key was on disk, before the migration below adds it:
		// the run that migrates still selects by program alias, as it did.
		config.LinksDeclared = fc.Links != nil
		dirty = evaluateDirty(&fc, raw, config)
	}

	// A --read-only or --dry-run invocation must not mutate config.json
	// before flags are even parsed (L3): an in-memory default or auto-fixed
	// value is enough to run this one command, and writing it to disk is
	// exactly the kind of local write that would record something the run
	// never asked to happen. The next ordinary run persists it as usual.
	if !dirty || noWrite {
		return &fc, nil
	}

	if errSave := SaveConfigFile(configPath, &fc); errSave != nil {
		return nil, fmt.Errorf("failed to write config file: %w", errSave)
	}

	verifyFc, errReload := LoadConfigFile(configPath)
	if errReload != nil {
		return nil, fmt.Errorf("failed to reload config for verification: %w", errReload)
	}

	verifyData, errReadVerify := os.ReadFile(configPath)
	if errReadVerify != nil {
		return nil, fmt.Errorf("failed to read config for verification: %w", errReadVerify)
	}
	var verifyRaw map[string]interface{}
	if err := json.Unmarshal(verifyData, &verifyRaw); err != nil {
		slog.Warn("failed to parse verified config", slog.Any("error", err))
	}
	if verifyRaw == nil {
		verifyRaw = make(map[string]interface{})
	}

	if evaluateDirty(verifyFc, verifyRaw, config) {
		return nil, fmt.Errorf("config update verification failed: configuration remains dirty after writing defaults")
	}

	// On stderr: a first run of `feral --json account list` printed this
	// on stdout ahead of the JSON it was asked for.
	if !configExists {
		fmt.Fprintf(os.Stderr, "[*] Created %s. Add an account with: feral account setup\n", configPath)
	} else {
		fmt.Fprintf(os.Stderr, "[*] Updated config file at %s with missing defaults\n", configPath)
	}
	return verifyFc, nil
}

func applyFileNetworkAndFolderConfig(config *Config, fc *FileConfig) {
	if fc.Username != "" {
		config.Username = fc.Username
	}
	if fc.Password != "" {
		config.Password = fc.Password
	}
	if fc.IMAPHost != "" {
		config.IMAPHost = fc.IMAPHost
	}
	if fc.DownloadDir != "" {
		config.CacheRoot = fc.DownloadDir
	}
	if fc.MuttAliases != "" {
		config.MuttAliases = fc.MuttAliases
	}
	if fc.MyEmails != nil {
		config.MyEmails = fc.MyEmails
	}
	if fc.DefaultSendAccount != "" {
		config.DefaultSendAccount = fc.DefaultSendAccount
	}
	config.DefaultAccount = fc.DefaultAccount
	if fc.Limit != nil {
		config.Limit = *fc.Limit
	}
	if fc.ScoreThreshold != nil {
		config.ScoreThreshold = *fc.ScoreThreshold
	}
	if fc.SpamFolder != "" {
		config.SpamFolder = fc.SpamFolder
	}
	if fc.ReceivedFolder != "" {
		config.ReceivedFolder = fc.ReceivedFolder
	}
	config.SpamLearn = "LearnSpam"
	if fc.SpamLearn != "" {
		config.SpamLearn = fc.SpamLearn
	}
	config.UnspamLearn = "LearnUnSpam"
	if fc.UnspamLearn != "" {
		config.UnspamLearn = fc.UnspamLearn
	}
}

func applyFileFilterAndToolConfig(config *Config, fc *FileConfig) {
	if fc.AllowedLanguages != nil {
		config.AllowedLanguages = *fc.AllowedLanguages
	}
	if fc.BlockPolitical != nil {
		config.BlockPolitical = *fc.BlockPolitical
	}
	if fc.AutoUnsubscribe != nil {
		config.AutoUnsubscribe = *fc.AutoUnsubscribe
	}
	if fc.Accounts != nil {
		config.Accounts = *fc.Accounts
	}
	applyFileToolPrefs(config, fc)
	if fc.Links != nil {
		config.Links = *fc.Links
	}
	if len(config.Accounts) == 0 {
		config.Accounts = []cfg_acc.AccountConfig{
			{
				Name:            "gmail",
				Type:            "gmail",
				Username:        config.Username,
				Password:        config.Password,
				IMAPHost:        config.IMAPHost,
				SpamFolder:      config.SpamFolder,
				ReceivedFolder:  config.ReceivedFolder,
				SpamLearn:       config.SpamFolder,
				UnspamLearn:     config.UnspamLearn,
				CalendarManager: true,
			},
		}
	}
}

func applyFileToolPrefs(config *Config, fc *FileConfig) {
	config.Browser = fc.Browser
	if fc.Editor != "" {
		config.Editor = fc.Editor
		config.EditorArgs = fc.EditorArgs // none is none, not the default's -nw
	}
	if fc.ReadOnly != nil {
		config.ReadOnly = *fc.ReadOnly
	}
	if fc.LLM != nil {
		config.LLM = *fc.LLM
	}
	if fc.AttachmentSaveDir != "" {
		config.AttachmentSaveDir = fc.AttachmentSaveDir
	}
	config.SyncDir = fc.SyncDir
	config.Machines = fc.Machines
	config.ThisMachine = fc.ThisMachine
	if fc.SaveLocations != nil {
		config.SaveLocations = fc.SaveLocations
	}
	if fc.SaveSentCopy != nil {
		config.SaveSentCopy = *fc.SaveSentCopy
	}
	if fc.TuiWatch != nil {
		config.TuiWatch = *fc.TuiWatch
	}
	if fc.TuiKeyHints != nil {
		config.TuiKeyHints = *fc.TuiKeyHints
	}
	if fc.ListViews != nil {
		config.ListViews = fc.ListViews
	}
	if fc.DetachUnread != nil {
		config.DetachUnread = *fc.DetachUnread
	}
	if fc.GitHubURL != "" {
		config.GitHubURL = fc.GitHubURL
	}
}

func applyFileConfig(config *Config, fc *FileConfig) {
	applyFileNetworkAndFolderConfig(config, fc)
	applyFileFilterAndToolConfig(config, fc)
}

func applyEnvironmentOverrides(config *Config) {
	if envEndpoint := os.Getenv("LLM_ENDPOINT"); envEndpoint != "" {
		config.LLM.Endpoint = envEndpoint
	}
	if envKey := os.Getenv("LLM_API_KEY"); envKey != "" {
		config.LLM.APIKey = envKey
	}
	if envModel := os.Getenv("LLM_MODEL"); envModel != "" {
		config.LLM.Model = envModel
	}
	if envAutoSum := os.Getenv("LLM_AUTO_SUMMARY"); envAutoSum != "" {
		val := !strings.EqualFold(envAutoSum, "false") && envAutoSum != "0" && !strings.EqualFold(envAutoSum, "no")
		config.LLM.AutoSummary = &val
	}
	if envAutoSubj := os.Getenv("LLM_AUTO_SUBJECT"); envAutoSubj != "" {
		val := !strings.EqualFold(envAutoSubj, "false") && envAutoSubj != "0" && !strings.EqualFold(envAutoSubj, "no")
		config.LLM.AutoSubject = &val
	}
	if envSaveDir := os.Getenv("ATTACHMENT_SAVE_DIR"); envSaveDir != "" {
		config.AttachmentSaveDir = envSaveDir
	}
	if envSaveSent := os.Getenv("SAVE_SENT_COPY"); envSaveSent != "" {
		config.SaveSentCopy = !strings.EqualFold(envSaveSent, "false") && envSaveSent != "0" && !strings.EqualFold(envSaveSent, "no")
	}
}

func selectAccountByProgramAlias(config *Config) {
	progName := filepath.Base(os.Args[0])
	if progName == AppName || progName == LegacyAppName || progName == "main" {
		return
	}
	for _, acc := range config.Accounts {
		for _, alias := range acc.Aliases {
			if strings.EqualFold(alias, progName) {
				config.SelectedAccount = NameOf(acc)
				return
			}
		}
	}
}

// LoadConfig reads configuration from file, overrides with environment variables, then returns config.
func LoadConfig() (*Config, error) {
	return loadConfig(false)
}

// LoadConfigNoWrite is LoadConfig but skips writing config.json back to disk
// even when it needs an auto-fix (a missing field, a freshly created file).
// The caller runs under --read-only or --dry-run and must not touch the
// user's config before its own flags are even parsed (L3); the in-memory
// defaults it returns are enough to run that one command, and the next
// ordinary run persists them as usual.
func LoadConfigNoWrite() (*Config, error) {
	return loadConfig(true)
}

// LoadConfigForRename is LoadConfigNoWrite for the one command allowed to run
// while an account rename is unfinished: `account rename`, which finishes it.
// Every other load refuses (see RenameMarkerFile).
func LoadConfigForRename() (*Config, error) {
	return loadConfigFrom(true, true)
}

func loadConfig(noWrite bool) (*Config, error) {
	return loadConfigFrom(noWrite, false)
}

func loadConfigFrom(noWrite, duringRename bool) (*Config, error) {
	homeDir, errHome := os.UserHomeDir()
	if errHome != nil {
		return nil, fmt.Errorf("failed to detect user home directory: %w", errHome)
	}

	// Migrate before anything below creates the directory: a run that made an
	// empty feral directory first would read as a first run.
	configDir := ConfigDirIn(homeDir)
	if !noWrite {
		var err error
		if configDir, err = MigrateConfigDir(homeDir); err != nil {
			return nil, err
		}
	}
	configPath := filepath.Join(configDir, "config.json")
	if !noWrite {
		_ = os.MkdirAll(configDir, 0700)
	}
	if !duringRename {
		if err := checkNoPendingRename(configDir); err != nil {
			return nil, err
		}
	}

	config := newDefaultConfig(homeDir)
	config.ConfigDir = configDir
	fc, err := loadOrInitFileConfig(configPath, config, noWrite)
	if err != nil {
		return nil, err
	}

	applyFileConfig(config, fc)
	markDefault(config.Accounts, config.DefaultAccount)
	applyEnvironmentOverrides(config)
	// Until config.json has links, starting feral under an account's alias
	// selects that account; after, a link does, and an alias is only a name
	// -A accepts.
	if !config.LinksDeclared {
		selectAccountByProgramAlias(config)
	}

	return config, nil
}

// listContains reports whether sender matches any entry, treating an entry that
// begins with "@" as a whole-domain pattern.
//
// The CLI validates and accepts "@domain.com" entries via
// email.IsValidEmailOrDomain, whose error message even says "must contain '@'
// and valid domain" -- but matching was full-string equality, so
// "user@example.edu" never equalled "@example.edu" and every domain entry was
// silently inert. A whitelisted domain got no protection from the spam
// heuristics and a blacklisted domain was never blocked.
func listContains(sender string, list []string) bool {
	cleanSender := strings.ToLower(strings.TrimSpace(sender))
	senderDomain := ""
	if at := strings.LastIndex(cleanSender, "@"); at >= 0 {
		senderDomain = cleanSender[at+1:]
	}
	for _, item := range list {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if strings.HasPrefix(item, "@") {
			if senderDomain != "" && senderDomain == strings.TrimPrefix(item, "@") {
				return true
			}
			continue
		}
		if cleanSender == item {
			return true
		}
	}
	return false
}

// IsWhitelisted reports whether sender matches an entry in whitelist. An entry
// is either a full address or, written as "@example.com", a whole domain.
func IsWhitelisted(sender string, whitelist []string) bool {
	return listContains(sender, whitelist)
}

// IsBlacklisted reports whether sender matches an entry in blacklist, with the
// same entry forms as IsWhitelisted.
func IsBlacklisted(sender string, blacklist []string) bool {
	return listContains(sender, blacklist)
}
