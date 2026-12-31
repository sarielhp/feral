package jmap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"
	"net/mail"
	"strings"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	myme "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"

	"git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/email"
	"git.sr.ht/~rockorager/go-jmap/mail/emailsubmission"
)

// forEachNotUpdated iterates resp.Responses for *email.SetResponse and calls fn
// for each entry in NotUpdated.
func forEachNotUpdated(resp *jmap.Response, fn func(id jmap.ID, errSet *jmap.SetError)) {
	forEachSetError(resp, notUpdatedErrors, fn)
}

// forEachNotDestroyedEmail iterates resp.Responses for *email.SetResponse and calls fn
// for each entry in NotDestroyed.
func forEachNotDestroyedEmail(resp *jmap.Response, fn func(id jmap.ID, errSet *jmap.SetError)) {
	forEachSetError(resp, notDestroyedErrors, fn)
}

func notUpdatedErrors(r *email.SetResponse) map[jmap.ID]*jmap.SetError { return r.NotUpdated }

func notDestroyedErrors(r *email.SetResponse) map[jmap.ID]*jmap.SetError { return r.NotDestroyed }

// forEachSetError calls fn for every entry of the per-ID error map that errors
// selects from a SetResponse, ignoring responses that are not a SetResponse.
func forEachSetError(resp *jmap.Response, errors func(*email.SetResponse) map[jmap.ID]*jmap.SetError, fn func(id jmap.ID, errSet *jmap.SetError)) {
	for _, inv := range resp.Responses {
		r, ok := inv.Args.(*email.SetResponse)
		if !ok {
			continue
		}
		for id, errSet := range errors(r) {
			fn(id, errSet)
		}
	}
}

type candidateInfo struct {
	rule    cfg_acc.Rule
	sender  string
	subject string
	source  jmap.ID
}

func (c *client) CheckAndApplyRules(messageIDs []myme.ID, source label.Folder, _ string) ([]myme.ID, error) {
	if len(messageIDs) == 0 {
		return messageIDs, nil
	}
	if err := c.init(); err != nil {
		return nil, err
	}

	candidates, matchedIDs, remainingIDs := c.loadCandidates(messageIDs)
	if len(matchedIDs) == 0 {
		return remainingIDs, nil
	}

	if source.String() != "" {
		sid, err := c.getMailboxID(source.String())
		if err != nil {
			return messageIDs, err
		}
		for id, candidate := range candidates {
			candidate.source = sid
			candidates[id] = candidate
		}
	}
	currentMailboxIDs, err := c.fetchCurrentMailboxIDs(toJmapIDs(matchedIDs))
	if err != nil {
		remainingIDs = append(remainingIDs, matchedIDs...)
		return remainingIDs, err
	}

	return c.applyRuleMoves(matchedIDs, candidates, currentMailboxIDs, remainingIDs), nil
}

func (c *client) loadCandidates(messageIDs []myme.ID) (map[myme.ID]candidateInfo, []myme.ID, []myme.ID) {
	dec := new(mime.WordDecoder)
	candidates := make(map[myme.ID]candidateInfo)
	var matchedIDs, remainingIDs []myme.ID

	for _, id := range messageIDs {
		data, rErr := msg.Read(c.config.AccountCache, id)
		if rErr != nil {
			remainingIDs = append(remainingIDs, id)
			continue
		}
		parsed, errParse := mail.ReadMessage(bytes.NewReader(data))
		if errParse != nil {
			remainingIDs = append(remainingIDs, id)
			continue
		}
		fromHeader := parsed.Header.Get("From")
		sender := myme.ParseEmailAddress(fromHeader)
		subject := myme.DecodeHeader(dec, parsed.Header.Get("Subject"))
		listID := myme.ParseListID(parsed.Header.Get("List-Id"))

		if matchedRule := cfg_acc.MatchRules(c.config.Rules, cfg_acc.RuleInput{Sender: sender, Subject: subject, ListID: listID}); matchedRule != nil {
			candidates[id] = candidateInfo{rule: *matchedRule, sender: sender, subject: subject}
			matchedIDs = append(matchedIDs, id)
		} else {
			remainingIDs = append(remainingIDs, id)
		}
	}
	return candidates, matchedIDs, remainingIDs
}

