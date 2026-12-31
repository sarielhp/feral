package mbox

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
	"io"
	"log/slog"
	"net/mail"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
)

type mboxMeta struct {
	Path              string    `json:"path"`
	Size              int64     `json:"size"`
	ModTime           time.Time `json:"mod_time"`
	Count             int       `json:"count"`
	TailHash          string    `json:"tail_hash,omitempty"`
	LastCompactedSize int64     `json:"last_compacted_size,omitempty"`
	// LastStart is the offset of the last counted message's From_ line:
	// the append path resumes there, so the blank separator line a later
	// append brings for that message lands in its cached bytes, exactly
	// as a full re-parse would put it, instead of being read as preamble.
	// Zero in a meta written before the field existed (or when the last
	// message is the file's first) is re-derived by scanning.
	LastStart int64 `json:"last_start,omitempty"`
}

type mboxIndexRecord struct {
	ID        string `json:"id"`
	BaseID    string `json:"base_id"`
	SeenCount int    `json:"seen_count"`
}

func metaPath(cacheDir string) string {
	return filepath.Join(cacheDir, "mbox_meta.json")
}

func recordsPath(cacheDir string) string {
	return filepath.Join(cacheDir, "mbox_records.jsonl")
}

func loadMboxMeta(cacheDir string) (*mboxMeta, error) {
	data, err := os.ReadFile(metaPath(cacheDir))
	if err != nil {
		return nil, err
	}
	var meta mboxMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func checkCachedMeta(cacheDir cachedir.Account, mboxPath string, fi os.FileInfo) (*mboxMeta, []email.ID, bool) {
	meta, err := loadMboxMeta(cacheDir.Path())
	if err != nil {
		return nil, nil, false
	}
	if meta.Path != mboxPath || meta.Size != fi.Size() || !meta.ModTime.Equal(fi.ModTime()) {
		return meta, nil, false
	}
	ids, err := folderindex.IDs(cacheDir, "INBOX")
	if err != nil || len(ids) != meta.Count {
		return meta, nil, false
	}
	return meta, ids, true
}

func computeTailHash(r io.ReaderAt, size int64) (string, error) {
	if size <= 0 {
		return "", nil
	}
	sample := int64(4096)
	if sample > size {
		sample = size
	}
	buf := make([]byte, sample)
	n, err := r.ReadAt(buf, size-sample)
	if err != nil && err != io.EOF {
		return "", err
	}
	h := sha256.Sum256(buf[:n])
	return fmt.Sprintf("%x", h), nil
}

func appendIndexRecords(path string, records []mboxIndexRecord) error {
	if len(records) == 0 {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()

	bw := bufio.NewWriterSize(f, 64*1024)
	enc := json.NewEncoder(bw)
	for _, record := range records {
		if err := enc.Encode(record); err != nil {
			return err
		}
	}
	return bw.Flush()
}

func writeIndexRecords(path string, records []mboxIndexRecord) error {
	tmpPath := fmt.Sprintf("%s.tmp-%d", path, os.Getpid())
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 64*1024)
	enc := json.NewEncoder(bw)
	for _, record := range records {
		if err := enc.Encode(record); err != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return err
		}
	}
	if err := bw.Flush(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, path)
}

func compactFromRecords(path string, latest map[string]mboxIndexRecord) (int64, error) {
	records := make([]mboxIndexRecord, 0, len(latest))
	for _, rec := range latest {
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].BaseID < records[j].BaseID
	})
	if err := writeIndexRecords(path, records); err != nil {
		return 0, err
	}
	if fi, err := os.Stat(path); err == nil {
		return fi.Size(), nil
	}
	return 0, nil
}

func compactMboxRecords(cacheDir string) (int64, error) {
	_, latest, err := loadIndexRecords(cacheDir)
	if err != nil {
		return 0, err
	}
	return compactFromRecords(recordsPath(cacheDir), latest)
}

