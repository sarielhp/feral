package runner

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// sendAsTrialSubjectPrefix is the subject every trial message carries,
// followed by its own token, the way the check in send_as.go carries one.
const sendAsTrialSubjectPrefix = "feral send-as test "

// sendAsTrialClients is the sender and receiver the trial resolved, and
// whether they are one account — in which case there is one client and
// one set of copies to trash.
type sendAsTrialClients struct {
	sender      mailclient.MailClient
	receiver    mailclient.MailClient
	senderAcc   cfg_acc.AccountConfig
	receiverAcc cfg_acc.AccountConfig
	sameAccount bool
}

// sendAsTrialTarget is one address being tested: the token its message
// carries, what sending it did, and what the receiver has shown for it.
type sendAsTrialTarget struct {
	addr     string
	token    string
	sendErr  error
	unknown  bool
	received *checkHit
	hits     []checkHit
	seen     map[email.ID]bool
}

// outstanding reports whether the receiver should still be polled for
// this address: it was sent, or its send failed in a way that may still
// have sent it. A send that definitely failed is not polled for.
func (t *sendAsTrialTarget) outstanding() bool {
	return t.sendErr == nil || t.unknown
}

// arrivedIntact reports whether the received copy came back with this
// address as its From.
func (t *sendAsTrialTarget) arrivedIntact() bool {
	return t.received != nil && strings.EqualFold(t.received.fromAddr, t.addr)
}

func (t *sendAsTrialTarget) subject() string {
	return sendAsTrialSubjectPrefix + t.token
}

// Test sends a test message from each of the selected account's From
// addresses to the --to account and reports, per address, whether it
// arrived there with its From intact. Every send-as address that arrived
// intact gets its verified date recorded, and the copies are trashed in
// both accounts unless Keep is set. Under --dry-run it only lists what
// it would send; under --read-only it is refused, because it sends mail.
func (s SendAsService) Test(config *cfg_g.Config, opts cli.SendAsTestOptions) error {
	sender, receiver, addrs, err := validateSendAsTrial(config, opts)
	if err != nil {
		return err
	}
	wait := sendAsWait(opts.Wait)
	if config.DryRun {
		s.printTrialDryRun(receiver, addrs)
		return nil
	}
	clients, err := s.trialClientsFor(config, sender, receiver)
	if err != nil {
		return err
	}
	targets := s.sendTrialMessages(clients, addrs)
	s.awaitTrialArrivals(clients, targets, wait)
	failed := s.reportTrialResults(targets, clients.receiverAcc, wait)
	recordErr := s.recordTrialVerified(config, clients, targets)
	if !opts.Keep {
		s.cleanupTrialMessages(clients, targets)
	}
	if recordErr != nil {
		return recordErr
	}
	if failed > 0 {
		return fmt.Errorf("send-as test: %d of %d address(es) failed", failed, len(targets))
	}
	return nil
}

// validateSendAsTrial is every refusal that needs no client, in the order
// they are reported: the sender (never an mbox file), the --to account,
// and the addresses, which must all be From addresses of the sender.
func validateSendAsTrial(config *cfg_g.Config, opts cli.SendAsTestOptions) (cfg_acc.AccountConfig, cfg_acc.AccountConfig, []string, error) {
	empty := cfg_acc.AccountConfig{}
	if config == nil {
		return empty, empty, nil, errors.New("no configuration")
	}
	sender, err := selectedSendAsAccount(config)
	if err != nil {
		return empty, empty, nil, err
	}
	if err = refuseMboxSendAs(sender); err != nil {
		return empty, empty, nil, err
	}
	if strings.TrimSpace(opts.To) == "" {
		return empty, empty, nil, errors.New("--to <account> is required: the account the test messages are sent to")
	}
	found, err := cfg_g.Lookup(config.Accounts, opts.To)
	if err != nil {
		return empty, empty, nil, err
	}
	addrs, err := trialAddresses(sender, opts.Addresses)
	if err != nil {
		return empty, empty, nil, err
	}
	return sender, *found, addrs, nil
}

