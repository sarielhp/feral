package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/organize"
	"github.com/sarielhp/feral/report"
)

// sendAsCheckSubjectPrefix is the subject every send-as check message
// carries, followed by its token. The trial in send_as_trial.go uses the
// same shape with its own prefix, and the search/read helpers below take
// the whole subject so both can share them.
const sendAsCheckSubjectPrefix = "feral send-as check "

// SendAsService implements cli.SendAsOps: `account send-as add|import|list|rm|test`.
//
// Adding an address proves it end to end: the server is asked whether it
// lists the address, a test message is sent from it to the account itself,
// and only when that message arrives with the From intact is the address
// recorded, through cfg_g.SaveConfigFile, the one writer of shared config.
//
// Now, Token, PollInterval, Sleep and ClientFor are the seams tests drive:
// a mock client, a fixed clock and token, and a sleep that does not sleep.
type SendAsService struct {
	Rep          report.Reporter
	Out          io.Writer
	Now          func() time.Time
	Token        func() string
	PollInterval time.Duration
	Sleep        func(time.Duration)
	ClientFor    func(config *cfg_g.Config, account string) (mailclient.MailClient, *cfg_acc.AccountConfig, error)
}

func (s SendAsService) rep() report.Reporter { return report.Or(s.Rep) }

func (s SendAsService) out() io.Writer {
	if s.Out != nil {
		return s.Out
	}
	return os.Stdout
}

func (s SendAsService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s SendAsService) token() string {
	if s.Token != nil {
		return s.Token()
	}
	return defaultSendAsToken()
}

func defaultSendAsToken() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s SendAsService) pollInterval() time.Duration {
	if s.PollInterval > 0 {
		return s.PollInterval
	}
	return 10 * time.Second
}