func maybeCompactRecords(cacheDir string, lastCompacted int64, latestByBase map[string]mboxIndexRecord) int64 {
	fiRec, err := os.Stat(recordsPath(cacheDir))
	if err != nil || fiRec.Size() <= 64*1024 {
		return lastCompacted
	}
	if lastCompacted != 0 && fiRec.Size() < lastCompacted*2 {
		return lastCompacted
	}
	newSize, err := compactFromRecords(recordsPath(cacheDir), latestByBase)
	if err != nil {
		return lastCompacted
	}
	return newSize
}

func loadIndexRecords(cacheDir string) (map[string]int, map[string]mboxIndexRecord, error) {
	seenIDs := make(map[string]int)
	latest := make(map[string]mboxIndexRecord)
	p := recordsPath(cacheDir)
	f, err := os.Open(p)
	if err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(bufio.NewReaderSize(f, 64*1024))
		for scanner.Scan() {
			var rec mboxIndexRecord
			if decodeErr := json.Unmarshal(scanner.Bytes(), &rec); decodeErr == nil && rec.BaseID != "" {
				if rec.SeenCount > seenIDs[rec.BaseID] {
					seenIDs[rec.BaseID] = rec.SeenCount
					latest[rec.BaseID] = rec
				}
			}
		}
		return seenIDs, latest, scanner.Err()
	}
	if !os.IsNotExist(err) {
		return nil, nil, err
	}
	legacyData, err := os.ReadFile(metaPath(cacheDir))
	if err != nil {
		return seenIDs, latest, nil
	}
	var legacy struct {
		SeenIDs map[string]int `json:"seen_ids"`
	}
	if err := json.Unmarshal(legacyData, &legacy); err == nil && legacy.SeenIDs != nil {
		for base, count := range legacy.SeenIDs {
			seenIDs[base] = count
			if count > 1 {
				latest[base] = mboxIndexRecord{
					ID:        fmt.Sprintf("%s-%d", base, count-1),
					BaseID:    base,
					SeenCount: count,
				}
			}
		}
		return seenIDs, latest, nil
	}
	return seenIDs, latest, nil
}

func loadSeenIDs(cacheDir string) (map[string]int, error) {
	seen, _, err := loadIndexRecords(cacheDir)
	return seen, err
}

func saveMboxMeta(cacheDir cachedir.Account, mboxPath string, fi os.FileInfo, ids []email.ID, _ string, tailHash string) error {
	return saveMboxMetaFull(cacheDir, mboxPath, fi, ids, tailHash, 0)
}

