package telco

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// GenesisHash is the prev of the very first line.
var GenesisHash = strings.Repeat("0", 64)

// maxLine bounds one journal line when reading.
const maxLine = 1 << 20

// ErrJournalFull refuses writes once the journal holds its maximum number
// of lines; a demo reset starts it again.
var ErrJournalFull = errf(api.ErrUnavailable, "the audit journal is full; a supervisor can reset the demo")

// Journal is the single-file, append-only, hash-chained audit log the state
// is folded from. Each line is an api.AuditEntry with
// hash = SHA-256(prev ‖ canonical JSON of seq, ts, actor, kind, payload).
// Appends are written and fsynced before they take effect. An empty path
// keeps the journal in memory (tests, Call Lab, no volume).
type Journal struct {
	mu      sync.Mutex
	path    string
	f       *os.File
	entries []api.AuditEntry
	max     int
}

// canonical is the hashed part of an entry, in a fixed field order.
type canonical struct {
	Seq     int64           `json:"seq"`
	TS      string          `json:"ts"`
	Actor   string          `json:"actor"`
	Kind    api.EventKind   `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

// HashEntry computes an entry's hash from its prev and content.
func HashEntry(e api.AuditEntry) (string, error) {
	var payload bytes.Buffer
	if err := json.Compact(&payload, e.Payload); err != nil {
		return "", err
	}
	b, err := json.Marshal(canonical{Seq: e.Seq, TS: e.TS, Actor: e.Actor, Kind: e.Kind, Payload: payload.Bytes()})
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte(e.Prev))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// NewMemoryJournal returns a journal without a file.
func NewMemoryJournal(maxEntries int) *Journal { return &Journal{max: maxEntries} }

// Recovery reports what opening a journal found.
type Recovery struct {
	TornBytes int64                 // bytes of an incomplete last line that were cut
	Verify    api.AuditVerifyResult // the chain as read
}

// OpenJournal opens or creates the journal file. A torn last line (a crash
// during an append) is cut off. The chain is verified; when it is broken,
// the journal holds the entries before the break and Recovery says where.
func OpenJournal(path string, maxEntries int) (*Journal, Recovery, error) {
	var rec Recovery
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, rec, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) // #nosec G304 -- path from configuration
	if err != nil {
		return nil, rec, err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		_ = f.Close()
		return nil, rec, err
	}
	if n := len(data); n > 0 && data[n-1] != '\n' {
		keep := bytes.LastIndexByte(data, '\n') + 1
		rec.TornBytes = int64(n - keep)
		if err := f.Truncate(int64(keep)); err != nil {
			_ = f.Close()
			return nil, rec, err
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return nil, rec, err
		}
		data = data[:keep]
	}
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		_ = f.Close()
		return nil, rec, err
	}
	entries, res := readChain(bytes.NewReader(data))
	rec.Verify = res
	return &Journal{path: path, f: f, entries: entries, max: maxEntries}, rec, nil
}

// readChain parses and verifies lines; it returns the valid prefix.
func readChain(r io.Reader) ([]api.AuditEntry, api.AuditVerifyResult) {
	var entries []api.AuditEntry
	res := api.AuditVerifyResult{OK: true, Head: GenesisHash}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	fail := func(seq int64, msg string) ([]api.AuditEntry, api.AuditVerifyResult) {
		res.OK, res.FailedAtSeq, res.Error = false, seq, msg
		return entries, res
	}
	for sc.Scan() {
		line := sc.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		expectSeq := int64(1)
		prev := GenesisHash
		if n := len(entries); n > 0 {
			expectSeq, prev = entries[n-1].Seq+1, entries[n-1].Hash
		}
		var e api.AuditEntry
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&e); err != nil {
			return fail(expectSeq, "line is not a valid entry")
		}
		// The first line may continue an earlier chain (after a demo reset).
		if len(entries) == 0 {
			expectSeq, prev = e.Seq, e.Prev
			if e.Seq < 1 || len(e.Prev) != 64 {
				return fail(expectSeq, "first line has no valid seq or prev")
			}
		}
		if e.Seq != expectSeq {
			return fail(expectSeq, "sequence gap")
		}
		if e.Prev != prev {
			return fail(e.Seq, "prev does not match the previous hash")
		}
		h, err := HashEntry(e)
		if err != nil || h != e.Hash {
			return fail(e.Seq, "hash does not match the content")
		}
		entries = append(entries, e)
		res.Entries++
		res.Head = e.Hash
	}
	if err := sc.Err(); err != nil {
		next := int64(1)
		if n := len(entries); n > 0 {
			next = entries[n-1].Seq + 1
		}
		return fail(next, "unreadable line")
	}
	return entries, res
}

// Head returns the seq and hash of the last entry.
func (j *Journal) Head() (int64, string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.head()
}

func (j *Journal) head() (int64, string) {
	if n := len(j.entries); n > 0 {
		return j.entries[n-1].Seq, j.entries[n-1].Hash
	}
	return 0, GenesisHash
}

// Len is the number of entries held.
func (j *Journal) Len() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.entries)
}

// Append writes one entry, fsyncs it and returns it. Nothing is appended
// when the write fails.
func (j *Journal) Append(at time.Time, actor string, kind api.EventKind, payload any) (api.AuditEntry, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return api.AuditEntry{}, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.max > 0 && len(j.entries) >= j.max {
		return api.AuditEntry{}, ErrJournalFull
	}
	seq, prev := j.head()
	e := api.AuditEntry{Seq: seq + 1, TS: ts(at), Actor: actor, Kind: kind, Payload: raw, Prev: prev}
	if e.Hash, err = HashEntry(e); err != nil {
		return api.AuditEntry{}, err
	}
	if j.f != nil {
		line, err := json.Marshal(e)
		if err != nil {
			return api.AuditEntry{}, err
		}
		if _, err := j.f.Write(append(line, '\n')); err != nil {
			return api.AuditEntry{}, fmt.Errorf("append journal: %w", err)
		}
		if err := j.f.Sync(); err != nil {
			return api.AuditEntry{}, fmt.Errorf("fsync journal: %w", err)
		}
	}
	j.entries = append(j.entries, e)
	return e, nil
}

// Restart replaces the journal by a single entry that continues the chain
// (its prev is the old head), so a demo reset keeps the chain verifiable
// while the file starts small again. The file is replaced atomically.
func (j *Journal) Restart(at time.Time, actor string, kind api.EventKind, payload any) (api.AuditEntry, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return api.AuditEntry{}, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	seq, prev := j.head()
	e := api.AuditEntry{Seq: seq + 1, TS: ts(at), Actor: actor, Kind: kind, Payload: raw, Prev: prev}
	if e.Hash, err = HashEntry(e); err != nil {
		return api.AuditEntry{}, err
	}
	if j.f != nil {
		line, err := json.Marshal(e)
		if err != nil {
			return api.AuditEntry{}, err
		}
		tmp := j.path + ".tmp"
		if err := writeFileSync(tmp, append(line, '\n')); err != nil {
			return api.AuditEntry{}, err
		}
		if err := os.Rename(tmp, j.path); err != nil {
			return api.AuditEntry{}, err
		}
		syncDir(filepath.Dir(j.path))
		f, err := os.OpenFile(j.path, os.O_RDWR|os.O_APPEND, 0o600) // #nosec G304 -- path from configuration
		if err != nil {
			return api.AuditEntry{}, err
		}
		_ = j.f.Close()
		j.f = f
	}
	j.entries = []api.AuditEntry{e}
	return e, nil
}

func writeFileSync(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) // #nosec G304 -- path from configuration
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil { // #nosec G304 -- directory from configuration
		_ = d.Sync()
		_ = d.Close()
	}
}

// Entries returns up to limit entries with seq > after, and whether more
// follow.
func (j *Journal) Entries(after int64, limit int) ([]api.AuditEntry, bool) {
	const maxAuditPage = 200
	if limit <= 0 {
		return nil, false
	}
	if limit > maxAuditPage {
		limit = maxAuditPage
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]api.AuditEntry, 0, min(limit, len(j.entries)))
	for _, e := range j.entries {
		if e.Seq <= after {
			continue
		}
		if len(out) == limit {
			return out, true
		}
		out = append(out, e)
	}
	return out, false
}

// All returns every entry, for replay.
func (j *Journal) All() []api.AuditEntry {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]api.AuditEntry(nil), j.entries...)
}

// Verify checks the chain. A file-backed journal is read again from disk,
// so an edit of the file is found even though memory still holds the
// original; the head on disk must also equal the head in memory.
func (j *Journal) Verify() api.AuditVerifyResult {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		var buf bytes.Buffer
		for _, e := range j.entries {
			b, _ := json.Marshal(e)
			buf.Write(append(b, '\n'))
		}
		_, res := readChain(&buf)
		return res
	}
	f, err := os.Open(j.path) // #nosec G304 -- path from configuration
	if err != nil {
		return api.AuditVerifyResult{OK: false, Error: "journal unreadable"}
	}
	defer func() { _ = f.Close() }()
	_, res := readChain(f)
	if res.OK {
		seq, head := j.head()
		if res.Head != head || res.Entries != int64(len(j.entries)) {
			res.OK, res.FailedAtSeq, res.Error = false, seq, "the file's head differs from the running state"
		}
	}
	return res
}

// VerifyFile checks a journal file without opening it for writing.
func VerifyFile(path string) (api.AuditVerifyResult, error) {
	f, err := os.Open(path) // #nosec G304 -- path from the caller
	if err != nil {
		return api.AuditVerifyResult{}, err
	}
	defer func() { _ = f.Close() }()
	_, res := readChain(f)
	return res, nil
}

// Close closes the file.
func (j *Journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		return nil
	}
	err := j.f.Close()
	j.f = nil
	return err
}
