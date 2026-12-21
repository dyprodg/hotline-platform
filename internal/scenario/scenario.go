// Package scenario defines the YAML format that describes a simulated
// contact center: opening hours, demand, intents, queues, teams, shifts and
// incidents. A scenario is pure data; the simulator in package sim turns it
// into events.
package scenario

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Scenario is the root of a scenario file.
type Scenario struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Company     string `yaml:"company"`
	OrgID       string `yaml:"org_id"`
	Seed        uint64 `yaml:"seed"`
	Timezone    string `yaml:"timezone"`
	// Start is a local date-time in Timezone, e.g. "2026-01-05T00:00".
	Start    string   `yaml:"start"`
	Duration Duration `yaml:"duration"`

	Hours     Hours      `yaml:"hours"`
	Demand    Demand     `yaml:"demand"`
	Customers Customers  `yaml:"customers"`
	IVR       IVR        `yaml:"ivr"`
	Intents   []Intent   `yaml:"intents"`
	Queues    []Queue    `yaml:"queues"`
	Teams     []Team     `yaml:"teams"`
	Incidents []Incident `yaml:"incidents"`
	// AbsentAgents removes this many agents (the last ones of the largest
	// teams) from the roster, to model sickness or vacation.
	AbsentAgents int `yaml:"absent_agents"`

	loc   *time.Location
	start time.Time
}

// Hours describes when the hotline accepts contacts. Keys are lower-case
// English weekday names ("monday" ... "sunday"); a missing day is closed.
type Hours map[string]OpenWindow

// OpenWindow is an opening window on one day, local time "HH:MM".
type OpenWindow struct {
	Open  Clock `yaml:"open"`
	Close Clock `yaml:"close"`
}

// Demand describes how many contacts arrive and when.
type Demand struct {
	// DailyVolume is the expected number of new contacts on a weekday with
	// factor 1.0, before repeat contacts and incidents.
	DailyVolume float64 `yaml:"daily_volume"`
	// WeekdayFactor scales DailyVolume per weekday (same keys as Hours).
	WeekdayFactor map[string]float64 `yaml:"weekday_factor"`
	// HourlyProfile gives relative weights per local hour (0-23). Only hours
	// inside the opening window are used; the weights are normalised.
	HourlyProfile map[int]float64 `yaml:"hourly_profile"`
	// DailyNoise is the coefficient of variation of a per-day random factor.
	DailyNoise float64 `yaml:"daily_noise"`
	// ChannelMix is the default share per channel (voice, message, email).
	ChannelMix map[string]float64 `yaml:"channel_mix"`
}

// Customers describes the simulated customer base.
type Customers struct {
	Population   int                `yaml:"population"`
	BusinessRate float64            `yaml:"business_rate"`
	Languages    map[string]float64 `yaml:"languages"`
	// Patience is the mean time a caller waits before hanging up, per channel.
	Patience map[string]Duration `yaml:"patience"`
	// RepeatProbability is the chance that an unresolved contact comes back.
	RepeatProbability float64 `yaml:"repeat_probability"`
	// RepeatDelay is the range in which the repeat contact happens.
	RepeatDelayMin Duration `yaml:"repeat_delay_min"`
	RepeatDelayMax Duration `yaml:"repeat_delay_max"`
	// SurveyRate is the share of contacts that answer the satisfaction survey.
	SurveyRate float64 `yaml:"survey_rate"`
}

// IVR describes the voice menu in front of the queues.
type IVR struct {
	FlowID   string   `yaml:"flow_id"`
	FlowName string   `yaml:"flow_name"`
	Duration Duration `yaml:"duration"`
}

// Intent is a reason for contacting the hotline.
type Intent struct {
	ID    string  `yaml:"id"`
	Name  string  `yaml:"name"`
	Share float64 `yaml:"share"`
	Queue string  `yaml:"queue"`
	// TalkTime is the mean handle time without hold and after-call work.
	TalkTime Duration `yaml:"talk_time"`
	ACWTime  Duration `yaml:"acw_time"`
	HoldRate float64  `yaml:"hold_rate"`
	HoldTime Duration `yaml:"hold_time"`
	// SelfServiceRate is the share of voice contacts the IVR resolves alone.
	SelfServiceRate float64 `yaml:"self_service_rate"`
	// MisrouteRate is the share of voice contacts the IVR sends to MisrouteTo
	// instead of Queue; agents there transfer them to the right queue.
	MisrouteRate float64 `yaml:"misroute_rate"`
	MisrouteTo   string  `yaml:"misroute_to"`
	// Resolution is the base probability that the first agent resolves it.
	Resolution float64  `yaml:"resolution"`
	WrapUps    []WrapUp `yaml:"wrapups"`
	// Priority raises the routing priority (higher is served first).
	Priority int `yaml:"priority"`
}

