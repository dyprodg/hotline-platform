package telco

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

func testEngine(t *testing.T, j *Journal) *Engine {
	t.Helper()
	e, err := New(Options{Clock: NewStepClock(SeedTime, time.Second), Tokens: NewSequentialTokens("T"), Journal: j})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

var (
	voice = Caller{Agent: AgentAIL1, Via: ViaMCP}
	desk  = Caller{Agent: AgentL1, Via: ViaREST, User: "admin"}
)

func verify(t *testing.T, e *Engine, c Caller, id string) string {
	t.Helper()
	cu := Seed().customer(id)
	res, err := e.Verify(c, id, cu.PostalCode, cu.BirthDate)
	if err != nil || res.Outcome != api.OutcomeOK || res.VerificationID == "" {
		t.Fatalf("verify %s: %+v %v", id, res, err)
	}
	return res.VerificationID
}

func TestVoiceAgentNeedsVerification(t *testing.T) {
	e := testEngine(t, nil)
	if _, err := e.Overview(voice, "C-1007", ""); CodeOf(err) != api.ErrVerificationRequired {
		t.Fatalf("overview without verification: %v", err)
	}
	if _, err := e.Overview(desk, "C-1007", ""); err != nil {
		t.Fatalf("a human agent on the desk checks the caller: %v", err)
	}
	ver := verify(t, e, voice, "C-1007")
	if _, err := e.Overview(voice, "C-1007", ver); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Overview(voice, "C-1001", ver); CodeOf(err) != api.ErrVerificationRequired {
		t.Error("a verification is bound to its customer")
	}
	if _, err := e.Overview(Caller{Agent: AgentAIL2, Via: ViaMCP}, "C-1007", ver); CodeOf(err) != api.ErrVerificationRequired {
		t.Error("a verification is bound to its agent")
	}
	for range 3 {
		res, err := e.Verify(voice, "C-1003", "0000", "1900-01-01")
		if err != nil || res.Outcome != api.OutcomeVerificationRequired {
			t.Fatalf("wrong details: %+v %v", res, err)
		}
	}
	cu := Seed().customer("C-1003")
	if res, _ := e.Verify(voice, "C-1003", cu.PostalCode, cu.BirthDate); res.Outcome != api.OutcomeDenied {
		t.Errorf("after three misses the customer is locked: %+v", res)
	}
}

func TestVerificationExpires(t *testing.T) {
	clock := NewStepClock(SeedTime, 0)
	e, _ := New(Options{Clock: clock, Tokens: NewSequentialTokens("T")})
	ver := verify(t, e, voice, "C-1007")
	clock.mu.Lock()
	clock.t = clock.t.Add(VerificationTTL + time.Second)
	clock.mu.Unlock()
	if _, err := e.Overview(voice, "C-1007", ver); CodeOf(err) != api.ErrVerificationRequired {
		t.Fatalf("expired verification accepted: %v", err)
	}
}

func TestRemoteActionsResolveMatchingFaults(t *testing.T) {
	e := testEngine(t, nil)
	for _, tc := range []struct {
		customer, kind, action, fault string
		fixes                         bool
	}{
		{"C-1002", "router", api.ActionOptimizeWiFi, FaultWiFiChannelCongestion, true},
		{"C-1004", "tv_box", api.ActionResetTVBox, FaultTVBoxStreamStall, true},
		{"C-1006", "router", api.ActionRebootRouter, FaultProvisioningMismatch, true},
		{"C-1007", "router", api.ActionRebootRouter, FaultOpticalLowRX, false},
	} {
		ver := verify(t, e, voice, tc.customer)
		var dev string
		for _, d := range Seed().customer(tc.customer).Devices {
			if d.Kind == tc.kind {
				dev = d.ID
				break
			}
		}
		before, err := e.Diagnostics(voice, tc.customer, dev, ver)
		if err != nil || before.Fault != tc.fault {
			t.Fatalf("%s diagnostics: %+v %v", tc.customer, before, err)
		}
		res, err := e.RemoteAction(voice, tc.customer, dev, api.RemoteActionRequest{Action: tc.action, VerificationID: ver})
		if err != nil || res.Outcome != api.OutcomeOK {
			t.Fatalf("%s %s: %+v %v", tc.customer, tc.action, res, err)
		}
		after, _ := e.Diagnostics(voice, tc.customer, dev, ver)
		if fixed := after.Fault == ""; fixed != tc.fixes {
			t.Errorf("%s %s: fault after = %q (%s)", tc.customer, tc.action, after.Fault, res.Message)
		}
	}
	ver := verify(t, e, voice, "C-1004")
	if _, err := e.RemoteAction(voice, "C-1004", "D-3001", api.RemoteActionRequest{Action: api.ActionResetTVBox, VerificationID: ver}); CodeOf(err) != api.ErrNotFound {
		t.Errorf("another customer's device: %v", err)
	}
	res, _ := e.RemoteAction(voice, "C-1004", Seed().customer("C-1004").Devices[1].ID, api.RemoteActionRequest{Action: api.ActionResetTVBox})
	if res.Outcome != api.OutcomeVerificationRequired {
		t.Errorf("unverified action: %+v", res)
	}
}

func TestDraftConfirmAndEscalate(t *testing.T) {
	e := testEngine(t, nil)
	ver := verify(t, e, voice, "C-1001")
	draft, err := e.RequestChange(voice, api.ChangeRequest{CustomerID: "C-1001", Kind: api.ChangeCredit, AmountRappen: 2350,
		Reason: "Roaming billed in error", VerificationID: ver}, false)
	if err != nil || draft.Outcome != api.OutcomeDraft || draft.ID != "CHG-000123" || draft.ExpiresAt == "" {
		t.Fatalf("draft: %+v %v", draft, err)
	}
	if _, err := e.Confirm(Caller{Agent: AgentAIL2, Via: ViaMCP}, draft.ID); CodeOf(err) != api.ErrForbidden {
		t.Errorf("confirm by another agent: %v", err)
	}
	rcpt, err := e.Confirm(voice, draft.ID)
	if err != nil || rcpt.ID != "CNF-000123" || rcpt.AuditSeq == 0 || len(rcpt.AuditHash) != 64 {
		t.Fatalf("receipt: %+v %v", rcpt, err)
	}
	if _, err := e.Confirm(voice, draft.ID); CodeOf(err) != api.ErrConflict {
		t.Errorf("confirming twice: %v", err)
	}
	inv, _ := e.Invoices(desk, "C-1001", "", 10)
	if inv[1].Status != "open" || inv[1].Period != "2026-11" {
		t.Errorf("disputed invoice after credit: %+v", inv[1])
	}

	esc, err := e.RequestChange(voice, api.ChangeRequest{CustomerID: "C-1001", Kind: api.ChangeCredit, AmountRappen: 12000,
		Reason: "Outage", VerificationID: ver}, false)
	if err != nil || esc.Outcome != api.OutcomeEscalated || esc.CaseID != "L2-0004" {
		t.Fatalf("escalation: %+v %v", esc, err)
	}
	cs, err := e.Case("L2-0004")
	if err != nil || cs.RequestedBy != AgentAIL1 || cs.Status != api.CaseStatusPendingL2 {
		t.Fatalf("case: %+v %v", cs, err)
	}
	res, _ := e.Decide(Caller{Agent: AgentAIL2, Via: ViaMCP}, "L2-0004", api.DecisionRequest{Decision: api.DecisionApprove})
	if res.Outcome != api.OutcomeDenied || res.Case.Status != api.CaseStatusPendingL2 {
		t.Errorf("level-2 AI above CHF 100: %+v", res)
	}
	res, err = e.Decide(Caller{Agent: AgentL2, Via: ViaREST}, "L2-0004", api.DecisionRequest{Decision: api.DecisionApprove, Reason: "ok"})
	if err != nil || res.Outcome != api.OutcomeApproved || res.Case.Status != api.CaseStatusApproved || res.Case.DecidedBy != AgentL2 {
		t.Fatalf("human approval: %+v %v", res, err)
	}
	if _, err := e.Decide(Caller{Agent: AgentSupervisor, Via: ViaREST}, "L2-0004", api.DecisionRequest{Decision: api.DecisionReject}); CodeOf(err) != api.ErrConflict {
		t.Errorf("deciding twice: %v", err)
	}
}

func TestSIMSwapNeedsAHuman(t *testing.T) {
	e := testEngine(t, nil)
	ver := verify(t, e, voice, "C-1017")
	d, _ := e.RequestChange(voice, api.ChangeRequest{CustomerID: "C-1017", Kind: api.ChangeSIMSwap, Reason: "lost", VerificationID: ver}, false)
	if d.Outcome != api.OutcomeEscalated {
		t.Fatalf("sim swap: %+v", d)
	}
	res, _ := e.Decide(Caller{Agent: AgentAIL2, Via: ViaMCP}, d.CaseID, api.DecisionRequest{Decision: api.DecisionApprove})
	if res.Outcome != api.OutcomeDenied || res.Code != api.ErrFourEyes {
		t.Fatalf("ai approval: %+v", res)
	}
	res, _ = e.Decide(Caller{Agent: AgentL2, Via: ViaREST}, d.CaseID, api.DecisionRequest{Decision: api.DecisionApprove})
	if res.Outcome != api.OutcomeApproved {
		t.Fatalf("human approval: %+v", res)
	}
	ov, _ := e.Overview(desk, "C-1017", "")
	for _, dev := range ov.Devices {
		if dev.Kind == "sim" && (dev.Status != "online" || dev.Model != "eSIM 5G") {
			t.Errorf("sim after swap: %+v", dev)
		}
	}
}

// state = fold(seed, journal): a new engine on the same file rebuilds the
// same state and head.
func TestReplayRebuildsTheSameState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	j, _, err := OpenJournal(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	e := testEngine(t, j)
	ver := verify(t, e, voice, "C-1008")
	d, _ := e.RequestChange(voice, api.ChangeRequest{CustomerID: "C-1008", Kind: api.ChangeAddOption, Target: ProductTVBasic, VerificationID: ver}, false)
	if _, err := e.Confirm(voice, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RemoteAction(desk, "C-1002", Seed().customer("C-1002").Devices[0].ID, api.RemoteActionRequest{Action: api.ActionOptimizeWiFi}); err != nil {
		t.Fatal(err)
	}
	credit := int64(4000)
	if _, _, err := e.PatchPolicy(Caller{Agent: AgentSupervisor, Via: ViaREST}, AgentAIL1, api.AgentPolicyPatch{MaxCreditRappen: &credit}); err != nil {
		t.Fatal(err)
	}
	want, wantSeq := e.Fingerprint(), func() int64 { s, _ := e.Head(); return s }()
	_ = j.Close()

	j2, rec, err := OpenJournal(path, 0)
	if err != nil || !rec.Verify.OK {
		t.Fatalf("reopen: %+v %v", rec, err)
	}
	defer func() { _ = j2.Close() }()
	e2 := testEngine(t, j2)
	if got := e2.Fingerprint(); got != want {
		t.Error("replayed state differs")
	}
	if s, _ := e2.Head(); s != wantSeq || e2.Broken() != "" {
		t.Errorf("head %d broken %q", s, e2.Broken())
	}
	ov, _ := e2.Overview(desk, "C-1008", "")
	if ov.Bundle == nil || ov.Bundle.Name != "Kombi Trio" {
		t.Errorf("bundle after replay: %+v", ov.Bundle)
	}
}

func TestResetKeepsTheChainAndCloneIsIndependent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	j, _, _ := OpenJournal(path, 0)
	defer func() { _ = j.Close() }()
	e := testEngine(t, j)
	verify(t, e, voice, "C-1007")
	clone := e.Clone(Options{})
	verify(t, clone, voice, "C-1001")
	if s, _ := e.Head(); s != 1 {
		t.Errorf("the clone wrote to the original: head %d", s)
	}
	if _, err := e.Reset(desk); CodeOf(err) != api.ErrForbidden {
		t.Errorf("reset by level 1: %v", err)
	}
	_, head := e.Head()
	en, err := e.Reset(Caller{Agent: AgentSupervisor, Via: ViaREST})
	if err != nil || en.Prev != head || en.Seq != 2 {
		t.Fatalf("reset entry %+v %v", en, err)
	}
	if e.Fingerprint() != testEngine(t, nil).Fingerprint() {
		t.Error("reset did not restore the seed")
	}
	if res := e.VerifyAudit(); !res.OK || res.Entries != 1 {
		t.Errorf("verify after reset: %+v", res)
	}
}

func TestEngineIsSafeForConcurrentUse(t *testing.T) {
	e := testEngine(t, nil)
	events, cancel := e.Hub().Subscribe(1024)
	defer cancel()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			c := Caller{Agent: AgentL1, Via: ViaREST}
			for range 20 {
				_, _ = e.Overview(c, "C-1002", "")
				_, _ = e.Diagnostics(c, "C-1002", Seed().customer("C-1002").Devices[0].ID, "")
				_, _ = e.RequestChange(c, api.ChangeRequest{CustomerID: "C-1005", Kind: api.ChangeCredit, AmountRappen: int64(100 + i)}, false)
				_ = e.Cases("", "", 50)
				_ = e.Audit(0, 10)
			}
		})
	}
	wg.Wait()
	if res := e.VerifyAudit(); !res.OK || res.Entries != 8*20*2 {
		t.Errorf("audit after concurrent writes: %+v", res)
	}
	if len(events) == 0 {
		t.Error("no events published")
	}
}