func toJmapIDs(ids []myme.ID) []jmap.ID {
	out := make([]jmap.ID, len(ids))
	for i, id := range ids {
		out[i] = jmap.ID(id)
	}
	return out
}

const jmapBatchLimit = 500

func (c *client) fetchCurrentMailboxIDs(jmapIDs []jmap.ID) (map[string]map[string]bool, error) {
	out := make(map[string]map[string]bool, len(jmapIDs))
	for start := 0; start < len(jmapIDs); start += jmapBatchLimit {
		chunk := jmapIDs[start:min(start+jmapBatchLimit, len(jmapIDs))]
		req := &jmap.Request{}
		req.Invoke(&email.Get{
			Account:    c.accID,
			IDs:        chunk,
			Properties: []string{"mailboxIds"},
		})
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		// A method-level error must reach CheckAndApplyRules like a
		// transport failure does, instead of handing back an empty map
		// after which rule moves are applied blind.
		if err := methodOutcomeError(resp, "Email/get", (*email.GetResponse)(nil)); err != nil {
			return nil, err
		}
		for _, inv := range resp.Responses {
			if gr, ok := inv.Args.(*email.GetResponse); ok {
				for _, em := range gr.List {
					mbs := make(map[string]bool, len(em.MailboxIDs))
					for mbID := range em.MailboxIDs {
						mbs[string(mbID)] = true
					}
					out[string(em.ID)] = mbs
				}
			}
		}
	}
	return out, nil
}

func (c *client) sendRulePatchBatches(updates map[jmap.ID]jmap.Patch) map[jmap.ID]bool {
	failedSet := make(map[jmap.ID]bool)
	keys := make([]jmap.ID, 0, len(updates))
	for k := range updates {
		keys = append(keys, k)
	}
	for start := 0; start < len(keys); start += jmapBatchLimit {
		chunkKeys := keys[start:min(start+jmapBatchLimit, len(keys))]
		chunkMap := make(map[jmap.ID]jmap.Patch, len(chunkKeys))
		for _, k := range chunkKeys {
			chunkMap[k] = updates[k]
		}
		req := &jmap.Request{}
		req.Invoke(&email.Set{Account: c.accID, Update: chunkMap})
		resp, err := c.client.Do(req)
		if err == nil {
			// A method-level error refuses the whole chunk without naming an
			// ID; read only per ID, every message in it counted as moved.
			err = checkedEmailSet(resp, chunkKeys, nil)
		}
		if err != nil {
			if c.config.Verbose {
				c.rep.Warnf("    JMAP Rule: Batch move failed: %v\n", err)
			}
			for _, k := range chunkKeys {
				failedSet[k] = true
			}
			continue
		}
		forEachNotUpdated(resp, func(failedID jmap.ID, errSet *jmap.SetError) {
			failedSet[failedID] = true
			if c.config.Verbose {
				c.rep.Warnf("    JMAP Rule: Move failed for %s: %s\n", failedID, safeStr(errSet.Description))
			}
		})
	}
	return failedSet
}

