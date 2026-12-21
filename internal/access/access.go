// Package access simulates time-limited elevated access in memory: a request
// is approved by someone else, grants a role until a deadline, and every step
// lands in a hash-chained audit log. It mirrors the elevation workflow in
// infra/terraform/modules/identity-access and makes no AWS calls.
package access

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Defaults match the operator permission set (PT1H) and the executor.
const (
	DefaultMaxDuration    = time.Hour
	DefaultPendingTimeout = 30 * time.Minute
)

// Errors returned by Broker.
var (
	ErrInvalidRequest   = errors.New("access: invalid request")
	ErrDuplicateRequest = errors.New("access: request id already used")
	ErrDurationTooLong  = errors.New("access: duration exceeds the maximum")
	ErrUnknownRequest   = errors.New("access: unknown request")
	ErrNotApprover      = errors.New("access: not a listed approver")
	ErrSelfApproval     = errors.New("access: requester cannot approve own request")
	ErrNotPending       = errors.New("access: request is not pending")
	ErrNotActive        = errors.New("access: grant is not active")
	ErrTampered         = errors.New("access: audit log tampered")
)

// Status is the state of a request.
type Status string

// Request states.
const (
	Pending Status = "pending" // waiting for approval
	Active  Status = "active"  // approved, before the deadline
	Lapsed  Status = "lapsed"  // nobody approved within the pending timeout
	Expired Status = "expired" // the grant reached its deadline
	Revoked Status = "revoked" // ended before the deadline
)

// Audit events.
const (
	EventRequested      = "requested"
	EventApproved       = "approved"
	EventApprovalDenied = "approval_denied"
	EventLapsed         = "lapsed"
	EventExpired        = "expired"
	EventRevoked        = "revoked"
)

// Request asks for Role for Duration.
type Request struct {
	ID        string
	Requester string
	Role      string
	Reason    string
	Duration  time.Duration
}

// Config sets the rules. Zero durations take the defaults; Now defaults to
// time.Now and is the injectable clock.
type Config struct {
	Approvers      []string
	MaxDuration    time.Duration
	PendingTimeout time.Duration
	Now            func() time.Time
}

type record struct {
	req       Request
	status    Status
	approver  string
	submitted time.Time
	deadline  time.Time // set on approval
}

// Broker holds requests and grants. It is safe for concurrent use.
type Broker struct {
	mu        sync.Mutex
	approvers map[string]bool
	maxDur    time.Duration
	pending   time.Duration
	now       func() time.Time
	requests  map[string]*record
	order     []string // request ids, oldest first
	log       auditLog
}

// New returns a broker. At least one approver is required.
func New(cfg Config) (*Broker, error) {
	if len(cfg.Approvers) == 0 {
		return nil, fmt.Errorf("%w: no approvers", ErrInvalidRequest)
	}
	b := &Broker{
		approvers: make(map[string]bool, len(cfg.Approvers)),
		maxDur:    cfg.MaxDuration,
		pending:   cfg.PendingTimeout,
		now:       cfg.Now,
		requests:  map[string]*record{},
	}
	for _, a := range cfg.Approvers {
		if a != "" {
			b.approvers[a] = true
		}
	}
	if b.maxDur <= 0 {
		b.maxDur = DefaultMaxDuration
	}
	if b.pending <= 0 {
		b.pending = DefaultPendingTimeout
	}
	if b.now == nil {
		b.now = time.Now
	}
	return b, nil
}

// Submit records a pending request. Durations above the maximum are rejected,
// not shortened: the requester should know what they get.
func (b *Broker) Submit(r Request) error {
	if r.ID == "" || r.Requester == "" || r.Role == "" || r.Reason == "" || r.Duration <= 0 {
		return ErrInvalidRequest
	}
	if r.Duration > b.maxDur {
		return fmt.Errorf("%w: %s > %s", ErrDurationTooLong, r.Duration, b.maxDur)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.requests[r.ID]; ok {
		return ErrDuplicateRequest
	}
	now := b.now()
	b.requests[r.ID] = &record{req: r, status: Pending, submitted: now}
	b.order = append(b.order, r.ID)
	b.log.append(now, EventRequested, r, r.Requester,
		fmt.Sprintf("duration=%s reason=%q", r.Duration, r.Reason))
	return nil
}

// Approve grants the request until now plus its duration. Refused approvals
// are logged too.
func (b *Broker) Approve(id, approver string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.sweep(now)
	rec, ok := b.requests[id]
	if !ok {
		return ErrUnknownRequest
	}
	var err error
	switch {
	case !b.approvers[approver]:
		err = ErrNotApprover
	case approver == rec.req.Requester:
		err = ErrSelfApproval
	case rec.status != Pending:
		err = fmt.Errorf("%w: %s", ErrNotPending, rec.status)
	}
	if err != nil {
		b.log.append(now, EventApprovalDenied, rec.req, approver, err.Error())
		return err
	}
	rec.status = Active
	rec.approver = approver
	rec.deadline = now.Add(rec.req.Duration)
	b.log.append(now, EventApproved, rec.req, approver,
		"deadline="+rec.deadline.UTC().Format(time.RFC3339Nano))
	return nil
}

// Revoke ends an active grant before its deadline. The requester or any
// approver may revoke.
func (b *Broker) Revoke(id, by string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.sweep(now)
	rec, ok := b.requests[id]
	if !ok {
		return ErrUnknownRequest
	}
	if by != rec.req.Requester && !b.approvers[by] {
		return ErrNotApprover
	}
	if rec.status != Active {
		return fmt.Errorf("%w: %s", ErrNotActive, rec.status)
	}
	rec.status = Revoked
	b.log.append(now, EventRevoked, rec.req, by, "")
	return nil
}

// Sweep moves overdue requests to lapsed and overdue grants to expired, as
// the executor's schedule does. Other calls sweep first, too.
func (b *Broker) Sweep() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweep(b.now())
}