func (s SendAsService) sleep(d time.Duration) {
	if s.Sleep != nil {
		s.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (s SendAsService) clientFor(config *cfg_g.Config, account string) (mailclient.MailClient, *cfg_acc.AccountConfig, error) {
	if s.ClientFor != nil {
		return s.ClientFor(config, account)
	}
	return mailops.GetClientForSending(config, account, s.rep())
}

// Add verifies address on the selected account and records it. Every
// refusal happens before the test message is sent; a failed check records
// nothing.
func (s SendAsService) Add(config *cfg_g.Config, opts cli.SendAsAddOptions) error {
	acc, addr, err := validateSendAsAdd(config, opts)
	if err != nil {
		return err
	}
	client, clientAcc, err := s.clientFor(config, acc.Name)
	if err != nil {
		return err
	}
	if clientAcc != nil {
		acc = *clientAcc
	}
	if err := refuseSendAsClient(acc, client); err != nil {
		return err
	}
	if err := s.precheckSendAs(client, acc, addr); err != nil {
		return err
	}
	token := s.token()
	if err := sendSendAsCheck(client, acc, addr, opts.Name, token); err != nil {
		return err
	}
	hits, received := s.awaitSendAsCheck(client, token, opts.Wait)
	if received == nil {
		return fmt.Errorf("the check message did not arrive within %s; nothing recorded (token %s; search for it to find and delete the check message)", sendAsWait(opts.Wait), token)
	}
	if !strings.EqualFold(received.fromAddr, addr) {
		s.trashCheckMessages(client, hits)
		return fmt.Errorf("the server sent it as %s, not %s: it is not allowed to send as %s", received.fromAddr, addr, addr)
	}
	s.trashCheckMessages(client, hits)
	return s.recordSendAs(config, acc.Name, addr, opts)
}

func sendAsWait(wait time.Duration) time.Duration {
	if wait > 0 {
		return wait
	}
	return 3 * time.Minute
}

// validateSendAsAdd is every refusal that needs no client: the address
// itself, and an account that may not send or may not be written to. An
// imported entry (Verified empty, listed by the server but never
// test-sent) is not refused here: add runs the check on it without
// --recheck, and recordSendAs fills its Verified in.
func validateSendAsAdd(config *cfg_g.Config, opts cli.SendAsAddOptions) (cfg_acc.AccountConfig, string, error) {
	if config == nil {
		return cfg_acc.AccountConfig{}, "", errors.New("no configuration")
	}
	if config.DryRun {
		return cfg_acc.AccountConfig{}, "", fmt.Errorf("account send-as add refused under --dry-run: it sends a test message and writes the configuration")
	}
	if config.ReadOnly {
		return cfg_acc.AccountConfig{}, "", fmt.Errorf("account send-as add refused under --read-only: it sends a test message and writes the configuration")
	}
	addr, err := normalizeSendAsInput(opts.Address)
	if err != nil {
		return cfg_acc.AccountConfig{}, "", err
	}
	acc, err := selectedSendAsAccount(config)
	if err != nil {
		return cfg_acc.AccountConfig{}, "", err
	}
	if acc.IsMbox() {
		return cfg_acc.AccountConfig{}, "", fmt.Errorf("account %s is an mbox file: it cannot send mail as another address", acc.Name)
	}
	if acc.RefusesChanges() {
		return cfg_acc.AccountConfig{}, "", fmt.Errorf("account %s refuses changes (read-only); it cannot verify a send-as address", acc.Name)
	}
	if strings.EqualFold(addr, acc.GetSendAddress()) {
		return cfg_acc.AccountConfig{}, "", fmt.Errorf("%s is already the primary send address of %s", addr, acc.Name)
	}
	if entry, exists := acc.SendAsFor(addr); exists && entry.Verified != "" && !opts.Recheck {
		return cfg_acc.AccountConfig{}, "", fmt.Errorf("%s is already a verified send address of %s; use --recheck to run the check again", addr, acc.Name)
	}
	return acc, addr, nil
}

func selectedSendAsAccount(config *cfg_g.Config) (cfg_acc.AccountConfig, error) {
	// The sending account, by the usual precedence (-A, then
	// default_send_account, then the default account): send-as is about
	// sending, and add, list and rm must all mean the same account.
	acc, err := mailops.ResolveSendAccount(config, "")
	if err != nil {
		return cfg_acc.AccountConfig{}, err
	}
	return *acc, nil
}

// normalizeSendAsInput is an address as it is stored: bare, trimmed and
// lower-cased. A display name is dropped; anything that is not one bare
// address with a domain is refused.
func normalizeSendAsInput(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	parsed, err := email.ParseAddress(trimmed)
	if err != nil || parsed == nil {
		return "", fmt.Errorf("%q is not a valid email address", input)
	}
	addr := strings.ToLower(strings.TrimSpace(parsed.Address))
	at := strings.LastIndex(addr, "@")
	if at <= 0 || at == len(addr)-1 || strings.ContainsAny(addr, " \t\r\n") {
		return "", fmt.Errorf("%q is not a valid email address", input)
	}
	if strings.HasPrefix(addr, "*@") {
		return "", fmt.Errorf("%q is a wildcard, not an address that can be sent from", input)
	}
	return addr, nil
}

// refuseMboxSendAs refuses an mbox account for every send-as command: a
// local file has no server to allow another From address.
func refuseMboxSendAs(acc cfg_acc.AccountConfig) error {
	if acc.IsMbox() {
		return fmt.Errorf("account %s is an mbox file: it cannot send mail as another address", acc.Name)
	}
	return nil
}

func refuseSendAsClient(acc cfg_acc.AccountConfig, client mailclient.MailClient) error {
	if err := refuseMboxSendAs(acc); err != nil {
		return err
	}
	if mailclient.Refuses(client) {
		return fmt.Errorf("account %s refuses changes (read-only); it cannot verify a send-as address", acc.Name)
	}
	return nil
}

// precheckSendAs asks the server, when it can be asked, whether addr may
// be sent as. A backend that lists its send-as addresses and does not
// list addr refuses here, before any mail; a listing that fails only
// warns, because the test send below is the check that counts.
func (s SendAsService) precheckSendAs(client mailclient.MailClient, acc cfg_acc.AccountConfig, addr string) error {
	lister, ok := mailclient.SendAsListerFor(client)
	if !ok {
		s.rep().Infof("%s does not list its send-as addresses; the test send is the only check.", acc.Name)
		return nil
	}
	list, err := lister.SendAsAddresses()
	if err != nil {
		s.rep().Warnf("could not list the send-as addresses %s allows (%v); continuing with the test send.", acc.Name, err)
		return nil
	}
	if mailclient.SendAsListed(list, addr) {
		return nil
	}
	return fmt.Errorf("%s is not listed as a send-as address of %s; add it on the server first (%s)", addr, acc.Name, serverSendAsHint(acc, client))
}

func serverSendAsHint(acc cfg_acc.AccountConfig, client mailclient.MailClient) string {
	kind := strings.ToLower(acc.Type)
	if kind == "" && client != nil {
		kind = strings.ToLower(client.BackendType())
	}
	switch kind {
	case "jmap":
		return "Fastmail: Settings -> Sending identities"
	case "gmail":
		return "Gmail: Settings -> Accounts -> Send mail as"
	default:
		return "the account's web settings for sending identities"
	}
}

// sendSendAsCheck sends the test message: From the candidate address, to
// the account's primary address, subject carrying the token.
func sendSendAsCheck(client mailclient.MailClient, acc cfg_acc.AccountConfig, addr, name, token string) error {
	if err := acc.CheckSendAddress(); err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		name = acc.GetSenderName()
	}
	comp := &email.ComposeMessage{
		From:    email.FormatAddress(name, addr),
		To:      acc.GetSendAddress(),
		Subject: sendAsCheckSubjectPrefix + token,
		Body: "This message checks that feral may send mail as " + addr + " from this account.\n" +
			"If you can read it, the check has passed and feral will delete this message.\n",
	}
	raw, err := comp.BuildRFC822()
	if err != nil {
		return fmt.Errorf("building the send-as check message: %w", err)
	}
	if err := client.SendEmail(raw); err != nil {
		if errors.Is(err, mailclient.ErrSendOutcomeUnknown) {
			return fmt.Errorf("sending the send-as check as %s: the send outcome is unknown, so nothing was recorded and the message may have been sent: %w", addr, err)
		}
		return fmt.Errorf("sending the send-as check as %s failed: %w", addr, err)
	}
	return nil
}

// checkHit is one message the token search found: where it is, who it says
// it is from, and whether it is the received copy.
type checkHit struct {
	id       email.ID
	fromAddr string
	folder   string
	received bool
}

// awaitSendAsCheck polls for the check message until wait has passed or
// its received copy arrives. It returns every copy found (for cleanup)
// and the received copy, or nil received on timeout.
func (s SendAsService) awaitSendAsCheck(client mailclient.MailClient, token string, wait time.Duration) ([]checkHit, *checkHit) {
	wait = sendAsWait(wait)
	poll := s.pollInterval()
	var all []checkHit
	seen := map[email.ID]bool{}
	var waited time.Duration
	for {
		hits, received := s.pollSendAsCheck(client, sendAsCheckSubjectPrefix+token)
		for _, hit := range hits {
			if !seen[hit.id] {
				seen[hit.id] = true
				all = append(all, hit)
			}
		}
		if received != nil {
			return all, received
		}
		if waited >= wait {
			return all, nil
		}
		s.rep().Printf(".")
		pause := min(poll, wait-waited)
		s.sleep(pause)
		waited += pause
	}
}

// pollSendAsCheck is one look for a check subject: every hit whose
// subject carries it, and the first of them that is the received copy.
func (s SendAsService) pollSendAsCheck(client mailclient.MailClient, subject string) ([]checkHit, *checkHit) {
	ids, err := searchSendAsCheck(client, subject)
	if err != nil {
		return nil, nil
	}
	inbox := inboxIDSet(client)
	folders := checkFolders(client, inbox)
	var hits []checkHit
	var received *checkHit
	for _, id := range ids {
		hit, ok := readCheckHit(client, id, subject, inbox, folders)
		if !ok {
			continue
		}
		hits = append(hits, hit)
		if hit.received && received == nil {
			found := hit
			received = &found
		}
	}
	return hits, received
}

func searchSendAsCheck(client mailclient.MailClient, subject string) ([]email.ID, error) {
	query := fmt.Sprintf("subject:%q", subject)
	if searcher, ok := client.(mailclient.EmailSearcher); ok {
		return searcher.SearchEmails(query, 20)
	}
	return client.LatestInboxIDs(context.Background(), 20)
}

// readCheckHit reads one search hit and keeps it only when its subject
// carries the check subject it was searched for.
func readCheckHit(client mailclient.MailClient, id email.ID, subject string, inbox map[email.ID]bool, folders map[email.ID][]string) (checkHit, bool) {
	raw, err := client.GetRawMessage(id)
	if err != nil {
		return checkHit{}, false
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return checkHit{}, false
	}
	if !strings.Contains(email.DecodeHeader(nil, msg.Header.Get("Subject")), subject) {
		return checkHit{}, false
	}
	fromAddr := ""
	if addr, err := email.ParseAddress(msg.Header.Get("From")); err == nil {
		fromAddr = addr.Address
	}
	hit := checkHit{id: id, fromAddr: fromAddr, received: isReceivedCheck(id, msg.Header, inbox, folders)}
	if fs := folders[id]; len(fs) > 0 {
		hit.folder = fs[0]
	}
	return hit, true
}

// isReceivedCheck reports whether a hit is the copy that arrived, not the
// Sent copy: it is in the inbox, or a folder listing puts it in the
// inbox, or it carries the Received/Delivered-To headers delivery added
// and no listing puts it only in Sent. Gmail's one message is both
// copies, and is in the inbox, so it qualifies there.
func isReceivedCheck(id email.ID, hdr mail.Header, inbox map[email.ID]bool, folders map[email.ID][]string) bool {
	if inbox[id] {
		return true
	}
	for _, folder := range folders[id] {
		if isInboxFolderName(folder) {
			return true
		}
	}
	if hdr.Get("Received") == "" && hdr.Get("Delivered-To") == "" {
		return false
	}
	for _, folder := range folders[id] {
		if isSentFolderName(folder) && !isInboxFolderName(folder) {
			return false
		}
	}
	return true
}

func isInboxFolderName(folder string) bool {
	return strings.EqualFold(folder, "inbox") || strings.HasSuffix(strings.ToLower(folder), "/inbox")
}

// isSentFolderName goes by the folder's own name, wherever it is: it only tells
// the sent copy of a check message from the one that arrived.
func isSentFolderName(folder string) bool {
	own := folder[strings.LastIndex(folder, "/")+1:]
	return label.HasUsualName(label.RoleSent, own) || label.HasUsualName(label.RoleDrafts, own)
}

// inboxIDSet is the newest inbox IDs, through the cheap listing first and
// the folder download only when that listing says nothing.
func inboxIDSet(client mailclient.MailClient) map[email.ID]bool {
	set := map[email.ID]bool{}
	if ids, err := client.LatestInboxIDs(context.Background(), 50); err == nil {
		for _, id := range ids {
			set[id] = true
		}
	}
	if len(set) == 0 {
		if ids, err := client.FetchAndDownloadEmails(client.InboxFolder(), ""); err == nil {
			for _, id := range ids {
				set[id] = true
			}
		}
	}
	return set
}

// checkFolders is the folder each recent message is in, when the cheap
// inbox listing did not already settle the received copy. It is empty
// when the account listing fails: the Received headers then decide.
func checkFolders(client mailclient.MailClient, inbox map[email.ID]bool) map[email.ID][]string {
	folders := map[email.ID][]string{}
	if len(inbox) > 0 {
		return folders
	}
	refs, err := client.FetchLatestAccountEmails(20)
	if err != nil {
		return folders
	}
	for _, ref := range refs {
		folders[ref.MessageID] = append(folders[ref.MessageID], ref.Folder)
	}
	return folders
}

// trashCheckMessages moves every copy of the check message found to the
// trash, grouped by the folder each copy is in. A failure only warns: the
// check's verdict does not depend on tidying up after it.
func (s SendAsService) trashCheckMessages(client mailclient.MailClient, hits []checkHit) {
	if len(hits) == 0 {
		return
	}
	trash, err := organize.ResolveTrashTarget(client)
	if err != nil {
		s.rep().Warnf("The check messages are left where they are: %v", err)
		return
	}
	groups := map[string][]email.ID{}
	var sources []string
	sent, sentErr := organize.ResolveSentTarget(client)
	for _, hit := range hits {
		source := hit.folder
		if source == "" && hit.received {
			source = client.InboxFolder().String()
		}
		if source == "" {
			if sentErr != nil {
				s.rep().Warnf("The sent copy of a check message is left where it is: %v", sentErr)
				continue
			}
			source = sent.String()
		}
		if !slices.Contains(sources, source) {
			sources = append(sources, source)
		}
		groups[source] = append(groups[source], hit.id)
	}
	for _, source := range sources {
		if strings.EqualFold(source, trash.String()) {
			continue
		}
		if err := client.MoveEmail(groups[source], label.FromServer(source), trash); err != nil {
			s.rep().Warnf("could not move the send-as check message(s) from %s to the trash (%v); search for the check token to find them", source, err)
		}
	}
}

// updateSendAs runs update over the account freshly loaded from
// config.json, saves through the one writer of shared config, and mirrors
// the result into the session's in-memory accounts. It returns the saved
// account. Every write of an account's send-as list goes through here, so
// a caller checks what is already present against the account on disk —
// the freshly loaded one update sees — not only the in-memory one.
func (s SendAsService) updateSendAs(config *cfg_g.Config, accountName string, update func(*cfg_acc.AccountConfig)) (*cfg_acc.AccountConfig, error) {
	_, configPath, err := cfg_g.ResolveConfigPath(config)
	if err != nil {
		return nil, err
	}
	fc, err := cfg_g.LoadConfigFile(configPath)
	if err != nil {
		return nil, err
	}
	acc, err := cfg_g.Lookup(*fc.Accounts, accountName)
	if err != nil {
		return nil, err
	}
	update(acc)
	if err := cfg_g.SaveConfigFile(configPath, fc); err != nil {
		return nil, err
	}
	if inMemory, err := cfg_g.Lookup(config.Accounts, accountName); err == nil {
		inMemory.SendAs = slices.Clone(acc.SendAs)
	}
	return acc, nil
}

// recordSendAs appends (or, on --recheck or for an imported entry,
// refreshes) the verified entry through updateSendAs.
func (s SendAsService) recordSendAs(config *cfg_g.Config, accountName, addr string, opts cli.SendAsAddOptions) error {
	verified := s.now().UTC().Format(time.RFC3339)
	name := strings.TrimSpace(opts.Name)
	acc, err := s.updateSendAs(config, accountName, func(acc *cfg_acc.AccountConfig) {
		recorded := false
		for i := range acc.SendAs {
			if !strings.EqualFold(acc.SendAs[i].Address, addr) {
				continue
			}
			acc.SendAs[i].Address = addr
			acc.SendAs[i].Verified = verified
			if name != "" {
				acc.SendAs[i].Name = name
			}
			recorded = true
		}
		if !recorded {
			acc.SendAs = append(acc.SendAs, cfg_acc.SendAsAddress{Address: addr, Name: name, Verified: verified})
		}
	})
	if err != nil {
		return err
	}
	s.rep().Successf("%s is a verified send address of %s.", addr, acc.Name)
	return nil
}

// Import copies the send-as addresses the server lists into the selected
// account's send-as list. No mail is sent and nothing the server no
// longer lists is removed: imported addresses are stored with Verified
// empty and are usable at once, which `send-as add` can still test. The
// write is a local config fact the server reported, so --read-only
// allows it like `account display-name`; --dry-run only lists.
func (s SendAsService) Import(config *cfg_g.Config) error {
	acc, err := selectedSendAsAccount(config)
	if err != nil {
		return err
	}
	if err = refuseMboxSendAs(acc); err != nil {
		return err
	}
	client, clientAcc, err := s.clientFor(config, acc.Name)
	if err != nil {
		return err
	}
	if clientAcc != nil {
		acc = *clientAcc
	}
	if err = refuseMboxSendAs(acc); err != nil {
		return err
	}
	lister, ok := mailclient.SendAsListerFor(client)
	if !ok {
		return fmt.Errorf("%s does not list its send-as addresses; add each with feral account send-as add <address>", acc.Name)
	}
	listed, err := lister.SendAsAddresses()
	if err != nil {
		return fmt.Errorf("list the send-as addresses %s allows: %w", acc.Name, err)
	}
	toAdd := s.importCandidates(acc, listed)
	s.warnUnlistedSendAs(acc, listed)
	if len(toAdd) == 0 {
		s.rep().Infof("Nothing new: every address %s allows is already known.", acc.Name)
		return nil
	}
	if config.DryRun {
		for _, addr := range toAdd {
			s.rep().Infof("Would add %s", addr)
		}
		return nil
	}
	added, err := s.recordImportedSendAs(config, acc.Name, toAdd)
	if err != nil {
		return err
	}
	if len(added) == 0 {
		s.rep().Infof("Nothing new: every address %s allows is already known.", acc.Name)
		return nil
	}
	for _, addr := range added {
		s.rep().Successf("Added %s (listed by the server, not test-sent).", addr)
	}
	s.rep().Successf("Added %d address(es) to %s.", len(added), acc.Name)
	return nil
}

// importCandidates is what an import of listed would add, in server
// order: wildcards are reported, never stored; the primary address, an
// address already recorded, and a repeat within listed are skipped
// silently.
func (s SendAsService) importCandidates(acc cfg_acc.AccountConfig, listed []string) []string {
	var toAdd []string
	seen := map[string]bool{}
	primary := acc.GetSendAddress()
	for _, entry := range listed {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "*@") {
			domain := strings.TrimSpace(strings.TrimPrefix(trimmed, "*@"))
			s.rep().Infof("%s: any address at %s is allowed; add one with feral account send-as add <address>", trimmed, domain)
			continue
		}
		addr := cfg_acc.NormalizeSendAsAddress(trimmed)
		if seen[addr] || strings.EqualFold(addr, primary) {
			continue
		}
		if _, exists := acc.SendAsFor(addr); exists {
			continue
		}
		seen[addr] = true
		toAdd = append(toAdd, addr)
	}
	return toAdd
}