// WrapUp is an after-call work code.
type WrapUp struct {
	Code     string `yaml:"code"`
	Resolved bool   `yaml:"resolved"`
}

// Queue is an ACD queue.
type Queue struct {
	ID    string `yaml:"id"`
	Name  string `yaml:"name"`
	Skill string `yaml:"skill"`
	// ServiceLevel: Target share answered within Threshold.
	ServiceLevel ServiceLevel `yaml:"service_level"`
	Overflow     *Overflow    `yaml:"overflow"`
}

// ServiceLevel is a service-level objective.
type ServiceLevel struct {
	Target    float64  `yaml:"target"`
	Threshold Duration `yaml:"threshold"`
}

// Overflow moves waiting contacts to another queue after a while.
type Overflow struct {
	After Duration `yaml:"after"`
	To    string   `yaml:"to"`
}

// Team is a group of agents with the same skills and shift pattern.
type Team struct {
	ID     string         `yaml:"id"`
	Name   string         `yaml:"name"`
	Site   string         `yaml:"site"`
	Size   int            `yaml:"size"`
	Skills map[string]int `yaml:"skills"`
	Shifts []Shift        `yaml:"shifts"`
	// SeniorShare is the share of experienced agents (faster, better
	// resolution).
	SeniorShare float64 `yaml:"senior_share"`
	// SlowACWAgents makes this many agents need SlowACWFactor times longer
	// for after-call work. Used to plant a pattern for the dashboards.
	SlowACWAgents int     `yaml:"slow_acw_agents"`
	SlowACWFactor float64 `yaml:"slow_acw_factor"`
}

// Shift is a working window. Share is the fraction of the team on this
// shift; shifts without a share split the rest evenly. Days defaults to
// Monday to Friday. Overrides change the times on single days.
type Shift struct {
	Share     float64               `yaml:"share"`
	Start     Clock                 `yaml:"start"`
	End       Clock                 `yaml:"end"`
	Days      []string              `yaml:"days"`
	Overrides map[string]ShiftTimes `yaml:"overrides"`
}

// ShiftTimes replaces a shift's times on one day.
type ShiftTimes struct {
	Start Clock `yaml:"start"`
	End   Clock `yaml:"end"`
}

// Times returns the shift's start and end on the given day key.
func (sh Shift) Times(day string) (start, end Clock) {
	if o, ok := sh.Overrides[day]; ok {
		return o.Start, o.End
	}
	return sh.Start, sh.End
}

// ShiftSizes splits the team's agents over its shifts by share, using the
// largest-remainder method so the sizes always add up to n.
func (t Team) ShiftSizes(n int) []int {
	shares := make([]float64, len(t.Shifts))
	var fixed float64
	var open int
	for i, sh := range t.Shifts {
		shares[i] = sh.Share
		fixed += sh.Share
		if sh.Share == 0 {
			open++
		}
	}
	for i := range shares {
		if shares[i] == 0 && open > 0 {
			shares[i] = max(0, 1-fixed) / float64(open)
		}
	}
	sizes := make([]int, len(shares))
	rem := make([]float64, len(shares))
	total := 0
	for i, sh := range shares {
		exact := sh * float64(n)
		sizes[i] = int(exact)
		rem[i] = exact - float64(sizes[i])
		total += sizes[i]
	}
	for ; total < n; total++ {
		best := 0
		for i := range rem {
			if rem[i] > rem[best] {
				best = i
			}
		}
		sizes[best]++
		rem[best] = -1
	}
	return sizes
}

// Incident changes demand for one intent during a time window.
type Incident struct {
	Name string `yaml:"name"`
	// At is a local date-time "2006-01-02T15:04".
	At         string   `yaml:"at"`
	Duration   Duration `yaml:"duration"`
	Intent     string   `yaml:"intent"`
	Multiplier float64  `yaml:"multiplier"`

	start time.Time
}

// Load reads a scenario file. A scenario may name another file in
// "extends"; the base is loaded first and this file's keys override it
// (maps merge recursively, lists and scalars replace).
func Load(path string) (*Scenario, error) {
	merged, err := loadMerged(path, 0)
	if err != nil {
		return nil, err
	}
	raw, err := yaml.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("scenario %s: %w", path, err)
	}
	var s Scenario
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("scenario %s: %w", path, err)
	}
	if err := s.Validate(); err != nil {
		return nil, fmt.Errorf("scenario %s: %w", path, err)
	}
	return &s, nil
}

const maxExtendsDepth = 5