func (c *client) applyRuleMoves(matchedIDs []myme.ID, candidates map[myme.ID]candidateInfo, currentMailboxIDs map[string]map[string]bool, remainingIDs []myme.ID) []myme.ID {
	updates := make(map[jmap.ID]jmap.Patch)
	moved := make([]myme.ID, 0, len(matchedIDs))
	for _, id := range matchedIDs {
		candidate := candidates[id]
		targetID, err := c.getOrCreateMailbox(candidate.rule.Label)
		if err != nil {
			c.rep.Warnf("    JMAP Rule: Failed to resolve/create mailbox %q: %v\n", candidate.rule.Label, err)
			remainingIDs = append(remainingIDs, id)
			continue
		}
		mbs := currentMailboxIDs[string(id)]
		if candidate.source == targetID || (mbs[string(targetID)] && !mbs[string(candidate.source)]) {
			if c.config.Verbose {
				c.rep.Infof("JMAP Rule match has 0 effect (already in %q) for message %s. Keeping message as-is.\n", candidate.rule.Label, id)
			}
			remainingIDs = append(remainingIDs, id)
			continue
		}
		updates[jmap.ID(id)] = buildMovePatch(targetID, candidate.source)
		moved = append(moved, id)
	}
	if len(updates) == 0 {
		return remainingIDs
	}

	failedSet := c.sendRulePatchBatches(updates)
	for _, id := range moved {
		if failedSet[jmap.ID(id)] {
			remainingIDs = append(remainingIDs, id)
			continue
		}
		candidate := candidates[id]
		ruleDesc := candidate.rule.Sender
		if candidate.rule.Subject != "" {
			ruleDesc = fmt.Sprintf("subject: %s*", candidate.rule.Subject)
		} else if candidate.rule.List != "" {
			ruleDesc = "list " + candidate.rule.List
		}
		c.rep.Successf("JMAP Rule Applied: Message %s (%q) matching '%s' moved to %q\n", id, candidate.subject, ruleDesc, candidate.rule.Label)
	}
	return remainingIDs
}

func (c *client) updateMailboxesBatch(messageIDs []myme.ID, patchFn func(myme.ID) jmap.Patch, destLabelName string) error {
	messageIDs = myme.DedupeIDs(messageIDs)
	var failed []myme.ID
	var opErr error
	for start := 0; start < len(messageIDs); start += jmapBatchLimit {
		chunk := messageIDs[start:min(start+jmapBatchLimit, len(messageIDs))]
		updates := make(map[jmap.ID]jmap.Patch, len(chunk))
		for _, id := range chunk {
			updates[jmap.ID(id)] = patchFn(id)
		}
		req := &jmap.Request{}
		req.Invoke(&email.Set{Account: c.accID, Update: updates})
		resp, err := c.client.Do(req)
		if err == nil {
			err = checkedEmailSet(resp, toJmapIDs(chunk), nil)
		}
		if err != nil {
			// The chunk was refused wholesale and no later chunk is sent:
			// everything from this chunk on failed, and the chunks the
			// server already confirmed must still be reconciled by the
			// caller, so they are not named here.
			failed = append(failed, messageIDs[start:]...)
			return &mailclient.PartialMoveError{Failed: failed, Err: err}
		}
		forEachNotUpdated(resp, func(id jmap.ID, errSet *jmap.SetError) {
			msg := fmt.Sprintf("failed to move message %s to JMAP mailbox %s: %s (type: %s)", id, destLabelName, safeStr(errSet.Description), errSet.Type)
			c.rep.Errorf("    %s\n", msg)
			failed = append(failed, myme.ID(id))
			if opErr == nil {
				opErr = fmt.Errorf("%s", msg)
			}
		})
	}
	if opErr == nil {
		return nil
	}
	return &mailclient.PartialMoveError{Failed: failed, Err: opErr}
}

// setMailboxOperation is the shared helper for MoveEmail and CopyEmail.
// buildPatch receives the resolved destID and returns the patch to apply.
func (c *client) setMailboxOperation(messageIDs []myme.ID, destLabelName string, buildPatch func(jmap.ID) jmap.Patch) error {
	if len(messageIDs) == 0 {
		return nil
	}
	if err := c.init(); err != nil {
		return err
	}

	destID, err := c.getOrCreateMailbox(destLabelName)
	if err != nil {
		return err
	}
	patch := buildPatch(destID)
	return c.updateMailboxesBatch(messageIDs, func(myme.ID) jmap.Patch { return patch }, destLabelName)
}

// buildMovePatch constructs a JMAP patch that adds destID and removes sourceID
// without destroying other mailbox memberships.
func buildMovePatch(destID, sourceID jmap.ID) jmap.Patch {
	patch := jmap.Patch{"mailboxIds/" + string(destID): true}
	if sourceID != "" && sourceID != destID {
		patch["mailboxIds/"+string(sourceID)] = nil
	}
	return patch
}