// sweep visits requests oldest first so the audit log is deterministic.
func (b *Broker) sweep(now time.Time) {
	for _, id := range b.order {
		rec := b.requests[id]
		switch {
		case rec.status == Pending && !now.Before(rec.submitted.Add(b.pending)):
			rec.status = Lapsed
			b.log.append(now, EventLapsed, rec.req, "system", "pending timeout="+b.pending.String())
		case rec.status == Active && !now.Before(rec.deadline):
			rec.status = Expired
			b.log.append(now, EventExpired, rec.req, "system",
				"deadline="+rec.deadline.UTC().Format(time.RFC3339Nano))
		}
	}
}

// IsActive reports whether requester holds role at now. It depends on the
// deadline alone, so a missed sweep never extends a grant.
func (b *Broker) IsActive(requester, role string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, rec := range b.requests {
		if rec.req.Requester == requester && rec.req.Role == role &&
			rec.status == Active && now.Before(rec.deadline) {
			return true
		}
	}
	return false
}

// Status returns the state of a request after sweeping.
func (b *Broker) Status(id string) (Status, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweep(b.now())
	rec, ok := b.requests[id]
	if !ok {
		return "", ErrUnknownRequest
	}
	return rec.status, nil
}

// Audit returns a copy of the audit log.
func (b *Broker) Audit() []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.log.entries()
}

// Verify checks the broker's own audit log.
func (b *Broker) Verify() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Verify(b.log.list)
}

// Entry is one audit record. Hash is the SHA-256 of the other fields,
// including Prev, the hash of the entry before.
type Entry struct {
	Seq       int       `json:"seq"`
	Time      time.Time `json:"time"`
	Event     string    `json:"event"`
	RequestID string    `json:"request_id"`
	Requester string    `json:"requester"`
	Role      string    `json:"role"`
	Actor     string    `json:"actor"`
	Detail    string    `json:"detail,omitempty"`
	Prev      string    `json:"prev"`
	Hash      string    `json:"hash"`
}

// Genesis is the Prev of the first entry.
const Genesis = "0000000000000000000000000000000000000000000000000000000000000000"

func (e Entry) sum() string {
	e.Hash = ""
	e.Time = e.Time.UTC()
	raw, _ := json.Marshal(e) // fixed field order; cannot fail for these types
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

// Verify walks the chain and reports the first broken link. An edited,
// inserted, removed or reordered entry breaks it. Dropping entries from the
// end does not; compare the last hash with a copy kept elsewhere (the Object
// Lock bucket) for that.
func Verify(entries []Entry) error {
	prev := Genesis
	for i, e := range entries {
		if e.Seq != i {
			return fmt.Errorf("%w: entry %d has sequence %d", ErrTampered, i, e.Seq)
		}
		if e.Prev != prev {
			return fmt.Errorf("%w: entry %d does not follow entry %d", ErrTampered, i, i-1)
		}
		if e.sum() != e.Hash {
			return fmt.Errorf("%w: entry %d was changed", ErrTampered, i)
		}
		prev = e.Hash
	}
	return nil
}

// auditLog is an append-only, hash-chained list of entries.
type auditLog struct {
	list []Entry
}

func (l *auditLog) append(t time.Time, event string, r Request, actor, detail string) {
	prev := Genesis
	if n := len(l.list); n > 0 {
		prev = l.list[n-1].Hash
	}
	e := Entry{
		Seq:       len(l.list),
		Time:      t.UTC(),
		Event:     event,
		RequestID: r.ID,
		Requester: r.Requester,
		Role:      r.Role,
		Actor:     actor,
		Detail:    detail,
		Prev:      prev,
	}
	e.Hash = e.sum()
	l.list = append(l.list, e)
}

func (l *auditLog) entries() []Entry {
	return append([]Entry(nil), l.list...)
}
