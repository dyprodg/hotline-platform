package flowengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

var (
	// ErrFlowNotFound is returned when a flow ID does not exist in the store.
	ErrFlowNotFound = errors.New("flow not found")
	// ErrVersionNotFound is returned when a requested published version does not exist.
	ErrVersionNotFound = errors.New("flow version not found")
	// ErrValidationFailed is returned by Publish when validation reports issues.
	ErrValidationFailed = errors.New("flow validation failed")
)

// ValidationError wraps a ValidationResult returned when Publish fails validation.
type ValidationError struct {
	Result ValidationResult
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%s: %d issue(s)", ErrValidationFailed.Error(), len(e.Result.Issues))
}

func (e *ValidationError) Unwrap() error {
	return ErrValidationFailed
}

// FlowSummary provides lightweight metadata for listing flows in the store.
type FlowSummary struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	HasDraft      bool   `json:"has_draft"`
	ActiveVersion int    `json:"active_version"`
	LatestVersion int    `json:"latest_version"`
	SHA256        string `json:"sha256,omitempty"`
}

// JournalEntry records an auditable lifecycle event (draft save, publish, rollback).
type JournalEntry struct {
	Seq     uint64    `json:"seq"`
	At      time.Time `json:"at"`
	Action  string    `json:"action"` // draft_saved, published, rolled_back
	FlowID  string    `json:"flow_id"`
	Version int       `json:"version,omitempty"`
	SHA256  string    `json:"sha256,omitempty"`
}

// VariableChange records a variable definition change between two flow versions.
type VariableChange struct {
	Name    string `json:"name"`
	OldType string `json:"old_type"`
	NewType string `json:"new_type"`
}

// NodeChange records a modified node between two flow versions.
type NodeChange struct {
	ID     string   `json:"id"`
	Fields []string `json:"fields"`
}

// FlowDiff represents the structural difference between two FlowDocuments.
type FlowDiff struct {
	StartChanged     bool               `json:"start_changed,omitempty"`
	OldStart         string             `json:"old_start,omitempty"`
	NewStart         string             `json:"new_start,omitempty"`
	AddedVariables   []api.FlowVariable `json:"added_variables,omitempty"`
	RemovedVariables []api.FlowVariable `json:"removed_variables,omitempty"`
	ChangedVariables []VariableChange   `json:"changed_variables,omitempty"`
	AddedNodes       []string           `json:"added_nodes,omitempty"`
	RemovedNodes     []string           `json:"removed_nodes,omitempty"`
	ChangedNodes     []NodeChange       `json:"changed_nodes,omitempty"`
	AddedEdges       []Edge             `json:"added_edges,omitempty"`
	RemovedEdges     []Edge             `json:"removed_edges,omitempty"`
}

// Empty reports whether the diff contains no structural changes.
func (d FlowDiff) Empty() bool {
	return !d.StartChanged &&
		len(d.AddedVariables) == 0 &&
		len(d.RemovedVariables) == 0 &&
		len(d.ChangedVariables) == 0 &&
		len(d.AddedNodes) == 0 &&
		len(d.RemovedNodes) == 0 &&
		len(d.ChangedNodes) == 0 &&
		len(d.AddedEdges) == 0 &&
		len(d.RemovedEdges) == 0
}

type flowRecord struct {
	id            string
	flowType      string
	draft         *api.FlowDocument
	versions      map[int]api.FlowDocument
	versionOrder  []int
	activeVersion int
	nextVersion   int
}

// Store manages Flow Studio drafts, immutable SHA-256 published versions,
// rollbacks, structural diffs, and lifecycle journal entries.
type Store struct {
	mu      sync.RWMutex
	flows   map[string]*flowRecord
	journal []JournalEntry
	nextSeq uint64
	clock   func() time.Time
}

// NewStore creates a new in-memory lifecycle store.
func NewStore(clock func() time.Time) *Store {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	return &Store{
		flows: make(map[string]*flowRecord),
		clock: clock,
	}
}

func (s *Store) appendJournalLocked(action, flowID string, version int, hash string) {
	s.nextSeq++
	s.journal = append(s.journal, JournalEntry{
		Seq:     s.nextSeq,
		At:      s.clock(),
		Action:  action,
		FlowID:  flowID,
		Version: version,
		SHA256:  hash,
	})
}