func (c *client) MoveEmail(messageIDs []myme.ID, source label.Folder, dest label.Folder) error {
	sourceLabelName := source.String()
	destLabelName := dest.String()
	if len(messageIDs) == 0 {
		return nil
	}
	if sourceLabelName == destLabelName {
		if c.config.Verbose {
			c.rep.Printf("    [Debug] MoveEmail: source and destination are the same (%q). Skipping.\n", destLabelName)
		}
		return nil
	}
	if err := c.init(); err != nil {
		return err
	}
	var sourceID jmap.ID
	if sourceLabelName != "" {
		sid, err := c.getMailboxID(sourceLabelName)
		if err != nil {
			return err
		}
		sourceID = sid
	}
	return c.setMailboxOperation(messageIDs, destLabelName, func(destID jmap.ID) jmap.Patch {
		return buildMovePatch(destID, sourceID)
	})
}

func (c *client) CopyEmail(messageIDs []myme.ID, _ label.Folder, dest label.Folder) error {
	destLabelName := dest.String()
	if len(messageIDs) == 0 {
		return nil
	}
	return c.setMailboxOperation(messageIDs, destLabelName, func(destID jmap.ID) jmap.Patch {
		return jmap.Patch{"mailboxIds/" + string(destID): true}
	})
}

func (c *client) ReportSpam(messageIDs []myme.ID, source label.Folder) error {
	if len(messageIDs) == 0 {
		return nil
	}
	if err := c.init(); err != nil {
		return err
	}

	spamFolder, err := c.spamFolder()
	if err != nil {
		return err
	}

	return c.MoveEmail(messageIDs, source, label.FromServer(spamFolder))
}

func (c *client) MoveToInbox(messageIDs []myme.ID, source label.Folder) error {
	sourceLabelName := source.String()
	if len(messageIDs) == 0 {
		return nil
	}
	inboxName := c.inboxName()
	if sourceLabelName == inboxName {
		if c.config.Verbose {
			c.rep.Printf("    [Debug] MoveToInbox: message already in Inbox. Skipping.\n")
		}
		return nil
	}
	if err := c.init(); err != nil {
		return err
	}

	inboxID, err := c.getMailboxID(inboxName)
	if err != nil {
		return err
	}

	unspamID, errUnspam := c.resolveUnspamMailbox()
	if errUnspam != nil {
		c.rep.Warnf("    Warning: failed to get or create JMAP mailbox %q: %v\n", c.config.UnspamLearn, errUnspam)
	}

	var sourceID jmap.ID
	if sourceLabelName != "" {
		sourceID, err = c.getMailboxID(sourceLabelName)
		if err != nil {
			return err
		}
	}
	patch := buildMovePatch(inboxID, sourceID)
	if unspamID != "" && unspamID != sourceID {
		patch["mailboxIds/"+string(unspamID)] = true
	}
	return c.updateMailboxesBatch(messageIDs, func(myme.ID) jmap.Patch { return patch }, inboxName)
}

func (c *client) resolveUnspamMailbox() (jmap.ID, error) {
	if c.config.UnspamLearn == "" {
		return "", nil
	}
	return c.getOrCreateMailbox(c.config.UnspamLearn)
}