// trialAddresses is what to test, normalized and deduped: every From
// address of acc in order (primary first) when none were named, else the
// named ones in the order given, each refused if it is not a From
// address of acc.
func trialAddresses(acc cfg_acc.AccountConfig, requested []string) ([]string, error) {
	canonical := map[string]string{}
	var all []string
	for _, addr := range acc.FromAddresses() {
		norm := cfg_acc.NormalizeSendAsAddress(addr)
		if norm == "" {
			continue
		}
		if _, dup := canonical[norm]; dup {
			continue
		}
		canonical[norm] = norm
		all = append(all, norm)
	}
	if len(requested) == 0 {
		if len(all) == 0 {
			return nil, fmt.Errorf("account %s has no From addresses to test", acc.Name)
		}
		return all, nil
	}
	var out []string
	picked := map[string]bool{}
	for _, want := range requested {
		norm := cfg_acc.NormalizeSendAsAddress(want)
		if parsed, err := normalizeSendAsInput(want); err == nil {
			norm = parsed
		}
		addr, ok := canonical[norm]
		if !ok {
			return nil, fmt.Errorf("%s is not a From address of %s; see feral account send-as list", strings.TrimSpace(want), acc.Name)
		}
		if picked[addr] {
			continue
		}
		picked[addr] = true
		out = append(out, addr)
	}
	return out, nil
}

func (s SendAsService) printTrialDryRun(receiver cfg_acc.AccountConfig, addrs []string) {
	for _, addr := range addrs {
		fmt.Fprintf(s.out(), "Would send a test message from %s to %s (%s)\n", addr, receiver.GetSendAddress(), receiver.Name)
	}
}

// trialClientsFor refuses a sender that may not send (read-only by flag,
// by its own setting, or by its client) and builds both clients. When
// the receiver is the sender there is one client, reused. A receiver
// that refuses changes is still built: reading it is all the trial
// needs, and only its cleanup is skipped.
func (s SendAsService) trialClientsFor(config *cfg_g.Config, sender, receiver cfg_acc.AccountConfig) (sendAsTrialClients, error) {
	clients := sendAsTrialClients{senderAcc: sender, receiverAcc: receiver}
	if config.ReadOnly {
		return clients, fmt.Errorf("account send-as test refused under --read-only: it sends test messages")
	}
	if sender.RefusesChanges() {
		return clients, fmt.Errorf("account %s refuses changes (read-only); it cannot send test messages", sender.Name)
	}
	senderClient, resolved, err := s.clientFor(config, sender.Name)
	if err != nil {
		return clients, err
	}
	clients.sender = senderClient
	if resolved != nil {
		clients.senderAcc = *resolved
	}
	if err = refuseSendAsClient(clients.senderAcc, clients.sender); err != nil {
		return clients, err
	}
	if clients.senderAcc.RefusesChanges() {
		return clients, fmt.Errorf("account %s refuses changes (read-only); it cannot send test messages", clients.senderAcc.Name)
	}
	if err = clients.senderAcc.CheckSendAddress(); err != nil {
		return clients, err
	}
	if strings.TrimSpace(clients.receiverAcc.GetSendAddress()) == "" {
		return clients, fmt.Errorf("account %s (--to) has no send address to receive the test messages", clients.receiverAcc.Name)
	}
	clients.sameAccount = strings.EqualFold(clients.senderAcc.Name, clients.receiverAcc.Name)
	if clients.sameAccount {
		clients.receiver = clients.sender
		return clients, nil
	}
	receiverClient, resolvedReceiver, err := s.clientFor(config, receiver.Name)
	if err != nil {
		return clients, err
	}
	clients.receiver = receiverClient
	if resolvedReceiver != nil {
		clients.receiverAcc = *resolvedReceiver
	}
	return clients, nil
}

// sendTrialMessages sends one test message per address. A failure marks
// only its own address, and the rest are still sent.
func (s SendAsService) sendTrialMessages(clients sendAsTrialClients, addrs []string) []*sendAsTrialTarget {
	targets := make([]*sendAsTrialTarget, 0, len(addrs))
	for _, addr := range addrs {
		target := &sendAsTrialTarget{addr: addr, token: s.token(), seen: map[email.ID]bool{}}
		s.sendTrialMessage(clients, target)
		targets = append(targets, target)
	}
	return targets
}