func loadMerged(path string, depth int) (map[string]any, error) {
	if depth > maxExtendsDepth {
		return nil, fmt.Errorf("scenario %s: extends nested deeper than %d", path, maxExtendsDepth)
	}
	data, err := os.ReadFile(path) //nolint:gosec // path comes from the operator
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("scenario %s: %w", path, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("scenario %s: empty file", path)
	}
	base, ok := doc["extends"]
	if !ok {
		return doc, nil
	}
	delete(doc, "extends")
	baseName, ok := base.(string)
	if !ok {
		return nil, fmt.Errorf("scenario %s: extends must be a file name", path)
	}
	parent, err := loadMerged(filepath.Join(filepath.Dir(path), baseName), depth+1)
	if err != nil {
		return nil, err
	}
	return merge(parent, doc), nil
}

func merge(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		bm, bok := out[k].(map[string]any)
		om, ook := v.(map[string]any)
		if bok && ook {
			out[k] = merge(bm, om)
			continue
		}
		out[k] = v
	}
	return out
}

// Location returns the scenario's time zone. Only valid after Validate.
func (s *Scenario) Location() *time.Location { return s.loc }

// StartTime returns the simulation start. Only valid after Validate.
func (s *Scenario) StartTime() time.Time { return s.start }

// EndTime returns the simulation end. Only valid after Validate.
func (s *Scenario) EndTime() time.Time { return s.start.Add(s.Duration.D()) }

// IncidentStart returns the parsed start of incident i.
func (s *Scenario) IncidentStart(i int) time.Time { return s.Incidents[i].start }

// QueueByID returns the queue with the given id.
func (s *Scenario) QueueByID(id string) (Queue, bool) {
	for _, q := range s.Queues {
		if q.ID == id {
			return q, true
		}
	}
	return Queue{}, false
}

// Weekdays lists the keys used in Hours, WeekdayFactor and Shift.Days.
var Weekdays = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

// DayKey returns the scenario key for a weekday.
func DayKey(d time.Weekday) string { return Weekdays[d] }