// SaveDraft stores a deep-cloned draft copy of doc and returns the stored draft.
func (s *Store) SaveDraft(doc api.FlowDocument) (api.FlowDocument, error) {
	if doc.ID == "" {
		return api.FlowDocument{}, errors.New("flow id must not be empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.flows[doc.ID]
	if !ok {
		rec = &flowRecord{
			id:          doc.ID,
			flowType:    doc.Type,
			versions:    make(map[int]api.FlowDocument),
			nextVersion: 1,
		}
		s.flows[doc.ID] = rec
	} else if doc.Type != "" {
		rec.flowType = doc.Type
	}

	cloned := CloneFlow(doc)
	cloned.State = StateDraft
	cloned.SHA256 = ""
	rec.draft = &cloned

	s.appendJournalLocked("draft_saved", doc.ID, cloned.Version, "")
	return CloneFlow(cloned), nil
}

// GetDraft returns a deep clone of the current draft for id, if present.
func (s *Store) GetDraft(id string) (api.FlowDocument, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rec, ok := s.flows[id]
	if !ok || rec.draft == nil {
		return api.FlowDocument{}, false
	}
	return CloneFlow(*rec.draft), true
}

// ListFlows returns sorted summaries of all flows in the store.
func (s *Store) ListFlows() []FlowSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]FlowSummary, 0, len(s.flows))
	for _, rec := range s.flows {
		sum := FlowSummary{
			ID:            rec.id,
			Type:          rec.flowType,
			HasDraft:      rec.draft != nil,
			ActiveVersion: rec.activeVersion,
		}
		if len(rec.versionOrder) > 0 {
			sum.LatestVersion = rec.versionOrder[len(rec.versionOrder)-1]
		}
		if rec.activeVersion > 0 {
			if pub, ok := rec.versions[rec.activeVersion]; ok {
				sum.SHA256 = pub.SHA256
			}
		}
		out = append(out, sum)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Validate validates the current draft of id against refs.
func (s *Store) Validate(id string, refs References) (ValidationResult, error) {
	s.mu.RLock()
	rec, ok := s.flows[id]
	if !ok || rec.draft == nil {
		s.mu.RUnlock()
		return ValidationResult{}, fmt.Errorf("%w: %s", ErrFlowNotFound, id)
	}
	doc := CloneFlow(*rec.draft)
	s.mu.RUnlock()

	return Validate(doc, refs), nil
}

// Publish validates the current draft, assigns the next monotonic version number,
// computes its canonical SHA-256 hash, stores an immutable snapshot, and marks it active.
func (s *Store) Publish(id string, refs References) (api.FlowDocument, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.flows[id]
	if !ok || rec.draft == nil {
		return api.FlowDocument{}, fmt.Errorf("%w: %s", ErrFlowNotFound, id)
	}

	candidate := CloneFlow(*rec.draft)
	res := Validate(candidate, refs)
	if !res.Valid {
		return api.FlowDocument{}, &ValidationError{Result: res}
	}

	ver := rec.nextVersion
	rec.nextVersion++

	candidate.Version = ver
	candidate.State = StatePublished
	hash, err := ComputeHash(candidate)
	if err != nil {
		return api.FlowDocument{}, err
	}
	candidate.SHA256 = hash

	rec.versions[ver] = CloneFlow(candidate)
	rec.versionOrder = append(rec.versionOrder, ver)
	rec.activeVersion = ver
	rec.flowType = candidate.Type

	// Update draft version indicator without discarding draft edits structure.
	draftCopy := CloneFlow(candidate)
	draftCopy.State = StateDraft
	rec.draft = &draftCopy

	s.appendJournalLocked("published", id, ver, hash)
	return CloneFlow(candidate), nil
}

// GetPublished returns a deep clone of the currently active published version.
func (s *Store) GetPublished(id string) (api.FlowDocument, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rec, ok := s.flows[id]
	if !ok || rec.activeVersion == 0 {
		return api.FlowDocument{}, false
	}
	pub, ok := rec.versions[rec.activeVersion]
	if !ok {
		return api.FlowDocument{}, false
	}
	return CloneFlow(pub), true
}

// GetVersion returns a deep clone of a specific immutable published version.
func (s *Store) GetVersion(id string, version int) (api.FlowDocument, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rec, ok := s.flows[id]
	if !ok {
		return api.FlowDocument{}, false
	}
	pub, ok := rec.versions[version]
	if !ok {
		return api.FlowDocument{}, false
	}
	return CloneFlow(pub), true
}

// ListVersions returns deep clones of all published versions in ascending order.
func (s *Store) ListVersions(id string) []api.FlowDocument {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rec, ok := s.flows[id]
	if !ok {
		return nil
	}
	out := make([]api.FlowDocument, 0, len(rec.versionOrder))
	for _, ver := range rec.versionOrder {
		out = append(out, CloneFlow(rec.versions[ver]))
	}
	return out
}

// Rollback reactivates an existing immutable published version without altering
// any stored snapshot.
func (s *Store) Rollback(id string, targetVersion int) (api.FlowDocument, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.flows[id]
	if !ok {
		return api.FlowDocument{}, fmt.Errorf("%w: %s", ErrFlowNotFound, id)
	}
	target, ok := rec.versions[targetVersion]
	if !ok {
		return api.FlowDocument{}, fmt.Errorf("%w: %s v%d", ErrVersionNotFound, id, targetVersion)
	}
	rec.activeVersion = targetVersion
	s.appendJournalLocked("rolled_back", id, targetVersion, target.SHA256)
	return CloneFlow(target), nil
}

// Journal returns a copy of all lifecycle journal entries.
func (s *Store) Journal() []JournalEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]JournalEntry, len(s.journal))
	copy(out, s.journal)
	return out
}