// sendTrialMessage sends target's test message: From its address (under
// its send-as name, else the account's sender name), To the receiver.
// An outcome-unknown failure is recorded as such, so the address is
// still polled for: the message may have been sent after all.
func (s SendAsService) sendTrialMessage(clients sendAsTrialClients, target *sendAsTrialTarget) {
	sender := clients.senderAcc
	receiver := clients.receiverAcc
	comp := &email.ComposeMessage{
		From:    email.FormatAddress(trialSenderName(sender, target.addr), target.addr),
		To:      receiver.GetSendAddress(),
		Subject: target.subject(),
		Body: "This message tests that feral may send mail as " + target.addr + " from the " + sender.Name + " account.\n" +
			"It is sent to " + receiver.GetSendAddress() + " (" + receiver.Name + ") to check that it arrives with that From address intact.\n" +
			"Feral will delete this message after the check.\n",
	}
	raw, err := comp.BuildRFC822()
	if err != nil {
		target.sendErr = fmt.Errorf("building the send-as test message as %s: %w", target.addr, err)
		return
	}
	if err := clients.sender.SendEmail(raw); err != nil {
		target.sendErr = err
		target.unknown = errors.Is(err, mailclient.ErrSendOutcomeUnknown)
	}
}

func trialSenderName(acc cfg_acc.AccountConfig, addr string) string {
	if entry, ok := acc.SendAsFor(addr); ok {
		if name := strings.TrimSpace(entry.Name); name != "" {
			return name
		}
	}
	return acc.GetSenderName()
}

// awaitTrialArrivals polls the receiver for every outstanding token
// until all have arrived or the one shared wait is used up.
func (s SendAsService) awaitTrialArrivals(clients sendAsTrialClients, targets []*sendAsTrialTarget, wait time.Duration) {
	poll := s.pollInterval()
	var waited time.Duration
	for {
		s.pollTrialArrivalsOnce(clients.receiver, targets)
		if allTrialArrived(targets) {
			return
		}
		if waited >= wait {
			return
		}
		s.rep().Printf(".")
		pause := min(poll, wait-waited)
		s.sleep(pause)
		waited += pause
	}
}

func (s SendAsService) pollTrialArrivalsOnce(client mailclient.MailClient, targets []*sendAsTrialTarget) {
	for _, target := range targets {
		if target.received != nil || !target.outstanding() {
			continue
		}
		hits, _ := s.pollSendAsCheck(client, target.subject())
		mergeTrialHits(target, hits)
		target.received = trialReceivedFor(target, hits)
	}
}

func mergeTrialHits(target *sendAsTrialTarget, hits []checkHit) {
	for _, hit := range hits {
		if target.seen[hit.id] {
			continue
		}
		target.seen[hit.id] = true
		target.hits = append(target.hits, hit)
	}
}

// trialReceivedFor picks the received copy for target among hits: the
// one that arrived From target's address if there is one — the search
// can return another address's copy of a shared subject — else the
// first received copy, which is the rewritten verdict.
func trialReceivedFor(target *sendAsTrialTarget, hits []checkHit) *checkHit {
	var first *checkHit
	for i := range hits {
		if !hits[i].received {
			continue
		}
		if first == nil {
			found := hits[i]
			first = &found
		}
		if strings.EqualFold(hits[i].fromAddr, target.addr) {
			found := hits[i]
			return &found
		}
	}
	return first
}

func allTrialArrived(targets []*sendAsTrialTarget) bool {
	for _, target := range targets {
		if target.outstanding() && target.received == nil {
			return false
		}
	}
	return true
}

// reportTrialResults writes one line per address, in address order, and
// the summary, and returns how many did not arrive intact.
func (s SendAsService) reportTrialResults(targets []*sendAsTrialTarget, receiver cfg_acc.AccountConfig, wait time.Duration) int {
	out := s.out()
	ok, failed := 0, 0
	for _, target := range targets {
		fmt.Fprint(out, trialResultLine(target, receiver, wait))
		if target.arrivedIntact() {
			ok++
		} else {
			failed++
		}
	}
	fmt.Fprintf(out, "%d of %d arrived with From intact.\n", ok, len(targets))
	return failed
}