// DeleteMessages destroys messages (Email/set destroy); JMAP has no trash
// of its own to pass them through.
func (c *client) DeleteMessages(messageIDs []myme.ID, _ label.Folder) error {
	if len(messageIDs) == 0 {
		return nil
	}
	if err := c.init(); err != nil {
		return err
	}
	messageIDs = myme.DedupeIDs(messageIDs)
	var failed []myme.ID
	var firstErr error
	for start := 0; start < len(messageIDs); start += jmapBatchLimit {
		chunk := messageIDs[start:min(start+jmapBatchLimit, len(messageIDs))]
		ids := make([]jmap.ID, len(chunk))
		for i, id := range chunk {
			ids[i] = jmap.ID(id)
		}
		req := &jmap.Request{}
		req.Invoke(&email.Set{Account: c.accID, Destroy: ids})
		resp, err := c.client.Do(req)
		if err != nil {
			err = fmt.Errorf("JMAP destroy request failed: %w", err)
		} else {
			err = checkedEmailSet(resp, nil, ids)
		}
		if err != nil {
			// The chunk was refused wholesale and no later chunk is sent:
			// everything from this chunk on failed, and the chunks the
			// server already destroyed must still be purged from the
			// indexes by the caller, so they are not named here.
			failed = append(failed, messageIDs[start:]...)
			return &mailclient.PartialMoveError{Failed: failed, Err: err}
		}
		forEachNotDestroyedEmail(resp, func(id jmap.ID, errSet *jmap.SetError) {
			failed = append(failed, myme.ID(id))
			if firstErr == nil {
				firstErr = fmt.Errorf("JMAP could not destroy %s: %s", id, safeStr(errSet.Description))
			}
		})
	}
	if firstErr != nil {
		return &mailclient.PartialMoveError{Failed: failed, Err: firstErr}
	}
	return nil
}

func (c *client) UploadRawEmail(rawBytes []byte, target label.Folder) (myme.ID, error) {
	targetLabel := target.String()
	if err := c.init(); err != nil {
		return "", err
	}
	if err := c.EnsureLabelExists(target); err != nil {
		return "", err
	}

	destMailboxID, err := c.getMailboxID(targetLabel)
	if err != nil {
		return "", err
	}

	uploadResp, err := c.client.Upload(c.accID, bytes.NewReader(rawBytes))
	if err != nil {
		return "", fmt.Errorf("failed to upload email blob to JMAP: %w", err)
	}

	req := &jmap.Request{}
	req.Invoke(&email.Import{
		Account: c.accID,
		Emails: map[string]*email.EmailImport{
			"import1": {
				BlobID:     uploadResp.ID,
				MailboxIDs: map[jmap.ID]bool{destMailboxID: true},
			},
		},
	})
	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed JMAP import request: %w", err)
	}

	id, _, err := c.importedEmailID(resp, rawBytes, destMailboxID)
	if err != nil {
		return "", err
	}
	return myme.ID(id), nil
}

// importedEmailID returns the ID the server assigned to the imported email,
// or of the existing copy when the import reports alreadyExists; existing
// says which.
func (c *client) importedEmailID(resp *jmap.Response, rawBytes []byte, destMailboxID jmap.ID) (id string, existing bool, err error) {
	for _, inv := range resp.Responses {
		if merr, ok := inv.Args.(*jmap.MethodError); ok {
			return "", false, fmt.Errorf("JMAP Email/import failed: %s", merr.Error())
		}
		r, ok := inv.Args.(*email.ImportResponse)
		if !ok {
			continue
		}
		id, existing, err = c.handleImportResponse(r, rawBytes, destMailboxID)
		if err != nil {
			return "", false, err
		}
		if id != "" {
			return id, existing, nil
		}
	}
	return "", false, fmt.Errorf("import completed without assigned ID")
}

func (c *client) handleImportResponse(r *email.ImportResponse, rawBytes []byte, destMailboxID jmap.ID) (id string, existing bool, err error) {
	if len(r.Created) > 0 && r.Created["import1"] != nil {
		return string(r.Created["import1"].ID), false, nil
	}
	for key, jErr := range r.NotCreated {
		if jErr == nil {
			return "", false, fmt.Errorf("JMAP import missing reason for refusal")
		}
		if jErr.Type == "alreadyExists" {
			linkedID, linkErr := c.linkExistingEmailToMailbox(rawBytes, destMailboxID)
			if linkErr != nil {
				return "", false, fmt.Errorf("email already exists in account, but failed to link: %w", linkErr)
			}
			return linkedID, true, nil
		}
		desc := ""
		if jErr.Description != nil {
			desc = *jErr.Description
		}
		return "", false, fmt.Errorf("failed to import email %s: %s (%s)", key, jErr.Type, desc)
	}
	return "", false, nil
}