// Diff computes a deterministic structural diff between two FlowDocuments.
func Diff(a, b api.FlowDocument) FlowDiff {
	var d FlowDiff

	if a.Start != b.Start {
		d.StartChanged = true
		d.OldStart = a.Start
		d.NewStart = b.Start
	}

	// Variables diff.
	varsA := make(map[string]api.FlowVariable, len(a.Variables))
	for _, v := range a.Variables {
		varsA[v.Name] = v
	}
	varsB := make(map[string]api.FlowVariable, len(b.Variables))
	for _, v := range b.Variables {
		varsB[v.Name] = v
	}
	for name, vb := range varsB {
		va, ok := varsA[name]
		if !ok {
			d.AddedVariables = append(d.AddedVariables, vb)
		} else if va.Type != vb.Type {
			d.ChangedVariables = append(d.ChangedVariables, VariableChange{
				Name:    name,
				OldType: va.Type,
				NewType: vb.Type,
			})
		}
	}
	for name, va := range varsA {
		if _, ok := varsB[name]; !ok {
			d.RemovedVariables = append(d.RemovedVariables, va)
		}
	}
	sort.Slice(d.AddedVariables, func(i, j int) bool { return d.AddedVariables[i].Name < d.AddedVariables[j].Name })
	sort.Slice(d.RemovedVariables, func(i, j int) bool { return d.RemovedVariables[i].Name < d.RemovedVariables[j].Name })
	sort.Slice(d.ChangedVariables, func(i, j int) bool { return d.ChangedVariables[i].Name < d.ChangedVariables[j].Name })

	// Nodes diff.
	nodesA := make(map[string]api.FlowNode, len(a.Nodes))
	for _, n := range a.Nodes {
		nodesA[n.ID] = n
	}
	nodesB := make(map[string]api.FlowNode, len(b.Nodes))
	for _, n := range b.Nodes {
		nodesB[n.ID] = n
	}
	for id, nb := range nodesB {
		na, ok := nodesA[id]
		if !ok {
			d.AddedNodes = append(d.AddedNodes, id)
			continue
		}
		changed := diffNodeFields(na, nb)
		if len(changed) > 0 {
			d.ChangedNodes = append(d.ChangedNodes, NodeChange{ID: id, Fields: changed})
		}
	}
	for id := range nodesA {
		if _, ok := nodesB[id]; !ok {
			d.RemovedNodes = append(d.RemovedNodes, id)
		}
	}
	sort.Strings(d.AddedNodes)
	sort.Strings(d.RemovedNodes)
	sort.Slice(d.ChangedNodes, func(i, j int) bool { return d.ChangedNodes[i].ID < d.ChangedNodes[j].ID })

	// Edges diff.
	edgesA := make(map[Edge]bool)
	for _, n := range a.Nodes {
		for _, e := range NodeEdges(n) {
			edgesA[e] = true
		}
	}
	edgesB := make(map[Edge]bool)
	for _, n := range b.Nodes {
		for _, e := range NodeEdges(n) {
			edgesB[e] = true
		}
	}
	for e := range edgesB {
		if !edgesA[e] {
			d.AddedEdges = append(d.AddedEdges, e)
		}
	}
	for e := range edgesA {
		if !edgesB[e] {
			d.RemovedEdges = append(d.RemovedEdges, e)
		}
	}
	edgeLess := func(list []Edge) func(i, j int) bool {
		return func(i, j int) bool {
			if list[i].From != list[j].From {
				return list[i].From < list[j].From
			}
			if list[i].Label != list[j].Label {
				return list[i].Label < list[j].Label
			}
			return list[i].To < list[j].To
		}
	}
	sort.Slice(d.AddedEdges, edgeLess(d.AddedEdges))
	sort.Slice(d.RemovedEdges, edgeLess(d.RemovedEdges))

	return d
}

func diffNodeFields(a, b api.FlowNode) []string {
	var fields []string
	if a.Type != b.Type {
		fields = append(fields, "type")
	}
	if a.X != b.X || a.Y != b.Y {
		fields = append(fields, "position")
	}
	if a.Next != b.Next {
		fields = append(fields, "next")
	}
	if !jsonEqual(a.On, b.On) {
		fields = append(fields, "on")
	}
	if !jsonEqual(a.Config, b.Config) {
		fields = append(fields, "config")
	}
	return fields
}

func jsonEqual(a, b any) bool {
	ba, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return string(ba) == string(bb)
}
