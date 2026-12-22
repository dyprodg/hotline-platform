package telco

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func writeEntries(t *testing.T, path string, n int) *Journal {
	t.Helper()
	j, rec, err := OpenJournal(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !rec.Verify.OK || rec.Verify.Entries != 0 {
		t.Fatalf("fresh journal: %+v", rec)
	}
	for i := range n {
		if _, err := j.Append(SeedTime.Add(time.Duration(i)*time.Second), "ai-voice-l1", api.EventDiagnosticsRun,
			map[string]any{"customer_id": "C-1007", "n": i}); err != nil {
			t.Fatal(err)
		}
	}
	return j
}

func TestJournalChainsAndReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	j := writeEntries(t, path, 5)
	seq, head := j.Head()
	if seq != 5 || len(head) != 64 {
		t.Fatalf("head = %d %q", seq, head)
	}
	if res := j.Verify(); !res.OK || res.Entries != 5 || res.Head != head {
		t.Fatalf("verify = %+v", res)
	}
	_ = j.Close()
	j2, rec, err := OpenJournal(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = j2.Close() }()
	if s2, h2 := j2.Head(); s2 != 5 || h2 != head || !rec.Verify.OK || rec.TornBytes != 0 {
		t.Fatalf("reopened head %d %s, recovery %+v", s2, h2, rec)
	}
	first, _ := j2.Entries(0, 1)
	if first[0].Prev != GenesisHash {
		t.Errorf("first prev = %s", first[0].Prev)
	}
}

// Flipping one byte inside entry 3 must fail verification at exactly seq 3.
func TestJournalFlippedByteFailsAtThatSeq(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	j := writeEntries(t, path, 6)
	defer func() { _ = j.Close() }()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	third := lines[2]
	i := bytes.Index(third, []byte(`"n":2`))
	if i < 0 {
		t.Fatalf("payload not found in %s", third)
	}
	third[i+4] = '7' // "n":2 -> "n":7, still valid JSON
	if err := os.WriteFile(path, bytes.Join(lines, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	res := j.Verify()
	if res.OK || res.FailedAtSeq != 3 {
		t.Fatalf("verify after tampering = %+v, want failure at seq 3", res)
	}
	if res.Entries != 2 {
		t.Errorf("entries before the break = %d, want 2", res.Entries)
	}
	file, err := VerifyFile(path)
	if err != nil || file.FailedAtSeq != 3 {
		t.Errorf("VerifyFile = %+v %v", file, err)
	}
}

func TestJournalCutsATornLastLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	j := writeEntries(t, path, 3)
	_, head := j.Head()
	_ = j.Close()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"seq":4,"ts":"2026-12-21T10:00:`)
	_ = f.Close()

	j2, rec, err := OpenJournal(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = j2.Close() }()
	if rec.TornBytes == 0 || !rec.Verify.OK || rec.Verify.Head != head {
		t.Fatalf("recovery = %+v", rec)
	}
	if _, err := j2.Append(SeedTime, "x", api.EventDiagnosticsRun, map[string]int{}); err != nil {
		t.Fatal(err)
	}
	if res := j2.Verify(); !res.OK || res.Entries != 4 {
		t.Fatalf("after repair and append: %+v", res)
	}
}

func TestJournalRestartContinuesTheChain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	j := writeEntries(t, path, 4)
	defer func() { _ = j.Close() }()
	_, head := j.Head()
	en, err := j.Restart(SeedTime, "sara-sup", api.EventDemoReset, map[string]string{"previous_head": head})
	if err != nil {
		t.Fatal(err)
	}
	if en.Seq != 5 || en.Prev != head || j.Len() != 1 {
		t.Fatalf("restart entry %+v len %d", en, j.Len())
	}
	if _, err := j.Append(SeedTime, "x", api.EventDiagnosticsRun, map[string]int{}); err != nil {
		t.Fatal(err)
	}
	if res := j.Verify(); !res.OK || res.Entries != 2 {
		t.Fatalf("verify after restart: %+v", res)
	}
}

func TestJournalLimit(t *testing.T) {
	j := NewMemoryJournal(2)
	for range 2 {
		if _, err := j.Append(SeedTime, "x", api.EventDiagnosticsRun, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := j.Append(SeedTime, "x", api.EventDiagnosticsRun, 1); CodeOf(err) != api.ErrUnavailable {
		t.Fatalf("third append: %v", err)
	}
}