func (c *client) matchingRevision(rawBytes []byte) (jmap.ID, error) {
	m, err := mail.ReadMessage(bytes.NewReader(rawBytes))
	if err != nil {
		return "", err
	}
	messageID := strings.TrimSpace(m.Header.Get("Message-ID"))
	if messageID == "" {
		return "", fmt.Errorf("cannot identify an existing message without Message-ID")
	}

	req := &jmap.Request{}
	req.Invoke(&email.Query{
		Account: c.accID,
		Filter: &email.FilterCondition{
			Header: []string{"Message-ID", messageID},
		},
		Limit: 21, CalculateTotal: true,
	})

	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}

	// Not "no such message": a failed or missing answer means the server
	// did not look.
	queryIDs, err := queryResponseIDs(resp)
	if err != nil {
		return "", err
	}
	for _, inv := range resp.Responses {
		if answer, ok := inv.Args.(*email.QueryResponse); ok && answer.Total > uint64(len(queryIDs)) {
			return "", fmt.Errorf("incomplete JMAP revision listing")
		}
	}
	// go-jmap's SetError discards existingId. A Message-ID identifies
	// candidates only. Compare the server bytes for each revision.
	if len(queryIDs) == 0 || len(queryIDs) > 20 {
		return "", fmt.Errorf("cannot uniquely verify existing JMAP message")
	}
	var targetID jmap.ID
	for _, candidate := range queryIDs {
		data, err := (rawFetcher{client: c}).FetchRaw(context.Background(), myme.ID(candidate))
		if err != nil {
			return "", err
		}
		if !bytes.Equal(data, rawBytes) {
			continue
		}
		if targetID != "" {
			return "", fmt.Errorf("several existing JMAP messages have identical content")
		}
		targetID = candidate
	}
	if targetID == "" {
		return "", fmt.Errorf("no existing JMAP message matches the uploaded content")
	}
	return targetID, nil
}

func (c *client) linkExistingEmailToMailbox(rawBytes []byte, destMailboxID jmap.ID) (string, error) {
	targetID, err := c.matchingRevision(rawBytes)
	if err != nil {
		return "", err
	}
	if destMailboxID == "" {
		return string(targetID), nil
	}
	setReq := &jmap.Request{}
	setReq.Invoke(&email.Set{
		Account: c.accID,
		Update: map[jmap.ID]jmap.Patch{
			targetID: {"mailboxIds/" + string(destMailboxID): true},
		},
	})
	setResp, err := c.client.Do(setReq)
	if err == nil {
		// Without this a serverFail left the message where it was while it
		// was reported filed in the destination.
		err = checkedEmailSet(setResp, []jmap.ID{targetID}, nil)
	}
	if err != nil {
		return "", err
	}
	var setErr error
	forEachNotUpdated(setResp, func(id jmap.ID, errSet *jmap.SetError) {
		if id == targetID && errSet != nil {
			desc := errSet.Type
			if errSet.Description != nil {
				desc = *errSet.Description
			}
			setErr = fmt.Errorf("failed to patch mailbox: %s", desc)
		}
	})
	if setErr != nil {
		return "", setErr
	}
	return string(targetID), nil
}

func (c *client) SendEmail(rawBytes []byte) error {
	if err := c.init(); err != nil {
		return err
	}

	fromAddr, err := c.messageFromAddress(rawBytes)
	if err != nil {
		return err
	}
	identityID, err := c.getIdentityID(fromAddr)
	if err != nil {
		return err
	}

	rcptTo, err := c.parseRecipients(rawBytes)
	if err != nil {
		return err
	}
	if len(rcptTo) == 0 {
		return fmt.Errorf("no recipients found in email")
	}

	cleanBytes := stripBccHeader(rawBytes)
	createdEmailID, existing, err := c.uploadAndImportEmail(cleanBytes)
	if err != nil {
		return err
	}
	if existing {
		// A retry whose first attempt reached the server: if the message was
		// already submitted, submitting again would deliver it twice.
		submitted, subErr := c.alreadySubmitted(createdEmailID)
		if subErr != nil {
			return fmt.Errorf("message already exists on the server and could not check whether it was sent: %w", subErr)
		}
		if submitted {
			return nil
		}
	}

	return c.submitEmail(createdEmailID, identityID, rcptTo, fromAddr)
}

