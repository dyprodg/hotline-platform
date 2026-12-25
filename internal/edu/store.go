package edu

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
)

// MaxPackBytes bounds the size of an imported pack.
const MaxPackBytes = 4 << 20

// PackInfo is a pack in the list of packs.
type PackInfo struct {
	ID        string     `json:"id"`
	Version   string     `json:"version"`
	Client    string     `json:"client"`
	Industry  string     `json:"industry"`
	Title     Text       `json:"title"`
	Languages []Language `json:"languages"`
	Products  int        `json:"products"`
	Scenarios int        `json:"scenarios"`
	WBTs      int        `json:"wbts"`
	Quests    int        `json:"quests"`
}

// Store keeps the packs in memory. It only ever holds valid packs and is
// safe for concurrent use.
//
// A stored pack is never changed: every write replaces it with a new copy.
// The engine relies on this to share one snapshot between running calls.
type Store struct {
	mu    sync.RWMutex
	packs map[string]*Pack
}

// NewStore returns a store with the HelvetiaTel starter pack.
func NewStore() *Store {
	p := HelvetiaTelPack()
	return &Store{packs: map[string]*Pack{p.ID: &p}}
}

// clonePack makes a deep copy. A pack is a plain JSON document, so the
// round trip loses nothing.
func clonePack(p Pack) (*Pack, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("copy pack: %w", err)
	}
	var out Pack
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("copy pack: %w", err)
	}
	return &out, nil
}

// snapshot returns the stored pack itself. The caller must not change it.
func (s *Store) snapshot(id string) (*Pack, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.packs[id]
	if !ok {
		return nil, fmt.Errorf("%w: pack %q", ErrNotFound, id)
	}
	return p, nil
}

// ListPacks returns a summary of every pack, sorted by id.
func (s *Store) ListPacks() []PackInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]PackInfo, 0, len(s.packs))
	for _, p := range s.packs {
		out = append(out, PackInfo{ID: p.ID, Version: p.Version, Client: p.Client, Industry: p.Industry, Title: p.Title,
			Languages: slices.Clone(p.Languages), Products: len(p.Products), Scenarios: len(p.Scenarios),
			WBTs: len(p.WBTModules), Quests: len(p.Quests)})
	}
	slices.SortFunc(out, func(a, b PackInfo) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// GetPack returns a copy of a pack.
func (s *Store) GetPack(id string) (Pack, error) {
	p, err := s.snapshot(id)
	if err != nil {
		return Pack{}, err
	}
	c, err := clonePack(*p)
	if err != nil {
		return Pack{}, err
	}
	return *c, nil
}

// SavePack adds a pack or replaces the one with the same id. An invalid
// pack is refused with a *ValidationError and changes nothing.
func (s *Store) SavePack(p Pack) error {
	if err := checkPack(p); err != nil {
		return err
	}
	c, err := clonePack(p)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.packs[c.ID] = c
	return nil
}

// DeletePack removes a pack. Running calls finish on their snapshot.
func (s *Store) DeletePack(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.packs[id]; !ok {
		return fmt.Errorf("%w: pack %q", ErrNotFound, id)
	}
	delete(s.packs, id)
	return nil
}

// DecodePack reads one pack document without checking its content. Unknown
// fields are refused, so a typo never silently drops content.
func DecodePack(data []byte) (Pack, error) {
	if len(data) > MaxPackBytes {
		return Pack{}, fmt.Errorf("%w: pack is larger than %d bytes", ErrInvalid, MaxPackBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var p Pack
	if err := dec.Decode(&p); err != nil {
		return Pack{}, fmt.Errorf("%w: pack JSON: %w", ErrInvalid, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Pack{}, fmt.Errorf("%w: pack JSON: data after the document", ErrInvalid)
	}
	return p, nil
}

// ImportJSON reads one pack document with DecodePack and saves it like
// SavePack.
func (s *Store) ImportJSON(data []byte) (Pack, error) {
	p, err := DecodePack(data)
	if err != nil {
		return Pack{}, err
	}
	if err := s.SavePack(p); err != nil {
		return Pack{}, err
	}
	return p, nil
}

// ExportJSON returns a pack as an indented document ImportJSON accepts.
func (s *Store) ExportJSON(id string) ([]byte, error) {
	p, err := s.snapshot(id)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(p); err != nil {
		return nil, fmt.Errorf("export pack: %w", err)
	}
	return buf.Bytes(), nil
}

// UpsertProduct adds a product to a pack or replaces the one with its id.
// Like every Upsert, it validates the whole pack and changes nothing when
// the result is invalid.
func (s *Store) UpsertProduct(packID string, x Product) error {
	return upsert(s, packID, x, func(p *Pack) *[]Product { return &p.Products }, func(x Product) string { return x.ID })
}

// UpsertPersona adds or replaces a persona.
func (s *Store) UpsertPersona(packID string, x Persona) error {
	return upsert(s, packID, x, func(p *Pack) *[]Persona { return &p.Personas }, func(x Persona) string { return x.ID })
}

// UpsertScenario adds or replaces a scenario.
func (s *Store) UpsertScenario(packID string, x Scenario) error {
	return upsert(s, packID, x, func(p *Pack) *[]Scenario { return &p.Scenarios }, func(x Scenario) string { return x.ID })
}

// UpsertWBT adds or replaces a learning module.
func (s *Store) UpsertWBT(packID string, x WBTModule) error {
	return upsert(s, packID, x, func(p *Pack) *[]WBTModule { return &p.WBTModules }, func(x WBTModule) string { return x.ID })
}

// UpsertQuest adds or replaces a quest.
func (s *Store) UpsertQuest(packID string, x Quest) error {
	return upsert(s, packID, x, func(p *Pack) *[]Quest { return &p.Quests }, func(x Quest) string { return x.ID })
}

// upsert holds the lock from read to write, so parallel edits of one pack
// cannot overwrite each other.
func upsert[T any](s *Store, packID string, x T, list func(*Pack) *[]T, id func(T) string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.packs[packID]
	if !ok {
		return fmt.Errorf("%w: pack %q", ErrNotFound, packID)
	}
	next := *old
	items := slices.Clone(*list(old))
	if i := slices.IndexFunc(items, func(o T) bool { return id(o) == id(x) }); i >= 0 {
		items[i] = x
	} else {
		items = append(items, x)
	}
	*list(&next) = items
	if err := checkPack(next); err != nil {
		return err
	}
	c, err := clonePack(next)
	if err != nil {
		return err
	}
	s.packs[packID] = c
	return nil
}