func trialResultLine(target *sendAsTrialTarget, receiver cfg_acc.AccountConfig, wait time.Duration) string {
	switch {
	case target.arrivedIntact():
		return fmt.Sprintf("  %-10s%s\n", "ok", target.addr)
	case target.received != nil:
		return fmt.Sprintf("  %-10s%s -> arrived as %s\n", "rewritten", target.addr, trialFromOrUnknown(target.received.fromAddr))
	case target.sendErr != nil:
		return fmt.Sprintf("  %-10s%s: %s\n", "not sent", target.addr, trialSendReason(target))
	default:
		return fmt.Sprintf("  %-10s%s (not in %s's inbox after %s; check its spam folder)\n", "missing", target.addr, receiver.Name, wait)
	}
}

func trialFromOrUnknown(fromAddr string) string {
	if strings.TrimSpace(fromAddr) == "" {
		return "unknown"
	}
	return fromAddr
}

func trialSendReason(target *sendAsTrialTarget) string {
	if target.unknown {
		return "outcome unknown, may have been sent"
	}
	return target.sendErr.Error()
}

// recordTrialVerified stamps the verified date on every send-as entry
// that arrived intact — never the primary, which has no entry — in one
// save, and says which it recorded.
func (s SendAsService) recordTrialVerified(config *cfg_g.Config, clients sendAsTrialClients, targets []*sendAsTrialTarget) error {
	sender := clients.senderAcc
	recorded := trialRecordedAddrs(sender, targets)
	if len(recorded) == 0 {
		return nil
	}
	verified := s.now().UTC().Format(time.RFC3339)
	mark := map[string]bool{}
	for _, addr := range recorded {
		mark[cfg_acc.NormalizeSendAsAddress(addr)] = true
	}
	_, err := s.updateSendAs(config, sender.Name, func(acc *cfg_acc.AccountConfig) {
		for i := range acc.SendAs {
			if mark[cfg_acc.NormalizeSendAsAddress(acc.SendAs[i].Address)] {
				acc.SendAs[i].Verified = verified
			}
		}
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(s.out(), "Recorded the verified date for: %s\n", strings.Join(recorded, ", "))
	return nil
}

func trialRecordedAddrs(sender cfg_acc.AccountConfig, targets []*sendAsTrialTarget) []string {
	var recorded []string
	for _, target := range targets {
		if !target.arrivedIntact() {
			continue
		}
		if strings.EqualFold(target.addr, sender.GetSendAddress()) {
			continue
		}
		if _, exists := sender.SendAsFor(target.addr); exists {
			recorded = append(recorded, target.addr)
		}
	}
	return recorded
}

// cleanupTrialMessages trashes every copy the trial left: the
// receiver's hits on the receiver, and the sender's own copies (its
// Sent folder) searched by token. When both are one account the hits
// already include the Sent copies, so it trashes once. A receiver that
// refuses changes keeps its copies, warned about once.
func (s SendAsService) cleanupTrialMessages(clients sendAsTrialClients, targets []*sendAsTrialTarget) {
	if clients.sameAccount {
		s.trashCheckMessages(clients.receiver, trialAggregateHits(targets))
		return
	}
	refuses := mailclient.Refuses(clients.receiver)
	if refuses {
		s.rep().Warnf("account %s refuses changes (read-only); the test messages it received were not trashed", clients.receiverAcc.Name)
	}
	if !refuses {
		s.trashCheckMessages(clients.receiver, trialAggregateHits(targets))
	}
	s.trashCheckMessages(clients.sender, s.trialSentHits(clients.sender, targets))
}

// trialSentHits is one search of the sender per sent token: its own
// copies of the test messages, the Sent copies a round of polling the
// receiver never sees.
func (s SendAsService) trialSentHits(client mailclient.MailClient, targets []*sendAsTrialTarget) []checkHit {
	var hits []checkHit
	seen := map[email.ID]bool{}
	for _, target := range targets {
		if !target.outstanding() {
			continue
		}
		found, _ := s.pollSendAsCheck(client, target.subject())
		for _, hit := range found {
			if !seen[hit.id] {
				seen[hit.id] = true
				hits = append(hits, hit)
			}
		}
	}
	return hits
}

func trialAggregateHits(targets []*sendAsTrialTarget) []checkHit {
	var hits []checkHit
	seen := map[email.ID]bool{}
	for _, target := range targets {
		for _, hit := range target.hits {
			if !seen[hit.id] {
				seen[hit.id] = true
				hits = append(hits, hit)
			}
		}
	}
	return hits
}