// warnUnlistedSendAs reports every recorded send-as address the server
// no longer lists — a wildcard covering it counts as listed — without
// removing any of them.
func (s SendAsService) warnUnlistedSendAs(acc cfg_acc.AccountConfig, listed []string) {
	for _, sa := range acc.SendAs {
		addr := strings.TrimSpace(sa.Address)
		if addr == "" || mailclient.SendAsListed(listed, addr) {
			continue
		}
		s.rep().Warnf("%s is no longer listed by the server; remove it with feral account send-as rm %s", addr, addr)
	}
}

// recordImportedSendAs appends each of toAdd that the freshly loaded
// account does not already hold, with Verified empty, and returns the
// addresses it actually added.
func (s SendAsService) recordImportedSendAs(config *cfg_g.Config, accountName string, toAdd []string) ([]string, error) {
	var added []string
	_, err := s.updateSendAs(config, accountName, func(acc *cfg_acc.AccountConfig) {
		for _, addr := range toAdd {
			if _, exists := acc.SendAsFor(addr); exists || strings.EqualFold(addr, acc.GetSendAddress()) {
				continue
			}
			acc.SendAs = append(acc.SendAs, cfg_acc.SendAsAddress{Address: addr})
			added = append(added, addr)
		}
	})
	return added, err
}