// Validate checks the scenario for consistency and resolves time values.
func (s *Scenario) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if s.Name == "" {
		add("name is required")
	}
	if s.OrgID == "" {
		add("org_id is required")
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		add("timezone: %v", err)
		loc = time.UTC
	}
	s.loc = loc
	s.start, err = time.ParseInLocation("2006-01-02T15:04", s.Start, loc)
	if err != nil {
		add("start: %v", err)
	}
	if s.Duration.D() <= 0 {
		add("duration must be positive")
	}
	for day, w := range s.Hours {
		if !validDay(day) {
			add("hours: unknown day %q", day)
		}
		if w.Close <= w.Open {
			add("hours.%s: close must be after open", day)
		}
	}
	if len(s.Hours) == 0 {
		add("hours: at least one open day is required")
	}
	if s.Demand.DailyVolume <= 0 {
		add("demand.daily_volume must be positive")
	}
	for day := range s.Demand.WeekdayFactor {
		if !validDay(day) {
			add("demand.weekday_factor: unknown day %q", day)
		}
	}
	for h, w := range s.Demand.HourlyProfile {
		if h < 0 || h > 23 || w < 0 {
			add("demand.hourly_profile: invalid entry %d: %v", h, w)
		}
	}
	checkShares(&errs, "demand.channel_mix", s.Demand.ChannelMix, map[string]bool{"voice": true, "message": true, "email": true})
	checkShares(&errs, "customers.languages", s.Customers.Languages, nil)
	if s.Customers.Population <= 0 {
		add("customers.population must be positive")
	}
	if s.Customers.RepeatDelayMax.D() < s.Customers.RepeatDelayMin.D() {
		add("customers: repeat_delay_max must not be below repeat_delay_min")
	}
	if s.IVR.FlowID == "" || s.IVR.Duration.D() <= 0 {
		add("ivr: flow_id and a positive duration are required")
	}

	queues := map[string]bool{}
	for _, q := range s.Queues {
		if q.ID == "" || q.Skill == "" {
			add("queue %q: id and skill are required", q.Name)
		}
		if queues[q.ID] {
			add("queue %q: duplicate id", q.ID)
		}
		queues[q.ID] = true
		if q.ServiceLevel.Threshold.D() <= 0 || q.ServiceLevel.Target <= 0 || q.ServiceLevel.Target > 1 {
			add("queue %q: service_level needs a target in (0,1] and a positive threshold", q.ID)
		}
	}
	for _, q := range s.Queues {
		if q.Overflow != nil && !queues[q.Overflow.To] {
			add("queue %q: overflow to unknown queue %q", q.ID, q.Overflow.To)
		}
	}

	var shareSum float64
	intents := map[string]bool{}
	for _, in := range s.Intents {
		if intents[in.ID] {
			add("intent %q: duplicate id", in.ID)
		}
		intents[in.ID] = true
		shareSum += in.Share
		if !queues[in.Queue] {
			add("intent %q: unknown queue %q", in.ID, in.Queue)
		}
		if in.MisrouteRate > 0 && !queues[in.MisrouteTo] {
			add("intent %q: unknown misroute_to queue %q", in.ID, in.MisrouteTo)
		}
		if in.TalkTime.D() <= 0 || in.ACWTime.D() < 0 {
			add("intent %q: talk_time must be positive", in.ID)
		}
		if len(in.WrapUps) == 0 {
			add("intent %q: at least one wrap-up code is required", in.ID)
		}
		for _, p := range []float64{in.HoldRate, in.SelfServiceRate, in.MisrouteRate, in.Resolution} {
			if p < 0 || p > 1 {
				add("intent %q: rates must be between 0 and 1", in.ID)
				break
			}
		}
	}
	if len(s.Intents) == 0 {
		add("at least one intent is required")
	} else if shareSum < 0.999 || shareSum > 1.001 {
		add("intent shares sum to %.3f, want 1", shareSum)
	}

	skills := map[string]bool{}
	for _, t := range s.Teams {
		if t.Size <= 0 || len(t.Shifts) == 0 {
			add("team %q: size and at least one shift are required", t.ID)
		}
		for sk, lvl := range t.Skills {
			skills[sk] = true
			if lvl < 1 || lvl > 5 {
				add("team %q: skill %q level must be 1-5", t.ID, sk)
			}
		}
		var shareSum float64
		for _, sh := range t.Shifts {
			shareSum += sh.Share
			if sh.Share < 0 {
				add("team %q: shift share must not be negative", t.ID)
			}
		}
		if shareSum > 1.001 {
			add("team %q: shift shares sum to %.2f, more than 1", t.ID, shareSum)
		}
		for i, sh := range t.Shifts {
			if sh.End <= sh.Start {
				add("team %q shift %d: end must be after start", t.ID, i)
			}
			for _, d := range sh.Days {
				if !validDay(d) {
					add("team %q shift %d: unknown day %q", t.ID, i, d)
				}
			}
			for d, o := range sh.Overrides {
				if !validDay(d) || o.End <= o.Start {
					add("team %q shift %d: invalid override for %q", t.ID, i, d)
				}
			}
		}
		if t.SlowACWAgents > t.Size {
			add("team %q: slow_acw_agents exceeds size", t.ID)
		}
	}
	for _, q := range s.Queues {
		if !skills[q.Skill] {
			add("queue %q: no team has skill %q", q.ID, q.Skill)
		}
	}
	for i := range s.Incidents {
		in := &s.Incidents[i]
		in.start, err = time.ParseInLocation("2006-01-02T15:04", in.At, loc)
		if err != nil {
			add("incident %q: at: %v", in.Name, err)
		}
		if !intents[in.Intent] {
			add("incident %q: unknown intent %q", in.Name, in.Intent)
		}
		if in.Multiplier < 0 || in.Duration.D() <= 0 {
			add("incident %q: needs a positive duration and a non-negative multiplier", in.Name)
		}
	}
	if s.AbsentAgents < 0 {
		add("absent_agents must not be negative")
	}
	return errors.Join(errs...)
}

func validDay(d string) bool {
	for _, w := range Weekdays {
		if w == d {
			return true
		}
	}
	return false
}

func checkShares(errs *[]error, name string, m map[string]float64, allowed map[string]bool) {
	if len(m) == 0 {
		*errs = append(*errs, fmt.Errorf("%s: at least one entry is required", name))
		return
	}
	var sum float64
	for k, v := range m {
		if allowed != nil && !allowed[k] {
			*errs = append(*errs, fmt.Errorf("%s: unknown key %q", name, k))
		}
		if v < 0 {
			*errs = append(*errs, fmt.Errorf("%s: %q is negative", name, k))
		}
		sum += v
	}
	if sum < 0.999 || sum > 1.001 {
		*errs = append(*errs, fmt.Errorf("%s: shares sum to %.3f, want 1", name, sum))
	}
}

// ShiftTo moves the scenario to a new start, keeping incidents at the same
// offset from the start. Only valid after Validate. Long-running services
// use it to replay a scenario week after week in step with the wall clock.
func (s *Scenario) ShiftTo(start time.Time) {
	start = start.In(s.loc)
	delta := start.Sub(s.start)
	s.start = start
	s.Start = start.Format("2006-01-02T15:04")
	for i := range s.Incidents {
		in := &s.Incidents[i]
		in.start = in.start.Add(delta)
		in.At = in.start.Format("2006-01-02T15:04")
	}
}

// WeekStart returns 00:00 on the Monday of the week that contains t, in loc.
func WeekStart(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	back := (int(t.Weekday()) + 6) % 7
	d := t.AddDate(0, 0, -back)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
}
