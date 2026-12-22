package routingcfg

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// Compile-time interface assertions.
var (
	_ api.ConfigSource   = (*Store)(nil)
	_ api.ScheduleSource = (*Store)(nil)
)

// ErrVersionNotFound is returned when rolling back or retrieving an unknown version.
var ErrVersionNotFound = errors.New("routingcfg: version not found")

// ErrEmergencyGroupNotFound is returned when toggling an unknown emergency group.
var ErrEmergencyGroupNotFound = errors.New("routingcfg: emergency group not found")

// Store manages routing configuration through a Draft -> Validate -> Atomic Publish
// lifecycle with immutable version history and rollback support.
//
// All exported methods are safe for concurrent use.
type Store struct {
	mu       sync.RWMutex
	now      func() time.Time
	draft    Config
	active   VersionRecord
	versions []VersionRecord

	// Precomputed read indexes for the active published snapshot.
	queueIdx   map[string]VirtualQueue
	schedIdx   map[string]ScheduleGroup
	emgIdx     map[string]EmergencyGroup
	emgGlobal  bool
	emgGlobals []EmergencyGroup
}

// NewStore validates and publishes seed as version 1.
func NewStore(seed Config, now func() time.Time) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	if err := Validate(seed); err != nil {
		return nil, fmt.Errorf("routingcfg: invalid seed config: %w", err)
	}
	s := &Store{
		now:   now,
		draft: seed.Clone(),
	}
	rec, err := s.makeVersionRecord(1, seed.Clone(), "system", "initial seed")
	if err != nil {
		return nil, err
	}
	s.applyPublished(rec)
	return s, nil
}

// Draft returns a deep copy of the current editable draft.
func (s *Store) Draft() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.draft.Clone()
}

// SetDraft replaces the editable draft without affecting the published config.
func (s *Store) SetDraft(cfg Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.draft = cfg.Clone()
}

// ValidateDraft checks the current draft against all validation rules.
func (s *Store) ValidateDraft() error {
	s.mu.RLock()
	d := s.draft.Clone()
	s.mu.RUnlock()
	return Validate(d)
}

// Publish validates the current draft and, only if valid, atomically publishes
// it as the next immutable version. If validation fails, the active published
// snapshot is completely unchanged.
func (s *Store) Publish(author, note string) (VersionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	candidate := s.draft.Clone()
	if err := Validate(candidate); err != nil {
		return VersionRecord{}, err
	}
	nextVer := len(s.versions) + 1
	rec, err := s.makeVersionRecord(nextVer, candidate, author, note)
	if err != nil {
		return VersionRecord{}, err
	}
	s.applyPublished(rec)
	return cloneVersionRecord(rec), nil
}

// Active returns a deep copy of the currently published version record.
func (s *Store) Active() VersionRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneVersionRecord(s.active)
}

// Version returns the published VersionRecord for version number v.
func (s *Store) Version(v int) (VersionRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rec := range s.versions {
		if rec.Version == v {
			return cloneVersionRecord(rec), nil
		}
	}
	return VersionRecord{}, fmt.Errorf("%w: %d", ErrVersionNotFound, v)
}

// Versions returns copies of all published versions in ascending order.
func (s *Store) Versions() []VersionRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]VersionRecord, len(s.versions))
	for i, rec := range s.versions {
		out[i] = cloneVersionRecord(rec)
	}
	return out
}

// Rollback atomically restores the active configuration and draft from a
// previously published version, appending a new immutable version record so
// history remains linear and auditable.
func (s *Store) Rollback(targetVersion int, author, note string) (VersionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var found *VersionRecord
	for i := range s.versions {
		if s.versions[i].Version == targetVersion {
			found = &s.versions[i]
			break
		}
	}
	if found == nil {
		return VersionRecord{}, fmt.Errorf("%w: %d", ErrVersionNotFound, targetVersion)
	}
	if note == "" {
		note = fmt.Sprintf("rollback to v%d", targetVersion)
	}
	nextVer := len(s.versions) + 1
	restored := found.Config.Clone()
	rec, err := s.makeVersionRecord(nextVer, restored, author, note)
	if err != nil {
		return VersionRecord{}, err
	}
	s.draft = restored.Clone()
	s.applyPublished(rec)
	return cloneVersionRecord(rec), nil
}

// SetEmergency atomically updates an emergency group's active state, banner
// reason, author, and timestamp, publishing a new immutable version.
func (s *Store) SetEmergency(groupID string, active bool, reason, author string) (VersionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	nextCfg := s.active.Config.Clone()
	found := false
	for i := range nextCfg.EmergencyGroups {
		if nextCfg.EmergencyGroups[i].ID == groupID {
			nextCfg.EmergencyGroups[i].Active = active
			nextCfg.EmergencyGroups[i].Reason = reason
			nextCfg.EmergencyGroups[i].Author = author
			nextCfg.EmergencyGroups[i].UpdatedAt = s.now().UTC()
			found = true
			break
		}
	}
	if !found {
		return VersionRecord{}, fmt.Errorf("%w: %s", ErrEmergencyGroupNotFound, groupID)
	}
	note := fmt.Sprintf("emergency %s set active=%t", groupID, active)
	if reason != "" {
		note += ": " + reason
	}
	nextVer := len(s.versions) + 1
	rec, err := s.makeVersionRecord(nextVer, nextCfg, author, note)
	if err != nil {
		return VersionRecord{}, err
	}
	s.draft = nextCfg.Clone()
	s.applyPublished(rec)
	return cloneVersionRecord(rec), nil
}

// Queue implements api.ConfigSource.
func (s *Store) Queue(vqID string) (api.QueueConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	q, ok := s.queueIdx[vqID]
	if !ok {
		return api.QueueConfig{}, false
	}
	return q.ToAPIQueueConfig(), true
}

