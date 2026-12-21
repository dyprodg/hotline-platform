package access

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

// clock is a fake clock moved by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newBroker(t *testing.T) (*Broker, *clock) {
	t.Helper()
	c := &clock{now: t0}
	b, err := New(Config{Approvers: []string{"alice", "bob"}, Now: c.Now})
	if err != nil {
		t.Fatal(err)
	}
	return b, c
}

func request(id, requester string, d time.Duration) Request {
	return Request{ID: id, Requester: requester, Role: "operator", Reason: "replay dead letters", Duration: d}
}

func eventNames(l []Entry) []string {
	var out []string
	for _, e := range l {
		out = append(out, e.Event)
	}
	return out
}

func wantEvents(t *testing.T, b *Broker, want ...string) {
	t.Helper()
	got := eventNames(b.Audit())
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("audit events = %v, want %v", got, want)
	}
}

func wantStatus(t *testing.T, b *Broker, id string, want Status) {
	t.Helper()
	got, err := b.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("status = %s, want %s", got, want)
	}
}

func TestRequestApproveExpire(t *testing.T) {
	b, c := newBroker(t)
	if err := b.Submit(request("r1", "carol", 45*time.Minute)); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, b, "r1", Pending)
	if b.IsActive("carol", "operator", c.Now()) {
		t.Fatal("pending request must not grant access")
	}

	c.Advance(5 * time.Minute)
	if err := b.Approve("r1", "alice"); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, b, "r1", Active)
	if !b.IsActive("carol", "operator", c.Now()) {
		t.Fatal("approved request must grant access")
	}
	if b.IsActive("carol", "admin", c.Now()) || b.IsActive("dave", "operator", c.Now()) {
		t.Fatal("grant must cover only the requester and the role")
	}

	deadline := t0.Add(5*time.Minute + 45*time.Minute)
	if !b.IsActive("carol", "operator", deadline.Add(-time.Nanosecond)) {
		t.Fatal("grant must hold until the deadline")
	}
	if b.IsActive("carol", "operator", deadline) {
		t.Fatal("grant must end at the deadline, even before a sweep")
	}

	c.Advance(45 * time.Minute)
	b.Sweep()
	wantStatus(t, b, "r1", Expired)
	wantEvents(t, b, EventRequested, EventApproved, EventExpired)

	log := b.Audit()
	if log[1].Actor != "alice" || log[2].Actor != "system" || !log[2].Time.Equal(deadline) {
		t.Fatalf("unexpected audit entries: %+v", log)
	}
	if err := b.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestSelfApprovalRejected(t *testing.T) {
	b, c := newBroker(t)
	if err := b.Submit(request("r1", "alice", time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := b.Approve("r1", "alice"); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("err = %v, want ErrSelfApproval", err)
	}
	if b.IsActive("alice", "operator", c.Now()) {
		t.Fatal("self-approval must not grant access")
	}
	wantStatus(t, b, "r1", Pending)
	wantEvents(t, b, EventRequested, EventApprovalDenied)
	if err := b.Approve("r1", "bob"); err != nil {
		t.Fatalf("another approver must still be able to approve: %v", err)
	}
}

func TestNonApproverRejected(t *testing.T) {
	b, _ := newBroker(t)
	if err := b.Submit(request("r1", "carol", time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := b.Approve("r1", "mallory"); !errors.Is(err, ErrNotApprover) {
		t.Fatalf("err = %v, want ErrNotApprover", err)
	}
	if err := b.Approve("r1", ""); !errors.Is(err, ErrNotApprover) {
		t.Fatalf("err = %v, want ErrNotApprover", err)
	}
	wantStatus(t, b, "r1", Pending)
}

func TestDuplicateApprovalRejected(t *testing.T) {
	b, _ := newBroker(t)
	if err := b.Submit(request("r1", "carol", time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := b.Approve("r1", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := b.Approve("r1", "bob"); !errors.Is(err, ErrNotPending) {
		t.Fatalf("err = %v, want ErrNotPending", err)
	}
	wantEvents(t, b, EventRequested, EventApproved, EventApprovalDenied)
}

func TestDurationCapped(t *testing.T) {
	b, _ := newBroker(t)
	if err := b.Submit(request("r1", "carol", time.Hour+time.Second)); !errors.Is(err, ErrDurationTooLong) {
		t.Fatalf("err = %v, want ErrDurationTooLong", err)
	}
	if err := b.Submit(request("r2", "carol", time.Hour)); err != nil {
		t.Fatalf("one hour is allowed: %v", err)
	}

	c := &clock{now: t0}
	short, err := New(Config{Approvers: []string{"alice"}, MaxDuration: 15 * time.Minute, Now: c.Now})
	if err != nil {
		t.Fatal(err)
	}
	if err := short.Submit(request("r3", "carol", 30*time.Minute)); !errors.Is(err, ErrDurationTooLong) {
		t.Fatalf("err = %v, want ErrDurationTooLong", err)
	}
}

func TestInvalidRequests(t *testing.T) {
	b, _ := newBroker(t)
	for name, r := range map[string]Request{
		"empty":             {},
		"no reason":         {ID: "r1", Requester: "carol", Role: "operator", Duration: time.Hour},
		"no duration":       {ID: "r1", Requester: "carol", Role: "operator", Reason: "x"},
		"negative duration": {ID: "r1", Requester: "carol", Role: "operator", Reason: "x", Duration: -1},
	} {
		if err := b.Submit(r); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%s: err = %v, want ErrInvalidRequest", name, err)
		}
	}
	if err := b.Submit(request("r1", "carol", time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := b.Submit(request("r1", "dave", time.Hour)); !errors.Is(err, ErrDuplicateRequest) {
		t.Fatalf("err = %v, want ErrDuplicateRequest", err)
	}
	if err := b.Approve("nope", "alice"); !errors.Is(err, ErrUnknownRequest) {
		t.Fatalf("err = %v, want ErrUnknownRequest", err)
	}
	if _, err := New(Config{}); err == nil {
		t.Fatal("a broker without approvers must be refused")
	}
}

func TestPendingTimeout(t *testing.T) {
	b, c := newBroker(t)
	if err := b.Submit(request("r1", "carol", time.Hour)); err != nil {
		t.Fatal(err)
	}
	c.Advance(DefaultPendingTimeout)
	if err := b.Approve("r1", "alice"); !errors.Is(err, ErrNotPending) {
		t.Fatalf("err = %v, want ErrNotPending", err)
	}
	if b.IsActive("carol", "operator", c.Now()) {
		t.Fatal("a lapsed request must not grant access")
	}
	wantStatus(t, b, "r1", Lapsed)
	wantEvents(t, b, EventRequested, EventLapsed, EventApprovalDenied)
}

func TestApprovalJustBeforeTimeout(t *testing.T) {
	b, c := newBroker(t)
	if err := b.Submit(request("r1", "carol", time.Hour)); err != nil {
		t.Fatal(err)
	}
	c.Advance(DefaultPendingTimeout - time.Second)
	if err := b.Approve("r1", "bob"); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, b, "r1", Active)
}

func TestEarlyRevoke(t *testing.T) {
	b, c := newBroker(t)
	if err := b.Submit(request("r1", "carol", time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := b.Approve("r1", "alice"); err != nil {
		t.Fatal(err)
	}
	c.Advance(10 * time.Minute)
	if err := b.Revoke("r1", "mallory"); !errors.Is(err, ErrNotApprover) {
		t.Fatalf("err = %v, want ErrNotApprover", err)
	}
	if err := b.Revoke("r1", "carol"); err != nil {
		t.Fatal(err)
	}
	if b.IsActive("carol", "operator", c.Now()) {
		t.Fatal("a revoked grant must not grant access")
	}
	if err := b.Revoke("r1", "bob"); !errors.Is(err, ErrNotActive) {
		t.Fatalf("err = %v, want ErrNotActive", err)
	}
	c.Advance(time.Hour)
	b.Sweep()
	wantStatus(t, b, "r1", Revoked)
	wantEvents(t, b, EventRequested, EventApproved, EventRevoked)
}

func TestAuditTamperDetected(t *testing.T) {
	b, c := newBroker(t)
	if err := b.Submit(request("r1", "carol", time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := b.Approve("r1", "alice"); err != nil {
		t.Fatal(err)
	}
	c.Advance(time.Hour)
	b.Sweep()
	clean := b.Audit()
	if err := Verify(clean); err != nil {
		t.Fatal(err)
	}
	if clean[0].Prev != Genesis || clean[1].Prev != clean[0].Hash {
		t.Fatal("entries must chain on the previous hash")
	}

	cases := map[string]func([]Entry) []Entry{
		"edit approver": func(l []Entry) []Entry { l[1].Actor = "mallory"; return l },
		"edit time":     func(l []Entry) []Entry { l[2].Time = l[2].Time.Add(time.Hour); return l },
		"rehash entry": func(l []Entry) []Entry {
			l[1].Actor = "mallory"
			l[1].Hash = l[1].sum()
			return l
		},
		"drop entry": func(l []Entry) []Entry { return append(l[:1], l[2:]...) },
		"swap entries": func(l []Entry) []Entry {
			l[1], l[2] = l[2], l[1]
			return l
		},
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			l := tamper(append([]Entry(nil), clean...))
			if err := Verify(l); !errors.Is(err, ErrTampered) {
				t.Fatalf("Verify = %v, want ErrTampered", err)
			}
		})
	}

	// Audit hands out a copy; the broker's own log stays intact.
	clean[0].Actor = "mallory"
	if err := b.Verify(); err != nil {
		t.Fatal(err)
	}
	b.log.list[0].Detail = "edited in place"
	if err := b.Verify(); !errors.Is(err, ErrTampered) {
		t.Fatalf("Verify = %v, want ErrTampered", err)
	}
}

func TestDeterministic(t *testing.T) {
	run := func() []Entry {
		b, c := newBroker(t)
		for i, who := range []string{"carol", "dave", "erin"} {
			if err := b.Submit(request(fmt.Sprintf("r%d", i), who, 20*time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
		c.Advance(time.Minute)
		_ = b.Approve("r0", "alice")
		_ = b.Approve("r2", "bob")
		c.Advance(time.Hour)
		b.Sweep()
		return b.Audit()
	}
	a, b := run(), run()
	if len(a) != len(b) || a[len(a)-1].Hash != b[len(b)-1].Hash {
		t.Fatal("same inputs and clock must give the same audit log")
	}
	if fmt.Sprint(eventNames(a)) != fmt.Sprint([]string{
		EventRequested, EventRequested, EventRequested,
		EventApproved, EventApproved,
		EventExpired, EventLapsed, EventExpired,
	}) {
		t.Fatalf("unexpected order: %v", eventNames(a))
	}
}

func TestConcurrentUse(t *testing.T) {
	b, c := newBroker(t)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("r%d", i)
			if err := b.Submit(request(id, fmt.Sprintf("user%d", i), time.Hour)); err != nil {
				t.Error(err)
				return
			}
			if err := b.Approve(id, "alice"); err != nil {
				t.Error(err)
			}
			b.IsActive(fmt.Sprintf("user%d", i), "operator", c.Now())
		}()
	}
	wg.Wait()
	if err := b.Verify(); err != nil {
		t.Fatal(err)
	}
	if n := len(b.Audit()); n != 40 {
		t.Fatalf("audit entries = %d, want 40", n)
	}
}