// saveMboxMetaFull is saveMboxMeta recording lastStart, the offset the
// append path resumes at (see mboxMeta.LastStart).
func saveMboxMetaFull(cacheDir cachedir.Account, mboxPath string, fi os.FileInfo, ids []email.ID, tailHash string, lastStart int64) error {
	if err := folderindex.ReplaceAll(cacheDir, "INBOX", ids); err != nil {
		return err
	}
	cs := &cache.DiskCacheStore{Dir: cacheDir}
	_ = cs.SaveLabelItems([]cfg_acc.Item{
		{Name: "INBOX", FullName: "INBOX"},
	})
	meta := mboxMeta{
		Path:      mboxPath,
		Size:      fi.Size(),
		ModTime:   fi.ModTime(),
		Count:     len(ids),
		TailHash:  tailHash,
		LastStart: lastStart,
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return dirlock.AtomicWrite(metaPath(cacheDir.Path()), data, 0600)
}

// saveMboxMetaScalar records the append path's scalars: recordedSize is
// the size the count and tail hash describe (the end of the last complete
// message when a trailing partial message was left uncounted, else the
// file's size), and lastStart is where the next append resumes.
func saveMboxMetaScalar(cacheDir, mboxPath string, fi os.FileInfo, count int, _ string, tailHash string, lastCompactedSize, recordedSize, lastStart int64) error {
	meta := mboxMeta{
		Path:              mboxPath,
		Size:              recordedSize,
		ModTime:           fi.ModTime(),
		Count:             count,
		TailHash:          tailHash,
		LastCompactedSize: lastCompactedSize,
		LastStart:         lastStart,
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return dirlock.AtomicWrite(metaPath(cacheDir), data, 0600)
}

// tryAppendMbox handles a file that only grew since the last ingest. It
// resumes at the last counted message's From_ line rather than at the
// recorded size: the blank separator line an append brings for that
// message belongs to its span, so re-reading it from its start puts the
// line in its cached bytes, exactly as a full re-parse would, instead of
// reading the append's first bytes as preamble and stranding the cached
// copy at a hash no rewrite can match. A trailing message the append
// leaves unterminated (no blank line) is not counted and the recorded
// size does not advance over it, so the ingest that sees it finished
// resumes at the last complete boundary and reads it whole.
func tryAppendMbox(f *os.File, fi os.FileInfo, meta *mboxMeta, cacheDir cachedir.Account, mboxPath string, displayName string) ([]email.ID, bool, error) {
	if meta == nil || meta.Path != mboxPath || fi.Size() <= meta.Size || meta.TailHash == "" {
		return nil, false, nil
	}
	release, lockErr := dirlock.Guard(cacheDir.Path())
	if lockErr != nil {
		slog.Debug("cache lock unavailable, continuing with in-process lock only",
			slog.String("dir", cacheDir.Path()), slog.Any("error", lockErr))
	}
	defer release()

	cachedIDs, err := folderindex.IDs(cacheDir, "INBOX")
	if err != nil || len(cachedIDs) != meta.Count {
		return nil, false, nil
	}
	tail, err := computeTailHash(f, meta.Size)
	if err != nil || tail != meta.TailHash {
		return nil, false, nil
	}
	resumeID := ""
	if len(cachedIDs) > 0 {
		resumeID = string(cachedIDs[len(cachedIDs)-1])
	}
	resumeOffset, err := resumeOffsetForAppend(f, meta)
	if err != nil {
		return nil, false, err
	}
	seenIDs, latestByBase, err := loadIndexRecords(cacheDir.Path())
	if err != nil {
		return nil, false, err
	}
	parsed, err := parseAppendedTail(f, cacheDir, fi.ModTime(), resumeOffset, resumeID, cachedIDs, seenIDs, fi.Size())
	if err != nil {
		return nil, false, err
	}
	addedIDs, newRecords := parsed.ids, parsed.records
	if len(newRecords) > 0 {
		if appendErr := appendIndexRecords(recordsPath(cacheDir.Path()), newRecords); appendErr != nil {
			return nil, false, appendErr
		}
		for _, rec := range newRecords {
			latestByBase[rec.BaseID] = rec
		}
	}
	lastCompacted := maybeCompactRecords(cacheDir.Path(), meta.LastCompactedSize, latestByBase)
	if appendErr := folderindex.AppendBatch(cacheDir, "INBOX", addedIDs); appendErr != nil {
		return nil, false, appendErr
	}
	newTail, err := computeTailHash(f, parsed.recordedSize)
	if err != nil {
		return nil, false, err
	}
	newCount := meta.Count + len(addedIDs)
	if err := saveMboxMetaScalar(cacheDir.Path(), mboxPath, fi, newCount, displayName, newTail, lastCompacted, parsed.recordedSize, parsed.lastStart); err != nil {
		return nil, false, err
	}
	// Fresh slice rather than appending into cachedIDs, so the slice handed
	// back to the caller never shares the folder index's backing array.
	allIDs := make([]email.ID, 0, len(cachedIDs)+len(addedIDs))
	allIDs = append(allIDs, cachedIDs...)
	allIDs = append(allIDs, addedIDs...)
	return allIDs, true, nil
}

// resumeOffsetForAppend is where the append path resumes parsing: the
// last counted message's start, from the meta when it recorded one, else
// re-derived by scanning the counted portion (a meta written before
// LastStart existed, or one a rewrite left without it).
func resumeOffsetForAppend(f *os.File, meta *mboxMeta) (int64, error) {
	if meta.Count == 0 {
		return 0, nil
	}
	if meta.LastStart > 0 && meta.LastStart < meta.Size {
		return meta.LastStart, nil
	}
	return lastMboxSpanStart(f, meta.Size)
}

func lastMboxSpanStart(f *os.File, size int64) (int64, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	last := int64(0)
	err := scanMbox(io.LimitReader(f, size), func(sp mboxSpan) error {
		if !sp.preamble {
			last = sp.start
		}
		return nil
	})
	return last, err
}

// mboxAppendResult is what one append-tail parse produced: the new IDs
// and their index records, the size to record (the file's size, or the
// start of a trailing partial message left uncounted), and the start of
// the last counted message.
type mboxAppendResult struct {
	ids          []email.ID
	records      []mboxIndexRecord
	recordedSize int64
	lastStart    int64
}

type pendingMboxSpan struct {
	start    int64
	content  []byte
	preamble bool
}

// mboxAppendIngester processes the spans of an append-tail parse: the
// first message span restores the last counted message under its
// existing ID, the rest mint new IDs.
type mboxAppendIngester struct {
	batch     *msg.StoreBatch
	cacheDir  cachedir.Account
	fallback  time.Time
	alloc     *mboxIDAllocator
	resumeID  string
	resumed   bool
	ids       []email.ID
	records   []mboxIndexRecord
	lastStart int64
}

// addSpan handles one span. A trailing span is partial when it is a new
// message with no blank line terminating it: it reports partial and is
// left uncounted, its bytes unread by the recorded size. The resumed
// span is restored either way: it is already counted, and storing its
// latest bytes is what lets the cache converge as its writer finishes.
func (a *mboxAppendIngester) addSpan(content []byte, start int64, preamble, trailing bool) (bool, error) {
	if preamble {
		return false, nil
	}
	if a.resumeID != "" && !a.resumed {
		a.resumed = true
		if err := a.restore(content); err != nil {
			return false, err
		}
		a.lastStart = start
		return false, nil
	}
	if trailing && !mboxSpanBlankTerminated(content) {
		return true, nil
	}
	before := len(a.ids)
	if err := appendProcessedMessage(&a.ids, &a.records, a.batch, a.cacheDir, content, a.fallback, a.alloc, true); err != nil {
		return false, err
	}
	if len(a.ids) > before {
		a.lastStart = start
	}
	return false, nil
}

// restore re-stores the resumed message under its existing ID now that
// its span may have gained the separator line (or the tail of its body)
// an append brought. The seen count for its base ID is left as the
// loaded records have it -- the resumed message is the last of its base
// in the counted portion -- except that a sole occurrence, which has no
// record, is counted here.
func (a *mboxAppendIngester) restore(content []byte) error {
	if len(bytes.TrimSpace(content)) == 0 {
		return nil
	}
	baseMid, date := mboxMessageIdentity(content, a.fallback)
	if a.alloc.seen[baseMid] == 0 {
		a.alloc.seen[baseMid] = 1
	}
	return a.batch.Store(email.ID(a.resumeID), content, date)
}

// mboxSpanBlankTerminated reports whether a message span ends with the
// blank separator line every completed mbox message carries before the
// next From_ line (or the end of a finished append).
func mboxSpanBlankTerminated(content []byte) bool {
	return bytes.HasSuffix(content, []byte("\n\n")) || bytes.HasSuffix(content, []byte("\n\r\n"))
}

// parseAppendedTail parses the file from resumeOffset to its end. Spans
// are held one back: a span is complete once the next From_ line ends
// it, and only the trailing span needs the blank-line judgement, so a
// partial trailing message is never stored before it is judged.
func parseAppendedTail(f *os.File, cacheDir cachedir.Account, fallback time.Time, resumeOffset int64, resumeID string, cachedIDs []email.ID, seenIDs map[string]int, fileSize int64) (mboxAppendResult, error) {
	alloc := newMboxIDAllocator(seenIDs)
	for _, id := range cachedIDs {
		alloc.used[string(id)] = true
	}
	batch, err := msg.NewStoreBatch(cacheDir)
	if err != nil {
		return mboxAppendResult{}, err
	}
	defer batch.Close()

	ing := &mboxAppendIngester{
		batch: batch, cacheDir: cacheDir, fallback: fallback,
		alloc: alloc, resumeID: resumeID, lastStart: -1,
	}
	if _, err := f.Seek(resumeOffset, io.SeekStart); err != nil {
		return mboxAppendResult{}, err
	}
	var pending *pendingMboxSpan
	scanErr := scanMbox(f, func(sp mboxSpan) error {
		if pending != nil {
			if _, err := ing.addSpan(pending.content, pending.start, pending.preamble, false); err != nil {
				return err
			}
		}
		pending = &pendingMboxSpan{
			start:    resumeOffset + sp.start,
			content:  append([]byte(nil), sp.content...),
			preamble: sp.preamble,
		}
		return nil
	})
	recordedSize := fileSize
	if scanErr == nil && pending != nil {
		partial, err := ing.addSpan(pending.content, pending.start, pending.preamble, true)
		if err != nil {
			scanErr = err
		}
		if partial && scanErr == nil {
			recordedSize = pending.start
		}
	}
	if scanErr != nil {
		return mboxAppendResult{}, scanErr
	}
	if err := batch.Close(); err != nil {
		return mboxAppendResult{}, err
	}
	lastStart := ing.lastStart
	if lastStart < 0 {
		lastStart = 0
	}
	return mboxAppendResult{ids: ing.ids, records: ing.records, recordedSize: recordedSize, lastStart: lastStart}, nil
}

func sanitizeMessageID(mid string) string {
	mid = strings.TrimSpace(mid)
	mid = strings.TrimPrefix(mid, "<")
	mid = strings.TrimSuffix(mid, ">")
	if mid == "" {
		return ""
	}
	var sb strings.Builder
	for _, r := range mid {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == '@' {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('_')
		}
	}
	res := sb.String()
	if len(res) > 120 {
		h := fmt.Sprintf("%x", sha256.Sum256([]byte(res)))[:16]
		return res[:100] + "_" + h
	}
	return res
}

const (
	initialLineCapacity = 64 * 1024
	maxRetainedLine     = 1 * 1024 * 1024
)

func resetMboxLine(line []byte) []byte {
	if cap(line) > maxRetainedLine {
		return make([]byte, 0, initialLineCapacity)
	}
	return line[:0]
}

// mboxMessageIdentity is a message's base ID and date as the cache
// records them: its sanitised Message-ID, or a hash of its bytes when it
// has none, and its Date header when that parses.
func mboxMessageIdentity(raw []byte, fallbackDate time.Time) (string, time.Time) {
	mid := ""
	date := fallbackDate
	if parsed, err := mail.ReadMessage(bytes.NewReader(raw)); err == nil && parsed != nil {
		mid = sanitizeMessageID(parsed.Header.Get("Message-ID"))
		if dStr := parsed.Header.Get("Date"); dStr != "" {
			if parsedDate, parseErr := mail.ParseDate(dStr); parseErr == nil && !parsedDate.IsZero() {
				date = parsedDate
			}
		}
	}
	if mid == "" {
		mid = fmt.Sprintf("mbox-%x", sha256.Sum256(raw))[:24]
	}
	return mid, date
}

// mboxIDAllocator mints the IDs of one parse: seen counts how many
// messages carried each base ID, used holds every ID already minted (or,
// on the append path, already in the folder index), so a generated "-N"
// suffix never collides with a different message whose real Message-ID
// is literally "<base>-N" -- nor the other way round.
type mboxIDAllocator struct {
	seen map[string]int
	used map[string]bool
}

func newMboxIDAllocator(seen map[string]int) *mboxIDAllocator {
	if seen == nil {
		seen = make(map[string]int)
	}
	return &mboxIDAllocator{seen: seen, used: make(map[string]bool)}
}

// assign mints the next ID for baseMid, probing suffixes until the
// candidate is unused, and reports the suffix index it settled on (0 for
// the base itself) so the caller can record a suffixed ID.
func (a *mboxIDAllocator) assign(baseMid string, cacheDir cachedir.Account, isAppend bool) (string, int) {
	count := a.seen[baseMid]
	if isAppend && count == 0 && !cacheDir.IsZero() {
		if ex, _ := msg.Exists(cacheDir, email.ID(baseMid)); ex {
			count = 1
		}
	}
	mid := baseMid
	if count > 0 {
		mid = fmt.Sprintf("%s-%d", baseMid, count)
	}
	for a.used[mid] {
		count++
		mid = fmt.Sprintf("%s-%d", baseMid, count)
	}
	a.seen[baseMid] = count + 1
	a.used[mid] = true
	return mid, count
}

func processMboxMessage(batch *msg.StoreBatch, cacheDir cachedir.Account, raw []byte, fallbackDate time.Time, alloc *mboxIDAllocator, isAppend bool) (string, mboxIndexRecord, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", mboxIndexRecord{}, nil
	}
	baseMid, date := mboxMessageIdentity(raw, fallbackDate)
	mid, count := alloc.assign(baseMid, cacheDir, isAppend)

	if err := batch.Store(email.ID(mid), raw, date); err != nil {
		return "", mboxIndexRecord{}, err
	}
	var rec mboxIndexRecord
	if count > 0 {
		rec = mboxIndexRecord{
			ID:        mid,
			BaseID:    baseMid,
			SeenCount: alloc.seen[baseMid],
		}
	}
	return mid, rec, nil
}

func appendProcessedMessage(ids *[]email.ID, records *[]mboxIndexRecord, batch *msg.StoreBatch, cacheDir cachedir.Account, raw []byte, fallbackDate time.Time, alloc *mboxIDAllocator, isAppend bool) error {
	id, rec, err := processMboxMessage(batch, cacheDir, raw, fallbackDate, alloc, isAppend)
	if err != nil {
		return err
	}
	if id != "" {
		*ids = append(*ids, email.ID(id))
		if rec.BaseID != "" {
			*records = append(*records, rec)
		}
	}
	return nil
}

func parseMboxStream(r io.Reader, cacheDir cachedir.Account, fallbackDate time.Time) ([]string, error) {
	ids, _, _, err := parseMboxStreamWithSeen(r, cacheDir, fallbackDate, make(map[string]int), false)
	return email.IDStrings(ids), err
}

// parseMboxStreamWithSeen parses a whole stream, returning the minted IDs,
// the index records for suffixed IDs, and the offset (relative to the
// stream's start) of the last message span that produced an ID, or -1
// when the stream held no message.
func parseMboxStreamWithSeen(r io.Reader, cacheDir cachedir.Account, fallbackDate time.Time, seenIDs map[string]int, isAppend bool) ([]email.ID, []mboxIndexRecord, int64, error) {
	alloc := newMboxIDAllocator(seenIDs)
	batch, err := msg.NewStoreBatch(cacheDir)
	if err != nil {
		return nil, nil, -1, err
	}
	defer batch.Close()

	var ids []email.ID
	var records []mboxIndexRecord
	lastStart := int64(-1)
	err = scanMbox(r, func(sp mboxSpan) error {
		if sp.preamble {
			return nil
		}
		before := len(ids)
		if procErr := appendProcessedMessage(&ids, &records, batch, cacheDir, sp.content, fallbackDate, alloc, isAppend); procErr != nil {
			return procErr
		}
		if len(ids) > before {
			lastStart = sp.start
		}
		return nil
	})
	if err != nil {
		return nil, nil, -1, err
	}
	if err := batch.Close(); err != nil {
		return nil, nil, -1, err
	}
	return ids, records, lastStart, nil
}

// mboxSpan is one stretch of an mbox file: a message, from its From_ line up
// to the next one or the end, or the preamble before the first From_ line.
type mboxSpan struct {
	start, end int64 // byte offsets in the stream, the From_ line included
	// content is the message as the cache stores it: the From_ line dropped
	// and one level of >From quoting removed. It is valid only during the
	// callback.
	content  []byte
	preamble bool
}

// scanMbox splits r into spans and calls fn for each, in order. Every byte of
// the stream belongs to exactly one span, so a rewrite that copies the spans
// it keeps reproduces them byte for byte. The parser and the rewrite share it,
// so they never disagree about where a message starts or what it holds.
func scanMbox(r io.Reader, fn func(mboxSpan) error) error {
	reader := bufio.NewReaderSize(r, initialLineCapacity)
	var current bytes.Buffer
	var offset, start int64
	inMessage := false
	line := make([]byte, 0, initialLineCapacity)

	emit := func(end int64) error {
		if end == start {
			return nil
		}
		err := fn(mboxSpan{start: start, end: end, content: current.Bytes(), preamble: !inMessage})
		if current.Cap() > 8<<20 {
			current = bytes.Buffer{}
		} else {
			current.Reset()
		}
		return err
	}

	for {
		fragment, readErr := reader.ReadSlice('\n')
		line = append(line, fragment...)
		if readErr == bufio.ErrBufferFull {
			continue
		}
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
		if len(line) == 0 && readErr == io.EOF {
			break
		}
		if bytes.HasPrefix(line, []byte("From ")) {
			if err := emit(offset); err != nil {
				return err
			}
			inMessage = true
			start = offset
		} else if inMessage {
			_, _ = current.Write(unquoteFromLine(line))
		}
		offset += int64(len(line))
		line = resetMboxLine(line)
		if readErr == io.EOF {
			break
		}
	}
	return emit(offset)
}

// unquoteFromLine removes one level of >From quoting.
func unquoteFromLine(line []byte) []byte {
	if bytes.HasPrefix(line, []byte(">")) && bytes.HasPrefix(bytes.TrimLeft(line, ">"), []byte("From ")) {
		return line[1:]
	}
	return line
}

// IngestMbox parses an on-disk mbox file and indexes its messages into cacheDir.
func IngestMbox(mboxPath string, cacheDir cachedir.Account, displayName string) ([]email.ID, error) {
	// A rewrite holds the fcntl lock, which closing any descriptor of the
	// file would drop: this process opens the file only under its mutex.
	mu := pathMutex(mboxPath)
	mu.Lock()
	defer mu.Unlock()
	// Recovery and the full ingest must exclude a writer in another process,
	// including a spool that does not permit a dotlock.
	if cacheDir.IsZero() {
		return nil, fmt.Errorf("no mbox cache directory")
	}
	unlock, lockErr := dirlock.GuardFile(filepath.Join(cacheDir.Path(), rewriteMarkerFile))
	defer unlock()
	if lockErr != nil {
		return nil, lockErr
	}
	if err := settleRewrite(nil, mboxPath, cacheDir); err != nil {
		return nil, fmt.Errorf("settle an interrupted rewrite of %q: %w", mboxPath, err)
	}
	f, err := os.Open(mboxPath)
	if err != nil {
		return nil, fmt.Errorf("open mbox %q: %w", mboxPath, err)
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat mbox %q: %w", mboxPath, err)
	}
	meta, cachedIDs, ok := checkCachedMeta(cacheDir, mboxPath, fi)
	if ok {
		return cachedIDs, nil
	}

	if isEmlPath(mboxPath) {
		return ingestEml(f, fi, cacheDir, mboxPath, displayName)
	}

	if appendedIDs, handled, appendErr := tryAppendMbox(f, fi, meta, cacheDir, mboxPath, displayName); handled {
		return appendedIDs, appendErr
	}

	if _, seekErr := f.Seek(0, io.SeekStart); seekErr != nil {
		return nil, fmt.Errorf("seek mbox %q: %w", mboxPath, seekErr)
	}
	seenIDs := make(map[string]int)
	ids, records, lastStart, err := parseMboxStreamWithSeen(f, cacheDir, fi.ModTime(), seenIDs, false)
	if err != nil {
		return nil, fmt.Errorf("parse mbox %q: %w", mboxPath, err)
	}
	if writeErr := writeIndexRecords(recordsPath(cacheDir.Path()), records); writeErr != nil {
		return nil, fmt.Errorf("write index records: %w", writeErr)
	}
	tail, err := computeTailHash(f, fi.Size())
	if err != nil {
		return nil, fmt.Errorf("compute tail hash: %w", err)
	}
	if err := pruneStale(cacheDir, ids); err != nil {
		return nil, err
	}
	if lastStart < 0 {
		lastStart = 0
	}
	if err := saveMboxMetaFull(cacheDir, mboxPath, fi, ids, tail, lastStart); err != nil {
		return nil, fmt.Errorf("save mbox metadata: %w", err)
	}
	return ids, nil
}

// pruneStale deletes every cached message that a full rebuild did not produce.
//
// A view cache belongs to one file, so anything else in it came from an earlier
// version of that file. Without this, replacing an mbox and reopening it left
// the old messages on disk for good: the folder index dropped them, and the
// metadata fast path meant no later run looked again. It runs before the
// metadata is written, so a failed prune is retried on the next open.
func pruneStale(cacheDir cachedir.Account, keep []email.ID) error {
	current := make(map[email.ID]struct{}, len(keep))
	for _, id := range keep {
		current[id] = struct{}{}
	}
	var stale []email.ID
	msg.ForEachID(cacheDir, func(id email.ID) bool {
		if _, ok := current[id]; !ok {
			stale = append(stale, id)
		}
		return false
	})
	if _, err := msg.DeleteBatch(cacheDir, stale); err != nil {
		return fmt.Errorf("remove stale cached messages: %w", err)
	}
	return nil
}

// isEmlPath reports whether path names a single RFC 822 message rather than
// an mbox. The suffix decides, so a message is never run through the mbox
// parser, which would drop it for lacking a From_ line and unescape >From.
func isEmlPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".eml")
}