// List writes the selected account's primary send address and each
// send-as address with its verified date, or as listed by the server
// when it was imported without a test send.
func (s SendAsService) List(config *cfg_g.Config) error {
	acc, err := selectedSendAsAccount(config)
	if err != nil {
		return err
	}
	out := s.out()
	fmt.Fprintf(out, "Account %s\n", acc.Name)
	primary := acc.GetSendAddress()
	if primary == "" {
		fmt.Fprintln(out, "Primary: (none set)")
	} else {
		fmt.Fprintf(out, "Primary: %s\n", primary)
	}
	if len(acc.SendAs) == 0 {
		fmt.Fprintln(out, "Send-as addresses: (none)")
		return nil
	}
	fmt.Fprintln(out, "Send-as addresses:")
	for _, sa := range acc.SendAs {
		line := "  " + sa.Address
		if sa.Name != "" {
			line += " (" + sa.Name + ")"
		}
		if sa.Verified != "" {
			line += " verified " + sa.Verified
		} else {
			line += " listed by server"
		}
		fmt.Fprintln(out, line)
	}
	return nil
}

// Remove drops a send-as address of the selected account. It
// writes only the configuration, so --read-only allows it and --dry-run
// refuses, as `account display-name` does.
func (s SendAsService) Remove(config *cfg_g.Config, address string) error {
	if config == nil {
		return errors.New("no configuration")
	}
	if config.DryRun {
		return fmt.Errorf("account send-as rm refused under --dry-run: it writes the configuration")
	}
	addr, err := normalizeSendAsInput(address)
	if err != nil {
		return err
	}
	_, configPath, err := cfg_g.ResolveConfigPath(config)
	if err != nil {
		return err
	}
	selected, err := selectedSendAsAccount(config)
	if err != nil {
		return err
	}
	fc, err := cfg_g.LoadConfigFile(configPath)
	if err != nil {
		return err
	}
	acc, err := cfg_g.Lookup(*fc.Accounts, selected.Name)
	if err != nil {
		return err
	}
	at := -1
	for i := range acc.SendAs {
		if strings.EqualFold(acc.SendAs[i].Address, addr) {
			at = i
			break
		}
	}
	if at < 0 {
		return fmt.Errorf("%s is not a send-as address of %s", addr, acc.Name)
	}
	acc.SendAs = slices.Delete(slices.Clone(acc.SendAs), at, at+1)
	if err := cfg_g.SaveConfigFile(configPath, fc); err != nil {
		return err
	}
	if inMemory, err := cfg_g.Lookup(config.Accounts, acc.Name); err == nil {
		inMemory.SendAs = slices.Clone(acc.SendAs)
	}
	s.rep().Successf("Removed %s as a send address of %s.", addr, acc.Name)
	return nil
}