// alreadySubmitted reports whether an EmailSubmission already exists for the
// email. feral never cancels a submission, so any existing one means the
// message went out.
func (c *client) alreadySubmitted(emailID jmap.ID) (bool, error) {
	req := &jmap.Request{}
	req.Invoke(&emailsubmission.Query{
		Account: c.accID,
		Filter:  &emailsubmission.FilterCondition{EmailIDs: []jmap.ID{emailID}},
		Limit:   1,
	})
	resp, err := c.client.Do(req)
	if err != nil {
		return false, err
	}
	// A method-level error names the server's refusal; without this it
	// read as the generic no-response error below.
	if err := methodOutcomeError(resp, "EmailSubmission/query", (*emailsubmission.QueryResponse)(nil)); err != nil {
		return false, err
	}
	for _, inv := range resp.Responses {
		if qr, ok := inv.Args.(*emailsubmission.QueryResponse); ok {
			return len(qr.IDs) > 0, nil
		}
	}
	return false, fmt.Errorf("no EmailSubmission/query response")
}

func (c *client) uploadAndImportEmail(rawBytes []byte) (id jmap.ID, existing bool, err error) {
	uploadResp, err := c.client.Upload(c.accID, bytes.NewReader(rawBytes))
	if err != nil {
		return "", false, fmt.Errorf("failed JMAP upload: %w", err)
	}

	targetMailboxID, err := c.getDraftsMailboxID()
	if err != nil {
		return "", false, err
	}
	req := &jmap.Request{}
	req.Invoke(&email.Import{
		Account: c.accID,
		Emails: map[string]*email.EmailImport{
			"import1": {
				BlobID:     uploadResp.ID,
				MailboxIDs: map[jmap.ID]bool{targetMailboxID: true},
			},
		},
	})
	resp, err := c.client.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("failed JMAP import request: %w", err)
	}

	// A retried send re-imports identical bytes; alreadyExists then resolves
	// to the existing message instead of failing the send.
	gotID, existing, err := c.importedEmailID(resp, rawBytes, "")
	if err != nil {
		return "", false, err
	}
	return jmap.ID(gotID), existing, nil
}

func (c *client) parseRecipients(rawBytes []byte) ([]*emailsubmission.Address, error) {
	parsedMsg, err := mail.ReadMessage(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to parse email headers for submission: %w", err)
	}

	var rcptTo []*emailsubmission.Address
	seen := make(map[string]bool)
	for _, hdrName := range []string{"To", "Cc", "Bcc"} {
		hdrVal := parsedMsg.Header.Get(hdrName)
		if hdrVal == "" {
			continue
		}
		addrs, err := myme.ParseAddresses(hdrVal)
		if err != nil {
			return nil, fmt.Errorf("parsing %s header for submission: %w", hdrName, err)
		}
		for _, addr := range addrs {
			addrLower := strings.ToLower(addr.Address)
			if !seen[addrLower] {
				seen[addrLower] = true
				rcptTo = append(rcptTo, &emailsubmission.Address{Email: addr.Address})
			}
		}
	}
	return rcptTo, nil
}

func stripBccHeader(rawBytes []byte) []byte {
	headerEnd := bytes.Index(rawBytes, []byte("\r\n\r\n"))
	sep := "\r\n"
	sepLen := 4
	if headerEnd == -1 {
		headerEnd = bytes.Index(rawBytes, []byte("\n\n"))
		sep = "\n"
		sepLen = 2
	}
	if headerEnd == -1 {
		return rawBytes
	}

	headerBytes := rawBytes[:headerEnd]
	bodyBytes := rawBytes[headerEnd+sepLen:]
	lines := bytes.Split(headerBytes, []byte("\n"))
	var filtered [][]byte
	inBcc := false
	for _, l := range lines {
		trimmed := bytes.TrimRight(l, "\r")
		if inBcc && len(trimmed) > 0 && (trimmed[0] == ' ' || trimmed[0] == '\t') {
			continue
		}
		inBcc = false
		if bytes.HasPrefix(bytes.ToLower(trimmed), []byte("bcc:")) {
			inBcc = true
			continue
		}
		filtered = append(filtered, trimmed)
	}

	var buf bytes.Buffer
	for _, l := range filtered {
		buf.Write(l)
		buf.WriteString(sep)
	}
	buf.WriteString(sep)
	buf.Write(bodyBytes)
	return buf.Bytes()
}