// Queues implements api.ConfigSource.
func (s *Store) Queues() []api.QueueConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]api.QueueConfig, len(s.active.Config.Queues))
	for i, q := range s.active.Config.Queues {
		out[i] = q.ToAPIQueueConfig()
	}
	return out
}

// EmergencyActive implements api.ConfigSource.
func (s *Store) EmergencyActive(groupID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if groupID == "" {
		return s.emgGlobal
	}
	eg, ok := s.emgIdx[groupID]
	return ok && eg.Active
}

// Status implements api.ScheduleSource.
//
// Precedence:
//  1. Active global emergency group overrides all schedules (returns Open: false).
//  2. Active schedule-linked emergency group overrides that schedule group.
//  3. Custom holidays and Swiss cantonal/national holidays close the group.
//  4. Matching weekly business-hours window opens the group.
func (s *Store) Status(groupID string, at time.Time) api.ScheduleStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()

	sg, ok := s.schedIdx[groupID]
	if !ok {
		return api.ScheduleStatus{
			GroupID: groupID,
			Open:    false,
			Reason:  fmt.Sprintf("unknown schedule group %q", groupID),
		}
	}

	// 1. Global emergency overrides every schedule.
	for _, eg := range s.emgGlobals {
		if eg.Active {
			reason := fmt.Sprintf("emergency:%s", eg.ID)
			if eg.Reason != "" {
				reason = fmt.Sprintf("emergency:%s (%s)", eg.ID, eg.Reason)
			}
			return api.ScheduleStatus{
				GroupID: groupID,
				Open:    false,
				Reason:  reason,
			}
		}
	}

	// 2. Schedule-linked emergency override.
	if sg.EmergencyGroup != "" {
		if eg, ok := s.emgIdx[sg.EmergencyGroup]; ok && eg.Active {
			reason := fmt.Sprintf("emergency:%s", eg.ID)
			if eg.Reason != "" {
				reason = fmt.Sprintf("emergency:%s (%s)", eg.ID, eg.Reason)
			}
			return api.ScheduleStatus{
				GroupID: groupID,
				Open:    false,
				Reason:  reason,
			}
		}
	}

	loc, err := time.LoadLocation(sg.Timezone)
	if err != nil {
		loc = time.UTC
	}
	local := at.In(loc)
	dateStr := local.Format("2006-01-02")

	// 3a. Custom holidays.
	for _, h := range sg.CustomHolidays {
		if h.Date == dateStr {
			return api.ScheduleStatus{
				GroupID: groupID,
				Open:    false,
				Reason:  fmt.Sprintf("holiday: %s (%s)", h.Name, h.Date),
			}
		}
	}

	// 3b. Swiss statutory holidays.
	if h, isHoliday := CheckSwissHoliday(local, sg.Cantons); isHoliday {
		label := h.Canton
		if label == "" {
			label = "CH"
		}
		return api.ScheduleStatus{
			GroupID: groupID,
			Open:    false,
			Reason:  fmt.Sprintf("holiday: %s (%s, %s)", h.Name, label, h.Date),
		}
	}

	// 4. Business hours windows.
	curMin := local.Hour()*60 + local.Minute()
	wd := local.Weekday()
	for _, w := range sg.BusinessHours {
		if w.Weekday != wd {
			continue
		}
		startMin, okS := parseClockMinutes(w.Start, false)
		endMin, okE := parseClockMinutes(w.End, true)
		if !okS || !okE {
			continue
		}
		if curMin >= startMin && curMin < endMin {
			return api.ScheduleStatus{
				GroupID: groupID,
				Open:    true,
				Reason:  fmt.Sprintf("open: %s %s-%s (%s)", wd.String(), w.Start, w.End, sg.Timezone),
			}
		}
	}

	return api.ScheduleStatus{
		GroupID: groupID,
		Open:    false,
		Reason:  fmt.Sprintf("outside business hours (%s %s)", wd.String(), local.Format("15:04")),
	}
}

func (s *Store) applyPublished(rec VersionRecord) {
	queueIdx := make(map[string]VirtualQueue, len(rec.Config.Queues))
	for _, q := range rec.Config.Queues {
		queueIdx[q.ID] = q
	}
	schedIdx := make(map[string]ScheduleGroup, len(rec.Config.ScheduleGroups))
	for _, sg := range rec.Config.ScheduleGroups {
		schedIdx[sg.ID] = sg
	}
	emgIdx := make(map[string]EmergencyGroup, len(rec.Config.EmergencyGroups))
	var emgGlobals []EmergencyGroup
	emgGlobal := false
	for _, eg := range rec.Config.EmergencyGroups {
		emgIdx[eg.ID] = eg
		if eg.Scope == "global" {
			emgGlobals = append(emgGlobals, eg)
			if eg.Active {
				emgGlobal = true
			}
		}
	}

	s.active = rec
	s.versions = append(s.versions, rec)
	s.queueIdx = queueIdx
	s.schedIdx = schedIdx
	s.emgIdx = emgIdx
	s.emgGlobal = emgGlobal
	s.emgGlobals = emgGlobals
}

func (s *Store) makeVersionRecord(version int, cfg Config, author, note string) (VersionRecord, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return VersionRecord{}, fmt.Errorf("routingcfg: marshal config for hash: %w", err)
	}
	sum := sha256.Sum256(raw)
	return VersionRecord{
		Version:     version,
		SHA256:      hex.EncodeToString(sum[:]),
		Author:      author,
		Note:        note,
		PublishedAt: s.now().UTC(),
		Config:      cfg,
	}, nil
}

func cloneVersionRecord(rec VersionRecord) VersionRecord {
	out := rec
	out.Config = rec.Config.Clone()
	return out
}
