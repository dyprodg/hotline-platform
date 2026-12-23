package api_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

func TestEventKindsAndTopics(t *testing.T) {
	kinds := api.AllEventKinds()
	if len(kinds) == 0 {
		t.Fatal("expected non-empty event kinds")
	}

	seen := make(map[string]bool, len(kinds))
	for _, k := range kinds {
		if seen[k] {
			t.Errorf("duplicate event kind: %q", k)
		}
		seen[k] = true

		if !api.ValidEventKind(k) {
			t.Errorf("ValidEventKind(%q) = false", k)
		}
		if topic := api.EventTopic(k); topic == "" {
			t.Errorf("EventTopic(%q) is empty", k)
		}
	}

	if api.ValidEventKind("unknown.event") {
		t.Error("expected unknown.event to be invalid")
	}
}

func TestEnumsValid(t *testing.T) {
	for _, p := range api.AllPresences {
		if !p.Valid() {
			t.Errorf("Presence(%q).Valid() = false", p)
		}
	}
	if api.Presence("INVALID").Valid() {
		t.Error("expected INVALID presence to fail validation")
	}

	for _, r := range api.AllRoutingStatuses {
		if !r.Valid() {
			t.Errorf("RoutingStatus(%q).Valid() = false", r)
		}
	}
	if api.RoutingStatus("INVALID").Valid() {
		t.Error("expected INVALID routing status to fail validation")
	}
}

func TestFixturesDeterministicAndConsistent(t *testing.T) {
	s1 := api.Fixtures()
	s2 := api.Fixtures()
	if !reflect.DeepEqual(s1, s2) {
		t.Fatal("Fixtures() must be deterministic across calls")
	}

	queues := make(map[string]bool, len(s1.Queues))
	for _, q := range s1.Queues {
		queues[q.VQID] = true
	}

	agents := make(map[string]bool, len(s1.Agents))
	for _, a := range s1.Agents {
		if !a.Presence.Valid() {
			t.Errorf("agent %s has invalid presence %q", a.ID, a.Presence)
		}
		if !a.Routing.Valid() {
			t.Errorf("agent %s has invalid routing %q", a.ID, a.Routing)
		}
		agents[a.ID] = true
	}

	for _, ix := range s1.Interactions {
		if !queues[ix.VQID] {
			t.Errorf("interaction %s references unknown queue %q", ix.ID, ix.VQID)
		}
		if ix.AgentID != "" && !agents[ix.AgentID] {
			t.Errorf("interaction %s references unknown agent %q", ix.ID, ix.AgentID)
		}
	}
}

func TestOpsStreamFixtureStrictDecode(t *testing.T) {
	path := filepath.Join("testdata", "ops-stream.ndjson")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	lineNum := 0
	var prevSeq uint64
	for scanner.Scan() {
		lineNum++
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}

		var batch api.DeltaBatch
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&batch); err != nil {
			t.Fatalf("line %d: strict decode failed: %v", lineNum, err)
		}
		if batch.Seq <= prevSeq {
			t.Errorf("line %d: seq %d not strictly greater than %d", lineNum, batch.Seq, prevSeq)
		}
		prevSeq = batch.Seq

		if len(batch.Events) == 0 {
			t.Errorf("line %d: expected at least one event", lineNum)
		}
		for _, ev := range batch.Events {
			if !api.ValidEventKind(ev.Kind) {
				t.Errorf("line %d: unknown event kind %q", lineNum, ev.Kind)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	if lineNum == 0 {
		t.Fatal("ops-stream.ndjson is empty")
	}
}

func TestCommandJSONRoundTrip(t *testing.T) {
	cmd := api.Command{
		Type:           api.CmdAgentQueueAssign,
		AgentIDs:       []string{"a-017", "a-023"},
		Args:           map[string]any{"vq_id": "VQ_FIBER_TECH_DE"},
		Reason:         "spike mitigation",
		IdempotencyKey: "idem-123",
		DryRun:         true,
	}

	data, err := json.Marshal(cmd)
	if err != nil {
		t.Fatalf("marshal command: %v", err)
	}

	var decoded api.Command
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		t.Fatalf("decode command: %v", err)
	}
	if decoded.Type != cmd.Type || decoded.DryRun != cmd.DryRun || decoded.IdempotencyKey != cmd.IdempotencyKey {
		t.Fatalf("unexpected decoded command: %+v", decoded)
	}
}