func (c *client) submitEmail(createdEmailID, identityID jmap.ID, rcptTo []*emailsubmission.Address, mailFrom string) error {
	if strings.TrimSpace(mailFrom) == "" {
		mailFrom = c.account.GetSendAddress()
	}
	req := &jmap.Request{}
	req.Invoke(&emailsubmission.Set{
		OnSuccessUpdateEmail: c.fileSubmittedEmail(),
		Account:              c.accID,
		Create: map[jmap.ID]*emailsubmission.EmailSubmission{
			"sub1": {
				EmailID:    createdEmailID,
				IdentityID: identityID,
				Envelope: &emailsubmission.Envelope{
					MailFrom: &emailsubmission.Address{Email: mailFrom},
					RcptTo:   rcptTo,
				},
			},
		},
	})
	resp, err := c.client.Do(req)
	var reqErr *jmap.RequestError
	if err != nil && (!errors.As(err, &reqErr) || mailclient.ServerMayHaveActed(reqErr.Status)) {
		return fmt.Errorf("failed JMAP email submission: %w: %w", mailclient.ErrSendOutcomeUnknown, err)
	}
	if err != nil {
		return fmt.Errorf("failed JMAP email submission: %w", err)
	}
	return submissionOutcome(resp)
}

// submissionOutcome is the failure an EmailSubmission/set answer carries: a
// submission the server did not create, a method-level error, or no answer
// at all. Read only for notCreated, a serverFail reported a message sent that
// never left. An answer with neither Created nor NotCreated confirms no
// submission either -- and whether one happened is unknown, so it is marked
// as an ambiguous send outcome rather than a plain refusal.
func submissionOutcome(resp *jmap.Response) error {
	answered := false
	created := false
	for _, inv := range resp.Responses {
		switch r := inv.Args.(type) {
		case *jmap.MethodError:
			if !created {
				return fmt.Errorf("JMAP EmailSubmission/set failed: %s", r.Error())
			}
		case *emailsubmission.SetResponse:
			answered = true
			for id, jErr := range r.NotCreated {
				if id != "sub1" || jErr == nil {
					continue
				}
				return fmt.Errorf("failed to submit email %s: %s (%s)", id, jErr.Type, safeStr(jErr.Description))
			}
			if sub := r.Created["sub1"]; sub != nil && sub.ID != "" {
				created = true
			}
		}
	}
	if !answered {
		return fmt.Errorf("JMAP server sent no EmailSubmission/set response: %w", mailclient.ErrSendOutcomeUnknown)
	}
	if !created {
		return fmt.Errorf("JMAP EmailSubmission/set created no submission: %w", mailclient.ErrSendOutcomeUnknown)
	}
	return nil
}

// This patch runs only after the server creates the submission. A rejected
// send stays in Drafts and cannot be mistaken for a sent copy.
func (c *client) fileSubmittedEmail() map[jmap.ID]jmap.Patch {
	boxes := c.mailboxes()
	items := boxes.items()
	sent, err := label.FindSystemFolder(label.RoleSent, items, "")
	if err != nil {
		return nil
	}
	drafts, err := label.FindSystemFolder(label.RoleDrafts, items, "")
	var sourceID jmap.ID
	if err == nil {
		sourceID = boxes.ids[drafts.String()]
	}
	return map[jmap.ID]jmap.Patch{"#sub1": buildMovePatch(boxes.ids[sent.String()], sourceID)}
}