// ingestEml stores a .eml file as the view's only message.
func ingestEml(f *os.File, fi os.FileInfo, cacheDir cachedir.Account, emlPath string, displayName string) ([]email.ID, error) {
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", emlPath, err)
	}
	if checkErr := checkEml(raw); checkErr != nil {
		return nil, fmt.Errorf("%q is not an email message: %w", emlPath, checkErr)
	}
	batch, err := msg.NewStoreBatch(cacheDir)
	if err != nil {
		return nil, err
	}
	defer batch.Close()
	id, _, err := processMboxMessage(batch, cacheDir, raw, fi.ModTime(), newMboxIDAllocator(nil), false)
	if err != nil {
		return nil, fmt.Errorf("store %q: %w", emlPath, err)
	}
	if err := batch.Close(); err != nil {
		return nil, err
	}
	ids := []email.ID{email.ID(id)}
	if err := pruneStale(cacheDir, ids); err != nil {
		return nil, err
	}
	if err := saveMboxMeta(cacheDir, emlPath, fi, ids, displayName, ""); err != nil {
		return nil, fmt.Errorf("save metadata: %w", err)
	}
	return ids, nil
}

// checkEml requires a parsable header carrying at least one of the fields
// every real message has, so an arbitrary text file is refused.
func checkEml(raw []byte) error {
	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	for _, key := range []string{"From", "Date", "Subject", "Message-ID"} {
		if parsed.Header.Get(key) != "" {
			return nil
		}
	}
	return fmt.Errorf("no From, Date, Subject or Message-ID header")
}
