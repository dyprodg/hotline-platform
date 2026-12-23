// Package telco is the CRM domain of the fictional Swiss telco HelvetiaTel
// AG (docs/adr/0008-telco-crm-mcp.md): an editable catalog with Kombi
// pricing, a deterministic seed of synthetic customers, CPE diagnostics and
// remote actions, the RBAC policy with its decision trace, the level-2
// queue, dashboard accounts, onboarding and master data, the contract
// lifecycle from notice to final invoice, billing with dunning, and a
// hash-chained journal the state is folded from.
//
// The Engine is the transactional store. Every change goes the same way:
// lock, validate against the current state, evaluate the policy, append one
// journal line (fsynced), apply that line to the state, publish an event.
// Replaying the journal on start applies the same lines with the same code,
// so state = fold(seed, journal).
package telco

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Channels a caller comes through.
const (
	ViaREST    = "rest"
	ViaMCP     = "mcp"
	ViaCallLab = "calllab"
)

// Lifetimes.
const (
	VerificationTTL      = 15 * time.Minute
	DraftTTL             = 15 * time.Minute
	verifyLockout        = 15 * time.Minute
	maxVerifyFailures    = 3
	DefaultMaxEntries    = 50000
	maxCreditRequest     = 1000000 // CHF 10'000: anything above is a typo
	overviewInvoiceLimit = 6
)

// Caller is who acts: an agent profile (the persona), the channel, and for
// the audit the dashboard user or the voice conversation.
type Caller struct {
	Agent        string
	Via          string
	User         string
	Conversation string
}

// Observer receives metric updates. All methods are called with the engine
// lock held and must not call back.
type Observer interface {
	Appended()
	Change(kind api.ChangeKind, outcome api.Outcome)
	CasesPending(n int)
	ChainValid(ok bool)
}

type nopObserver struct{}

func (nopObserver) Appended()                          {}
func (nopObserver) Change(api.ChangeKind, api.Outcome) {}
func (nopObserver) CasesPending(int)                   {}
func (nopObserver) ChainValid(bool)                    {}

// Options configure an engine. Zero values give a wall clock, random
// tokens, an in-memory journal and a private hub.
type Options struct {
	Clock    Clock
	Tokens   Tokens
	Journal  *Journal
	Hub      *Hub
	Observer Observer
}

// Engine is the thread-safe CRM store.
type Engine struct {
	mu     sync.Mutex
	st     *State
	clock  Clock
	tokens Tokens
	j      *Journal
	hub    *Hub
	obs    Observer
	broken string // why writes are refused, empty when healthy
	// out is what the last applied journal line terminated: contracts,
	// devices and final invoices. Lock held.
	out lifecycleOut
}

// New folds the journal onto the seed. A journal whose chain does not
// verify leaves the engine readable but refuses writes until a demo reset.
func New(o Options) (*Engine, error) {
	e := &Engine{st: Seed(), clock: o.Clock, tokens: o.Tokens, j: o.Journal, hub: o.Hub, obs: o.Observer}
	if e.clock == nil {
		e.clock = SystemClock{}
	}
	if e.tokens == nil {
		e.tokens = RandomTokens{}
	}
	if e.j == nil {
		e.j = NewMemoryJournal(DefaultMaxEntries)
	}
	if e.hub == nil {
		e.hub = NewHub()
	}
	if e.obs == nil {
		e.obs = nopObserver{}
	}
	for _, en := range e.j.All() {
		if err := e.apply(en); err != nil {
			e.broken = fmt.Sprintf("replay failed at seq %d", en.Seq)
			break
		}
	}
	if res := e.j.Verify(); !res.OK {
		e.broken = fmt.Sprintf("audit chain broken at seq %d", res.FailedAtSeq)
	}
	e.obs.ChainValid(e.broken == "")
	e.obs.CasesPending(e.st.pending())
	return e, nil
}

// Broken says why writes are refused; empty when they are not.
func (e *Engine) Broken() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.broken
}

// Hub returns the event hub.
func (e *Engine) Hub() *Hub { return e.hub }

// Clone returns an independent engine with a copy of the current state, an
// empty in-memory journal and the given options (Call Lab, tests). Changes
// to the clone never reach the original.
func (e *Engine) Clone(o Options) *Engine {
	e.mu.Lock()
	st := e.st.clone()
	e.mu.Unlock()
	c := &Engine{st: st, clock: o.Clock, tokens: o.Tokens, j: NewMemoryJournal(DefaultMaxEntries), hub: o.Hub, obs: o.Observer}
	if c.clock == nil {
		c.clock = e.clock
	}
	if c.tokens == nil {
		c.tokens = RandomTokens{}
	}
	if c.hub == nil {
		c.hub = NewHub()
	}
	if c.obs == nil {
		c.obs = nopObserver{}
	}
	return c
}

// --- payloads: each journal kind carries what apply needs -----------------

type meta struct {
	Via          string `json:"via"`
	User         string `json:"user,omitempty"`
	Conversation string `json:"conversation_id,omitempty"`
}

func metaOf(c Caller) meta {
	return meta{Via: clean(c.Via, 16), User: clean(c.User, 64), Conversation: clean(c.Conversation, 128)}
}

type verifyPayload struct {
	meta
	CustomerID string `json:"customer_id"`
	OK         bool   `json:"ok"`
	Ref        string `json:"ref,omitempty"` // SHA-256 of the verification id, never the id
	ExpiresAt  string `json:"expires_at,omitempty"`
}

type diagPayload struct {
	meta
	CustomerID string `json:"customer_id"`
	DeviceID   string `json:"device_id"`
	Fault      string `json:"fault,omitempty"`
}

type actionPayload struct {
	meta
	CustomerID string   `json:"customer_id"`
	DeviceID   string   `json:"device_id"`
	Action     string   `json:"action"`
	Resolved   []string `json:"resolved"`
}

type changePayload struct {
	meta
	Change *Change              `json:"change"`
	Case   *api.SecondLevelCase `json:"case,omitempty"`
}

type confirmPayload struct {
	meta
	ChangeID  string `json:"change_id"`
	ReceiptID string `json:"receipt_id"`
}

type decidePayload struct {
	meta
	CaseID   string `json:"case_id"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

type policyPayload struct {
	meta
	AgentID string               `json:"agent_id"`
	Patch   api.AgentPolicyPatch `json:"patch"`
}

type resetPayload struct {
	meta
	PreviousHead string `json:"previous_head"`
	// Users carries the accounts over a reset: the demo data starts again,
	// the logins stay.
	Users []*User `json:"users,omitempty"`
}

// clean strips control characters and bounds free text before it is
// stored, logged or shown.
func clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return s
}

func ref(verificationID string) string {
	h := sha256.Sum256([]byte(verificationID))
	return hex.EncodeToString(h[:16])
}

// --- writing --------------------------------------------------------------

var errBroken = errf(api.ErrUnavailable, "the audit chain is broken; writes are refused until a supervisor resets the demo")

// write appends one line and applies it. Lock held.
func (e *Engine) write(c Caller, at time.Time, kind api.EventKind, payload any) (api.AuditEntry, error) {
	if e.broken != "" {
		return api.AuditEntry{}, errBroken
	}
	en, err := e.j.Append(at, c.Agent, kind, payload)
	if err != nil {
		var te *Error
		if errors.As(err, &te) {
			return api.AuditEntry{}, err
		}
		return api.AuditEntry{}, errf(api.ErrUnavailable, "the audit journal cannot be written")
	}
	if err := e.apply(en); err != nil {
		e.broken = fmt.Sprintf("apply failed at seq %d", en.Seq)
		e.obs.ChainValid(false)
		return api.AuditEntry{}, errf(api.ErrInternal, "the change could not be applied")
	}
	e.obs.Appended()
	e.obs.CasesPending(e.st.pending())
	return en, nil
}

func (e *Engine) publish(at time.Time, kind api.EventKind, c Caller, customerID, caseID string, edge api.EdgeID, anomaly bool) {
	sev := api.SeverityNormal
	if anomaly {
		sev = api.SeverityAnomaly
	}
	e.hub.Publish(api.CRMEvent{TS: ts(at), Kind: kind, Actor: c.Agent, CustomerID: customerID, CaseID: caseID, Edge: edge, Severity: sev})
}

// PublishMCPCall puts a tool call of a voice agent on the flow view.
func (e *Engine) PublishMCPCall(c Caller, failed bool) {
	e.publish(e.clock.Now(), api.EventMCPCall, c, "", "", api.EdgeAIL1MCP, failed)
}

// --- replay ---------------------------------------------------------------

// apply changes the state by one journal line. Lock held (or not yet
// shared, during New).
func (e *Engine) apply(en api.AuditEntry) error {
	st := e.st
	e.out = lifecycleOut{}
	switch en.Kind {
	case api.EventIdentityVerified:
		var p verifyPayload
		if err := json.Unmarshal(en.Payload, &p); err != nil {
			return err
		}
		c := st.customer(p.CustomerID)
		if c == nil {
			return fmt.Errorf("unknown customer")
		}
		if p.OK {
			c.FailedVerifications, c.LastFailedAt = 0, ""
			st.Verifications[p.Ref] = &Verification{CustomerID: p.CustomerID, Agent: en.Actor, ExpiresAt: p.ExpiresAt}
		} else {
			c.FailedVerifications++
			c.LastFailedAt = en.TS
		}
		at := parseTS(en.TS)
		for k, v := range st.Verifications {
			if !parseTS(v.ExpiresAt).After(at) {
				delete(st.Verifications, k)
			}
		}
	case api.EventDiagnosticsRun, api.EventCustomerViewed, api.EventQuoteCreated, api.EventMCPCall, api.EventInboxDecision:
		// audited only
	case api.EventRemoteAction:
		var p actionPayload
		if err := json.Unmarshal(en.Payload, &p); err != nil {
			return err
		}
		c := st.customer(p.CustomerID)
		if c == nil || c.device(p.DeviceID) == nil {
			return fmt.Errorf("unknown device")
		}
		d := c.device(p.DeviceID)
		for _, f := range p.Resolved {
			resolve(d, f, en.TS)
		}
		if p.Action == api.ActionRebootRouter && d.Telemetry.LatestFirmware != "" {
			d.Firmware = d.Telemetry.LatestFirmware
		}
		d.LastSeen = en.TS
	case api.EventChangeDrafted, api.EventCaseEscalated:
		var p changePayload
		if err := json.Unmarshal(en.Payload, &p); err != nil || p.Change == nil {
			return fmt.Errorf("bad change payload")
		}
		st.Changes[p.Change.Draft.ID] = p.Change
		st.Counters[counterChange]++
		if p.Case != nil {
			st.Cases = append(st.Cases, p.Case)
			st.Counters[counterCase]++
		}
	case api.EventChangeConfirmed:
		var p confirmPayload
		if err := json.Unmarshal(en.Payload, &p); err != nil {
			return err
		}
		ch := st.Changes[p.ChangeID]
		if ch == nil {
			return fmt.Errorf("unknown change")
		}
		ch.Status, ch.ReceiptID = "confirmed", p.ReceiptID
		st.Counters[counterReceipt]++
		applyEffect(st, ch, en.TS)
	case api.EventCaseDecided:
		var p decidePayload
		if err := json.Unmarshal(en.Payload, &p); err != nil {
			return err
		}
		cs := st.caseByID(p.CaseID)
		if cs == nil {
			return fmt.Errorf("unknown case")
		}
		cs.DecidedBy, cs.DecidedAt, cs.Reason = en.Actor, en.TS, p.Reason
		ch := st.changeOfCase(cs.ID)
		if p.Decision == api.DecisionApprove {
			cs.Status = api.CaseStatusApproved
			if ch != nil {
				ch.Status = "approved"
				applyEffect(st, ch, en.TS)
			}
		} else {
			cs.Status = api.CaseStatusRejected
			if ch != nil {
				ch.Status = "rejected"
			}
		}
	case api.EventPolicyChanged:
		var p policyPayload
		if err := json.Unmarshal(en.Payload, &p); err != nil {
			return err
		}
		a := st.agent(p.AgentID)
		if a == nil {
			return fmt.Errorf("unknown agent")
		}
		if p.Patch.MaxCreditRappen != nil {
			a.Policy.MaxCreditRappen = *p.Patch.MaxCreditRappen
		}
		if p.Patch.MaxDiscountPercent != nil {
			a.Policy.MaxDiscountPercent = *p.Patch.MaxDiscountPercent
		}
		if p.Patch.Suspended != nil {
			a.Suspended = *p.Patch.Suspended
		}
	case api.EventDemoReset:
		var p resetPayload
		if err := json.Unmarshal(en.Payload, &p); err != nil {
			return err
		}
		e.st = Seed()
		if p.Users != nil {
			e.st.Users = p.Users
		}
	default:
		return e.applyV3(en)
	}
	return nil
}

// applyV3 applies the journal kinds of v3: accounts, the catalog, master
// data, the contract lifecycle and billing.
func (e *Engine) applyV3(en api.AuditEntry) error {
	st := e.st
	read := func(v any) error { return json.Unmarshal(en.Payload, v) }
	switch en.Kind {
	case api.EventUserCreated:
		var p userPayload
		if err := read(&p); err != nil || p.User == nil || st.user(p.User.Username) != nil {
			return fmt.Errorf("bad user payload")
		}
		st.Users = append(st.Users, p.User)
	case api.EventUserUpdated:
		var p userPatchPayload
		if err := read(&p); err != nil {
			return err
		}
		u := st.user(p.Username)
		if u == nil {
			return fmt.Errorf("unknown user")
		}
		applyUserPatch(u, p.Patch, en.TS)
	case api.EventUserPasswordReset:
		var p userPasswordPayload
		if err := read(&p); err != nil {
			return err
		}
		u := st.user(p.Username)
		if u == nil {
			return fmt.Errorf("unknown user")
		}
		u.PasswordHash, u.HasPassword, u.UpdatedAt = p.PasswordHash, p.PasswordHash != "", en.TS
	case api.EventUserDeleted:
		var p userDeletePayload
		if err := read(&p); err != nil {
			return err
		}
		i := slices.IndexFunc(st.Users, func(u *User) bool { return u.Username == p.Username })
		if i < 0 {
			return fmt.Errorf("unknown user")
		}
		st.Users = slices.Delete(st.Users, i, i+1)
	case api.EventProductSaved:
		var p productPayload
		if err := read(&p); err != nil || p.Product.Code == "" {
			return fmt.Errorf("bad product payload")
		}
		applyProduct(st, p.Product)
	case api.EventProductArchived:
		var p productArchivePayload
		if err := read(&p); err != nil {
			return err
		}
		i := slices.IndexFunc(st.CatalogProducts, func(q Product) bool { return q.Code == p.Code })
		if i < 0 {
			return fmt.Errorf("unknown product")
		}
		st.CatalogProducts[i].Active = false
	case api.EventBundleSaved:
		var p bundlePayload
		if err := read(&p); err != nil {
			return err
		}
		i := slices.IndexFunc(st.CatalogBundles, func(b Bundle) bool { return b.Code == p.Bundle.Code })
		if i < 0 {
			return fmt.Errorf("unknown bundle")
		}
		st.CatalogBundles[i] = p.Bundle
	case api.EventRetentionSaved:
		var p retentionPayload
		if err := read(&p); err != nil || p.Offer.Code == "" {
			return fmt.Errorf("bad retention payload")
		}
		applyRetentionOffer(st, p)
	case api.EventPriceAnnounced:
		var p announcePayload
		if err := read(&p); err != nil || p.Announcement.ProductCode == "" {
			return fmt.Errorf("bad announcement payload")
		}
		applyAnnouncement(st, p.Announcement)
	case api.EventCustomerCreated:
		var p customerCreatePayload
		if err := read(&p); err != nil || p.CustomerID == "" || st.customer(p.CustomerID) != nil {
			return fmt.Errorf("bad customer payload")
		}
		provisionCustomer(st, p.CustomerID, p.Request, en.TS)
	case api.EventCustomerUpdated:
		var p customerUpdatePayload
		if err := read(&p); err != nil {
			return err
		}
		c := st.customer(p.CustomerID)
		if c == nil {
			return fmt.Errorf("unknown customer")
		}
		applyCustomerPatch(c, p.Patch)
	case api.EventCancellationScheduled:
		var p cancelPayload
		if err := read(&p); err != nil {
			return err
		}
		k := st.contractOf(p.CustomerID, p.ContractID)
		if k == nil {
			return fmt.Errorf("unknown contract")
		}
		applyCancel(k, p, en.TS)
	case api.EventContractRetained:
		var p retainPayload
		if err := read(&p); err != nil {
			return err
		}
		k := st.contractOf(p.CustomerID, p.ContractID)
		if k == nil {
			return fmt.Errorf("unknown contract")
		}
		applyRetain(st.customer(p.CustomerID), k, p)
	case api.EventLifecycleAdvanced:
		var p advancePayload
		if err := read(&p); err != nil || !validDate(time.DateOnly, p.Date) {
			return fmt.Errorf("bad lifecycle payload")
		}
		applyAdvance(st, p, &e.out)
	case api.EventInvoiceCreated:
		var p invoicePayload
		if err := read(&p); err != nil || p.Invoice == nil {
			return fmt.Errorf("bad invoice payload")
		}
		c := st.customer(p.CustomerID)
		if c == nil {
			return fmt.Errorf("unknown customer")
		}
		c.Invoices = slices.Insert(c.Invoices, 0, p.Invoice)
		st.Counters[counterInvoice]++
	case api.EventInvoiceItemAdded:
		var p invoiceItemPayload
		if err := read(&p); err != nil {
			return err
		}
		_, inv := st.invoiceOf(p.CustomerID, p.InvoiceID)
		if inv == nil {
			return fmt.Errorf("unknown invoice")
		}
		inv.LineItems = append(inv.LineItems, p.Item)
		recalcInvoice(inv)
		if inv.AmountRappen == 0 {
			inv.Status = api.InvoiceCredited
		}
	case api.EventInvoicePaid:
		var p paymentPayload
		if err := read(&p); err != nil {
			return err
		}
		c, inv := st.invoiceOf(p.CustomerID, p.InvoiceID)
		if inv == nil {
			return fmt.Errorf("unknown invoice")
		}
		applyPayment(c, inv, p.Method, en.TS)
	case api.EventInvoiceDunning:
		var p dunningPayload
		if err := read(&p); err != nil {
			return err
		}
		c, inv := st.invoiceOf(p.CustomerID, p.InvoiceID)
		if inv == nil {
			return fmt.Errorf("unknown invoice")
		}
		applyDunning(st, c, inv, p.Status, en.TS, &e.out)
	default:
		return fmt.Errorf("unknown journal kind")
	}
	return nil
}

func (s *State) contractOf(customerID, contractID string) *Contract {
	if c := s.customer(customerID); c != nil {
		return c.contract(contractID)
	}
	return nil
}

func (s *State) invoiceOf(customerID, invoiceID string) (*Customer, *api.Invoice) {
	c := s.customer(customerID)
	if c == nil {
		return nil, nil
	}
	return c, c.invoice(invoiceID)
}

func (s *State) changeOfCase(caseID string) *Change {
	for _, ch := range s.Changes {
		if ch.Draft.CaseID == caseID {
			return ch
		}
	}
	return nil
}

// applyEffect carries out a confirmed or approved change.
func applyEffect(st *State, ch *Change, at string) {
	c := st.customer(ch.Draft.CustomerID)
	if c == nil {
		return
	}
	cat := st.catalog()
	req := ch.Request
	switch req.Kind {
	case api.ChangeCredit:
		applyCredit(c, req.AmountRappen, "Credit "+ch.Draft.ID)
	case api.ChangePlan:
		p, _ := cat.Product(req.Target)
		for _, k := range c.Contracts {
			cur, ok := cat.Product(k.Code)
			if k.Status != api.ContractStatusActive || !ok || cur.Kind != p.Kind {
				continue
			}
			k.Code, k.Product, k.MonthlyRappen = p.Code, p.Name, discounted(p.MonthlyRappen, k.RetentionDiscountPercent)
			if p.Kind == KindInternet {
				for _, d := range c.Devices {
					if d.Kind == "router" && d.Telemetry.ContractMbit != mbit(p.Code) {
						d.Telemetry.ContractMbit = mbit(p.Code)
						if !slices.Contains(d.Faults, FaultProvisioningMismatch) {
							d.Faults, d.Status = append(d.Faults, FaultProvisioningMismatch), "degraded"
						}
					}
				}
			}
			break
		}
	case api.ChangeAddOption:
		p, _ := cat.Product(req.Target)
		start := parseTS(at)
		k := &Contract{Contract: api.Contract{
			ID: st.nextContractID(), CustomerID: c.ID, Product: p.Name, Kind: string(p.ContractKind),
			Status: api.ContractStatusActive, StartDate: start.Format(time.DateOnly),
			MinTermEnd:    start.AddDate(0, p.MinTermMonths, -1).Format(time.DateOnly),
			MonthlyRappen: p.MonthlyRappen, Code: p.Code, NoticeDays: p.NoticeDays,
		}}
		c.Contracts = append(c.Contracts, k)
		var dev *Device
		switch p.Kind {
		case KindMobile:
			dev = &Device{Device: api.Device{Kind: "sim", Model: "eSIM 5G", Firmware: "ICCID …" + strings.TrimPrefix(c.ID, "C-") + "9"},
				Telemetry: Telemetry{Network: "5G"}}
		case KindTV:
			dev = &Device{Device: api.Device{Kind: "tv_box", Model: hardwareModel(HWTVBox4K), Firmware: "4.0.9"},
				Telemetry: Telemetry{LatestFirmware: "4.0.9"}}
		case KindInternet, KindLandline, KindAddOn, KindHardware:
		}
		if dev != nil {
			dev.ID = st.nextDeviceID()
			dev.CustomerID, dev.Status, dev.LastSeen, dev.Faults, dev.ContractID = c.ID, api.DeviceStatusOnline, at, []string{}, k.ID
			c.Devices = append(c.Devices, dev)
		}
		if p.Code == ProductRoamingEurope {
			for _, d := range c.Devices {
				resolve(d, FaultSIMRoamingBarred, at)
			}
		}
	case api.ChangeSIMSwap:
		for _, d := range c.Devices {
			if d.Kind == "sim" && (req.Target == "" || req.Target == d.ID) {
				d.Model, d.Firmware, d.Status, d.LastSeen = "eSIM 5G", "ICCID …"+strings.TrimPrefix(ch.Draft.ID, "CHG-"), api.DeviceStatusOnline, at
				break
			}
		}
	case api.ChangeCancellation:
		// Level 2 approved: the contracts are under notice ("ending") and the
		// lifecycle ticker ends them at the ordinary effective date.
		for _, k := range c.Contracts {
			if k.Status == api.ContractStatusActive && (req.Target == "" || req.Target == k.ID) {
				t := calculateCancellation(k, api.CancelOrdinary, st.LifecycleDate)
				k.Status, k.EffectiveDate = api.ContractStatusEnding, t.Effective
				k.CancelledBy, k.CancelledAt, k.CancellationReason = api.CancelledByCustomer, at, req.Reason
			}
		}
	case api.ChangeOpticalDispatch:
		for _, d := range c.Devices {
			resolve(d, FaultOpticalLowRX, at)
		}
	}
}

// --- reading --------------------------------------------------------------

func (e *Engine) agentFor(c Caller) (*api.AgentProfile, error) {
	a := e.st.agent(c.Agent)
	if a == nil {
		return nil, errf(api.ErrBadRequest, "unknown agent profile")
	}
	return a, nil
}

// verified reports whether verificationID proves the caller for this
// customer. A human agent on the dashboard checks the caller themselves;
// the voice AI must present a verification.
func (e *Engine) verified(c Caller, a *api.AgentProfile, customerID, verificationID string, now time.Time) bool {
	if verificationID == "" {
		return c.Via == ViaREST && isHuman(a)
	}
	v := e.st.Verifications[ref(verificationID)]
	return v != nil && v.CustomerID == customerID && v.Agent == c.Agent && parseTS(v.ExpiresAt).After(now)
}

var errVerification = errf(api.ErrVerificationRequired, "verify the caller first with verify_customer_identity")

func (e *Engine) customerFor(id string) (*Customer, error) {
	c := e.st.customer(strings.ToUpper(strings.TrimSpace(id)))
	if c == nil {
		return nil, errf(api.ErrNotFound, "customer not found")
	}
	return c, nil
}

// Customers searches by id, name, city, phone or e-mail; an empty query
// lists everyone. Results are in id order.
func (e *Engine) Customers(q string, limit int) []api.Customer {
	e.mu.Lock()
	defer e.mu.Unlock()
	q = strings.ToLower(strings.TrimSpace(q))
	digits := strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return r
		}
		return -1
	}, q)
	out := []api.Customer{}
	for _, c := range e.st.Customers {
		if len(out) >= limit {
			break
		}
		hay := strings.ToLower(c.ID + " " + c.Name + " " + c.City + " " + c.Email)
		phone := strings.ReplaceAll(c.Phone, " ", "")
		if q == "" || strings.Contains(hay, q) || (len(digits) >= 4 && strings.Contains(phone, digits)) {
			out = append(out, c.Customer)
		}
	}
	return out
}

// Overview is the 360° view.
func (e *Engine) Overview(c Caller, customerID, verificationID string) (api.CustomerOverview, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return api.CustomerOverview{}, err
	}
	cu, err := e.customerFor(customerID)
	if err != nil {
		return api.CustomerOverview{}, err
	}
	if !e.verified(c, a, cu.ID, verificationID, now) {
		return api.CustomerOverview{}, errVerification
	}
	ov := e.overviewOf(cu)
	e.publish(now, api.EventCustomerViewed, c, cu.ID, "", edgeFor(c), false)
	return ov, nil
}

// overviewOf builds the 360° view of a customer. Lock held.
func (e *Engine) overviewOf(cu *Customer) api.CustomerOverview {
	ov := api.CustomerOverview{Customer: customerView(cu), Bundle: cu.bundle(e.st.catalog()),
		Contracts: []api.Contract{}, Devices: []api.Device{}, OpenCases: []api.SecondLevelCase{}, Invoices: []api.Invoice{}}
	for _, k := range cu.Contracts {
		ov.Contracts = append(ov.Contracts, k.Contract)
	}
	for _, d := range cu.Devices {
		ov.Devices = append(ov.Devices, d.Device)
	}
	for _, cs := range e.st.Cases {
		if cs.CustomerID == cu.ID && cs.Status == api.CaseStatusPendingL2 {
			ov.OpenCases = append(ov.OpenCases, *cs)
		}
	}
	for _, inv := range cu.Invoices[:min(overviewInvoiceLimit, len(cu.Invoices))] {
		ov.Invoices = append(ov.Invoices, *inv)
	}
	return ov
}

// Invoices lists a customer's invoices, newest first.
func (e *Engine) Invoices(c Caller, customerID, verificationID string, limit int) ([]api.Invoice, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, err := e.agentFor(c)
	if err != nil {
		return nil, err
	}
	cu, err := e.customerFor(customerID)
	if err != nil {
		return nil, err
	}
	if !e.verified(c, a, cu.ID, verificationID, e.clock.Now()) {
		return nil, errVerification
	}
	out := []api.Invoice{}
	for _, inv := range cu.Invoices[:min(limit, len(cu.Invoices))] {
		out = append(out, *inv)
	}
	return out, nil
}

// VerifyResult answers an identity check.
type VerifyResult struct {
	CustomerID     string                 `json:"customer_id"`
	Outcome        api.Outcome            `json:"outcome"` // ok | verification_required | denied
	VerificationID string                 `json:"verification_id,omitempty"`
	ExpiresAt      string                 `json:"expires_at,omitempty"`
	Trace          []api.PolicyTraceEntry `json:"trace"`
}

// Verify checks the caller's postcode and date of birth. Three misses lock
// the customer for 15 minutes; every attempt is audited.
func (e *Engine) Verify(c Caller, customerID, postalCode, birthDate string) (VerifyResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return VerifyResult{}, err
	}
	cu, err := e.customerFor(customerID)
	if err != nil {
		return VerifyResult{}, err
	}
	var ev evaluator
	res := VerifyResult{CustomerID: cu.ID}
	if !ev.boolRule("agent.active", !a.Suspended, api.TraceDeny) {
		res.Outcome, res.Trace = api.OutcomeDenied, ev.d.Trace
		return res, nil
	}
	failures := int64(cu.FailedVerifications)
	if cu.LastFailedAt != "" && now.Sub(parseTS(cu.LastFailedAt)) > verifyLockout {
		failures = 0
	}
	if !ev.limitRule("identity.attempts", maxVerifyFailures-1, failures, "count", api.TraceDeny) {
		res.Outcome, res.Trace = api.OutcomeDenied, ev.d.Trace
		e.publish(now, api.EventIdentityVerified, c, cu.ID, "", edgeFor(c), true)
		return res, nil
	}
	ok := strings.TrimSpace(postalCode) == cu.PostalCode && strings.TrimSpace(birthDate) == cu.BirthDate
	ev.boolRule("identity.match", ok, api.TraceDeny)
	p := verifyPayload{meta: metaOf(c), CustomerID: cu.ID, OK: ok}
	var id string
	if ok {
		id = e.tokens.New("VER")
		p.Ref, p.ExpiresAt = ref(id), ts(now.Add(VerificationTTL))
	}
	if _, err := e.write(c, now, api.EventIdentityVerified, p); err != nil {
		return VerifyResult{}, err
	}
	res.Trace = ev.d.Trace
	if !ok {
		res.Outcome = api.OutcomeVerificationRequired
		e.publish(now, api.EventIdentityVerified, c, cu.ID, "", edgeFor(c), true)
		return res, nil
	}
	res.Outcome, res.VerificationID, res.ExpiresAt = api.OutcomeOK, id, p.ExpiresAt
	e.publish(now, api.EventIdentityVerified, c, cu.ID, "", edgeFor(c), false)
	return res, nil
}

// Diagnostics reads a device's telemetry; it is audited, not a change.
func (e *Engine) Diagnostics(c Caller, customerID, deviceID, verificationID string) (api.DiagnosticsResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return api.DiagnosticsResult{}, err
	}
	cu, err := e.customerFor(customerID)
	if err != nil {
		return api.DiagnosticsResult{}, err
	}
	d := cu.device(strings.ToUpper(strings.TrimSpace(deviceID)))
	if d == nil {
		return api.DiagnosticsResult{}, errf(api.ErrNotFound, "device not found for this customer")
	}
	if !e.verified(c, a, cu.ID, verificationID, now) {
		return api.DiagnosticsResult{}, errVerification
	}
	res := diagnose(d)
	if _, err := e.write(c, now, api.EventDiagnosticsRun, diagPayload{meta: metaOf(c), CustomerID: cu.ID, DeviceID: d.ID, Fault: res.Fault}); err != nil {
		return api.DiagnosticsResult{}, err
	}
	e.publish(now, api.EventDiagnosticsRun, c, cu.ID, "", edgeFor(c), res.Fault != "")
	return res, nil
}

// RemoteAction restarts or tunes a device. Faults the action fixes are
// resolved; others stay and the answer says so.
func (e *Engine) RemoteAction(c Caller, customerID, deviceID string, req api.RemoteActionRequest) (api.RemoteActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return api.RemoteActionResult{}, err
	}
	cu, err := e.customerFor(customerID)
	if err != nil {
		return api.RemoteActionResult{}, err
	}
	d := cu.device(strings.ToUpper(strings.TrimSpace(deviceID)))
	if d == nil {
		return api.RemoteActionResult{}, errf(api.ErrNotFound, "device not found for this customer")
	}
	kind, ok := actionDevice[req.Action]
	if !ok {
		return api.RemoteActionResult{}, errf(api.ErrBadRequest, "unknown action; use reboot_router, reset_tv_box or optimize_wifi")
	}
	if kind != d.Kind {
		return api.RemoteActionResult{}, errf(api.ErrBadRequest, "this action does not apply to this kind of device")
	}
	res := api.RemoteActionResult{DeviceID: d.ID, Action: req.Action}
	dec := EvaluateAction(a, e.verified(c, a, cu.ID, req.VerificationID, now))
	res.Trace, res.Outcome = dec.Trace, dec.Outcome
	if dec.Outcome != api.OutcomeOK {
		res.Message = dec.Reason
		return res, nil
	}
	if d.Status == "offline" {
		res.Outcome = api.OutcomeDenied
		res.Message = "The device is offline and cannot receive remote actions; ask the customer to check power and cables."
		return res, nil
	}
	fixed := faultsFixedBy(d, req.Action)
	if _, err := e.write(c, now, api.EventRemoteAction, actionPayload{meta: metaOf(c), CustomerID: cu.ID, DeviceID: d.ID, Action: req.Action, Resolved: fixed}); err != nil {
		return api.RemoteActionResult{}, err
	}
	res.Message = actionMessage(req.Action, fixed, d.Faults)
	e.publish(now, api.EventRemoteAction, c, cu.ID, "", edgeFor(c), len(d.Faults) > 0)
	return res, nil
}

func actionMessage(action string, fixed, left []string) string {
	done := map[string]string{
		api.ActionRebootRouter: "The router restarted and is back online",
		api.ActionResetTVBox:   "The TV-Box was reset and live TV plays again",
		api.ActionOptimizeWiFi: "The router moved to a free 5 GHz channel",
	}[action]
	switch {
	case len(fixed) > 0 && len(left) == 0:
		return done + "; the fault " + strings.Join(fixed, ", ") + " is resolved."
	case len(left) > 0:
		return done + ", but the fault " + left[0] + " persists: " + faults[left[0]].Summary + "."
	default:
		return done + "; no fault was present."
	}
}

// Quote prices a bundle for a customer. It changes nothing.
func (e *Engine) Quote(c Caller, req api.QuoteRequest, verificationID string) (api.QuoteResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return api.QuoteResult{}, err
	}
	cu, err := e.customerFor(req.CustomerID)
	if err != nil {
		return api.QuoteResult{}, err
	}
	if !e.verified(c, a, cu.ID, verificationID, now) {
		return api.QuoteResult{}, errVerification
	}
	if len(req.Options) > 10 {
		return api.QuoteResult{}, errf(api.ErrBadRequest, "at most 10 options")
	}
	cat := e.st.catalog()
	codes, err := cat.QuoteCodes(cu.activeCodes(), req.Bundle, req.Options)
	if err != nil {
		return api.QuoteResult{}, err
	}
	p, err := cat.Price(codes)
	if err != nil {
		return api.QuoteResult{}, err
	}
	name := "none"
	if p.Bundle != nil {
		name = p.Bundle.Name
	}
	e.publish(now, api.EventQuoteCreated, c, cu.ID, "", edgeFor(c), false)
	return api.QuoteResult{CustomerID: cu.ID, Bundle: name, Lines: p.Lines, MonthlyRappen: p.MonthlyRappen,
		OneOffRappen: p.OneOffRappen, ValidUntil: now.AddDate(0, 0, 30).Format(time.DateOnly)}, nil
}

// --- changes --------------------------------------------------------------

// validateChange checks the request's shape against the customer.
func validateChange(cat Catalog, cu *Customer, req *api.ChangeRequest) (monthly int64, err error) {
	if !slices.Contains(api.ChangeKinds, req.Kind) {
		return 0, errf(api.ErrBadRequest, "unknown change kind")
	}
	req.Reason = clean(req.Reason, 300)
	req.Target = strings.TrimSpace(req.Target)
	if req.AmountRappen < 0 || req.AmountRappen > maxCreditRequest {
		return 0, errf(api.ErrBadRequest, "amount out of range")
	}
	switch req.Kind {
	case api.ChangeCredit:
		if req.AmountRappen == 0 {
			return 0, errf(api.ErrBadRequest, "a credit needs amount_rappen above 0")
		}
	case api.ChangePlan:
		p, ok := cat.Product(req.Target)
		if !ok || (p.Kind != KindMobile && p.Kind != KindInternet && p.Kind != KindTV) {
			return 0, errf(api.ErrBadRequest, "plan_change needs a mobile, internet or TV product code as target")
		}
		if !p.Active {
			return 0, errf(api.ErrBadRequest, "this product is no longer sold")
		}
		req.Target = p.Code
		cur := ""
		for _, k := range cu.Contracts {
			if cp, ok := cat.Product(k.Code); ok && k.Status == "active" && cp.Kind == p.Kind {
				cur = k.Code
				break
			}
		}
		if cur == "" {
			return 0, errf(api.ErrBadRequest, "the customer has no subscription of that kind; use add_option")
		}
		if cur == p.Code {
			return 0, errf(api.ErrConflict, "the customer already has this product")
		}
		return p.MonthlyRappen, nil
	case api.ChangeAddOption:
		p, ok := cat.Product(req.Target)
		if !ok || p.Kind == KindHardware {
			return 0, errf(api.ErrBadRequest, "add_option needs a product code as target")
		}
		req.Target = p.Code
		if _, err := cat.QuoteCodes(cu.activeCodes(), "", []string{p.Code}); err != nil {
			return 0, err
		}
		if (p.Kind == KindAddOn || p.Kind == KindLandline) && slices.Contains(cu.activeCodes(), p.Code) {
			return 0, errf(api.ErrConflict, "the customer already has this option")
		}
		if p.Kind == KindInternet || (p.Kind == KindTV && slices.ContainsFunc(cu.activeCodes(), func(c string) bool {
			q, _ := cat.Product(c)
			return q.Kind == KindTV
		})) {
			return 0, errf(api.ErrBadRequest, "the customer already has this kind of subscription; use plan_change")
		}
		return p.MonthlyRappen, nil
	case api.ChangeSIMSwap:
		if req.Target != "" {
			if d := cu.device(strings.ToUpper(req.Target)); d == nil || d.Kind != "sim" {
				return 0, errf(api.ErrBadRequest, "target must be one of the customer's SIM devices")
			}
			req.Target = strings.ToUpper(req.Target)
		} else if !slices.ContainsFunc(cu.Devices, func(d *Device) bool { return d.Kind == "sim" }) {
			return 0, errf(api.ErrBadRequest, "the customer has no SIM")
		}
	case api.ChangeCancellation:
		if req.Target != "" {
			req.Target = strings.ToUpper(req.Target)
			if !slices.ContainsFunc(cu.Contracts, func(k *Contract) bool { return k.ID == req.Target && k.Status == "active" }) {
				return 0, errf(api.ErrBadRequest, "target must be one of the customer's active contracts")
			}
		}
	case api.ChangeOpticalDispatch:
		if !slices.ContainsFunc(cu.Devices, func(d *Device) bool { return d.Telemetry.RxDBmTenths != 0 }) {
			return 0, errf(api.ErrBadRequest, "the customer has no fibre line")
		}
	}
	return 0, nil
}

func changeSummary(cat Catalog, cu *Customer, req api.ChangeRequest) string {
	switch req.Kind {
	case api.ChangeCredit:
		s := "Credit of " + CHF(req.AmountRappen) + " for " + cu.Name
		if req.Reason != "" {
			s += ": " + req.Reason
		}
		return s
	case api.ChangePlan:
		p, _ := cat.Product(req.Target)
		s := "Change to " + p.Name + " at " + CHF(p.MonthlyRappen) + " a month"
		if req.AmountRappen > 0 {
			s += " with a retention discount of " + CHF(req.AmountRappen) + " a month"
		}
		return s + "."
	case api.ChangeAddOption:
		p, _ := cat.Product(req.Target)
		return "Add " + p.Name + " at " + CHF(p.MonthlyRappen) + " a month."
	case api.ChangeSIMSwap:
		return "Replacement eSIM for " + cu.Name + "; the old SIM is blocked."
	case api.ChangeCancellation:
		if req.Target != "" {
			return "Cancel contract " + req.Target + " at the end of its minimum term."
		}
		return "Cancel every active contract of " + cu.Name + " at the end of the minimum term."
	case api.ChangeOpticalDispatch:
		return "Technician visit to repair the fibre connection of " + cu.Name + "."
	}
	return ""
}

// RequestChange evaluates a change request. It never commits: the answer
// is a draft to confirm, an escalation to level 2, or a denial. escalate
// hands the request to level 2 on purpose (escalate_case).
func (e *Engine) RequestChange(c Caller, req api.ChangeRequest, escalate bool) (api.ChangeDraft, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return api.ChangeDraft{}, err
	}
	cu, err := e.customerFor(req.CustomerID)
	if err != nil {
		return api.ChangeDraft{}, err
	}
	req.CustomerID = cu.ID
	cat := e.st.catalog()
	monthly, err := validateChange(cat, cu, &req)
	if err != nil {
		return api.ChangeDraft{}, err
	}
	dec := EvaluateChange(a, ChangeInput{Kind: req.Kind, AmountRappen: req.AmountRappen,
		Verified: e.verified(c, a, cu.ID, req.VerificationID, now), BilledRappen: billed(cu),
		MonthlyRappen: monthly, ForceEscalate: escalate, CustomerActive: cu.Status == "active"})
	draft := api.ChangeDraft{CustomerID: cu.ID, Kind: req.Kind, Outcome: dec.Outcome, AmountRappen: req.AmountRappen, Trace: dec.Trace}
	if dec.Outcome == api.OutcomeVerificationRequired {
		draft.Summary = "The caller is not verified; nothing was recorded."
		return draft, nil
	}
	req.VerificationID = "" // never journal a capability
	draft.ID = fmt.Sprintf("CHG-%06d", e.st.Counters[counterChange]+1)
	base := changeSummary(cat, cu, req)
	ch := &Change{Request: req, Actor: a.ID}
	p := changePayload{meta: metaOf(c), Change: ch}
	kind := api.EventChangeDrafted
	switch dec.Outcome {
	case api.OutcomeDraft:
		draft.Summary = base
		draft.ExpiresAt = ts(now.Add(DraftTTL))
		ch.Status = "draft"
	case api.OutcomeEscalated:
		draft.CaseID = fmt.Sprintf("L2-%04d", e.st.Counters[counterCase]+1)
		draft.Summary = base + " Passed to a level-2 specialist as case " + draft.CaseID + "."
		ch.Status = "escalated"
		kind = api.EventCaseEscalated
		p.Case = &api.SecondLevelCase{ID: draft.CaseID, CustomerID: cu.ID, Kind: req.Kind, Status: api.CaseStatusPendingL2,
			Summary: base, AmountRappen: req.AmountRappen, RequestedBy: a.ID, RequestedAt: ts(now), DueAt: ts(now.Add(caseSLA)),
			Evidence: e.evidence(cu), Trace: dec.Trace}
	default:
		draft.Outcome = api.OutcomeDenied
		draft.Summary = base + " Denied: " + denyReason(dec) + "."
		ch.Status = "denied"
	}
	ch.Draft = draft
	if _, err := e.write(c, now, kind, p); err != nil {
		return api.ChangeDraft{}, err
	}
	e.obs.Change(req.Kind, draft.Outcome)
	edge := edgeFor(c)
	if draft.CaseID != "" {
		edge = api.EdgeCRML2
	}
	e.publish(now, kind, c, cu.ID, draft.CaseID, edge, draft.Outcome != api.OutcomeDraft)
	return draft, nil
}

func denyReason(d Decision) string {
	if d.Reason != "" {
		return d.Reason
	}
	for _, t := range d.Trace {
		if t.Result == api.TraceDeny {
			return "rule " + t.Rule + " (limit " + fmt.Sprint(t.Limit) + " " + t.Unit + ", requested " + fmt.Sprint(t.Requested) + ")"
		}
	}
	return "policy"
}

// evidence collects what a specialist needs to decide: faults and disputed
// or overdue invoices.
func (e *Engine) evidence(cu *Customer) []string {
	out := []string{}
	for _, d := range cu.Devices {
		for _, f := range d.Faults {
			out = append(out, d.Kind+" "+d.ID+" fault "+f)
		}
	}
	for _, inv := range cu.Invoices {
		if inv.Status == "disputed" || inv.Status == "overdue" {
			out = append(out, "Invoice "+inv.ID+" "+inv.Status+" ("+CHF(inv.AmountRappen)+")")
		}
	}
	if len(out) == 0 {
		out = append(out, "No open faults or disputed invoices")
	}
	return out
}

// Confirm commits a draft. Only the agent who drafted it may confirm, and
// only before it expires.
func (e *Engine) Confirm(c Caller, changeID string) (api.Receipt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return api.Receipt{}, err
	}
	ch := e.st.Changes[strings.ToUpper(strings.TrimSpace(changeID))]
	switch {
	case ch == nil:
		return api.Receipt{}, errf(api.ErrNotFound, "change not found")
	case a.Suspended:
		return api.Receipt{}, errf(api.ErrForbidden, "this agent profile is suspended")
	case ch.Actor != a.ID:
		return api.Receipt{}, errf(api.ErrForbidden, "only the agent who drafted a change can confirm it")
	case ch.Status != "draft":
		return api.Receipt{}, errf(api.ErrConflict, "this change is not an open draft")
	case !parseTS(ch.Draft.ExpiresAt).After(now):
		return api.Receipt{}, errf(api.ErrConflict, "the draft expired; request the change again")
	}
	rid := fmt.Sprintf("CNF-%06d", e.st.Counters[counterReceipt]+1)
	en, err := e.write(c, now, api.EventChangeConfirmed, confirmPayload{meta: metaOf(c), ChangeID: ch.Draft.ID, ReceiptID: rid})
	if err != nil {
		return api.Receipt{}, err
	}
	e.obs.Change(ch.Request.Kind, api.OutcomeConfirmed)
	e.publish(now, api.EventChangeConfirmed, c, ch.Draft.CustomerID, "", api.EdgeCRMAudit, false)
	return api.Receipt{ID: rid, ChangeID: ch.Draft.ID, CustomerID: ch.Draft.CustomerID, Kind: ch.Request.Kind,
		Summary:     ch.Draft.Summary,
		ConfirmedBy: a.ID, ConfirmedAt: ts(now), AuditSeq: en.Seq, AuditHash: en.Hash}, nil
}

// --- level 2 --------------------------------------------------------------

// Cases lists cases, oldest first, filtered by status and customer.
func (e *Engine) Cases(status, customerID string, limit int) []api.SecondLevelCase {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []api.SecondLevelCase{}
	customerID = strings.ToUpper(strings.TrimSpace(customerID))
	for _, cs := range e.st.Cases {
		if (status == "" || cs.Status == status) && (customerID == "" || cs.CustomerID == customerID) {
			out = append(out, *cs)
		}
	}
	slices.SortStableFunc(out, func(a, b api.SecondLevelCase) int { return cmp.Compare(a.DueAt, b.DueAt) })
	return out[:min(limit, len(out))]
}

// Case returns one case.
func (e *Engine) Case(id string) (api.SecondLevelCase, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cs := e.st.caseByID(strings.ToUpper(strings.TrimSpace(id)))
	if cs == nil {
		return api.SecondLevelCase{}, errf(api.ErrNotFound, "case not found")
	}
	return *cs, nil
}

// DecideResult answers a decision. A denial leaves the case pending.
type DecideResult struct {
	Case    api.SecondLevelCase    `json:"case"`
	Outcome api.Outcome            `json:"outcome"` // approved | rejected | denied
	Reason  string                 `json:"reason,omitempty"`
	Code    api.ErrorCode          `json:"-"`
	Trace   []api.PolicyTraceEntry `json:"trace"`
}

// Decide approves or rejects a pending case under the four-eyes rule.
func (e *Engine) Decide(c Caller, caseID string, req api.DecisionRequest) (DecideResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return DecideResult{}, err
	}
	if req.Decision != api.DecisionApprove && req.Decision != api.DecisionReject {
		return DecideResult{}, errf(api.ErrBadRequest, "decision must be approve or reject")
	}
	cs := e.st.caseByID(strings.ToUpper(strings.TrimSpace(caseID)))
	if cs == nil {
		return DecideResult{}, errf(api.ErrNotFound, "case not found")
	}
	if cs.Status != api.CaseStatusPendingL2 {
		return DecideResult{}, errf(api.ErrConflict, "the case is already decided")
	}
	dec := EvaluateDecision(a, cs, req.Decision)
	if dec.Outcome == api.OutcomeDenied {
		e.publish(now, api.EventCaseDecided, c, cs.CustomerID, cs.ID, api.EdgeL2CRM, true)
		return DecideResult{Case: *cs, Outcome: api.OutcomeDenied, Reason: dec.Reason, Code: dec.Code, Trace: dec.Trace}, nil
	}
	reason := clean(req.Reason, 300)
	if _, err := e.write(c, now, api.EventCaseDecided, decidePayload{meta: metaOf(c), CaseID: cs.ID, Decision: req.Decision, Reason: reason}); err != nil {
		return DecideResult{}, err
	}
	e.obs.Change(cs.Kind, dec.Outcome)
	e.publish(now, api.EventCaseDecided, c, cs.CustomerID, cs.ID, api.EdgeL2CRM, dec.Outcome == api.OutcomeRejected)
	return DecideResult{Case: *cs, Outcome: dec.Outcome, Trace: dec.Trace}, nil
}

// --- agents ---------------------------------------------------------------

// Agents lists the agent profiles.
func (e *Engine) Agents() []api.AgentProfile {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]api.AgentProfile, 0, len(e.st.Agents))
	for _, a := range e.st.Agents {
		out = append(out, *a)
	}
	return out
}

// Agent returns one profile.
func (e *Engine) Agent(id string) (api.AgentProfile, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a := e.st.agent(id)
	if a == nil {
		return api.AgentProfile{}, false
	}
	return *a, true
}

// PatchPolicy changes an agent's limits; supervisors only, audited.
func (e *Engine) PatchPolicy(c Caller, agentID string, p api.AgentPolicyPatch) (api.AgentProfile, Decision, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	editor, err := e.agentFor(c)
	if err != nil {
		return api.AgentProfile{}, Decision{}, err
	}
	target := e.st.agent(agentID)
	if target == nil {
		return api.AgentProfile{}, Decision{}, errf(api.ErrNotFound, "agent not found")
	}
	dec := EvaluatePolicyPatch(editor, target, p)
	if dec.Outcome == api.OutcomeDenied {
		return *target, dec, nil
	}
	if _, err := e.write(c, now, api.EventPolicyChanged, policyPayload{meta: metaOf(c), AgentID: target.ID, Patch: p}); err != nil {
		return api.AgentProfile{}, Decision{}, err
	}
	e.publish(now, api.EventPolicyChanged, c, "", "", api.EdgeCRMAudit, false)
	return *target, dec, nil
}

// --- audit ----------------------------------------------------------------

// Audit lists journal entries after a seq.
func (e *Engine) Audit(after int64, limit int) api.Page[api.AuditEntry] {
	items, more := e.j.Entries(after, limit)
	for i := range items {
		items[i].Payload = redactSecrets(items[i].Payload)
	}
	page := api.Page[api.AuditEntry]{Items: items}
	if more && len(items) > 0 {
		page.Next = fmt.Sprint(items[len(items)-1].Seq)
	}
	return page
}

// redacted replaces a password hash wherever the journal is shown.
const redacted = "[redacted]"

// redactSecrets blanks every password_hash of a journal payload. The
// journal needs the hashes to rebuild the accounts; no API answer may carry
// them. The entry's hash still covers the original payload, so only the
// server can verify such an entry (GET /v1/audit/verify).
func redactSecrets(payload json.RawMessage) json.RawMessage {
	if !bytes.Contains(payload, []byte(`"password_hash"`)) {
		return payload
	}
	var v any
	if err := json.Unmarshal(payload, &v); err != nil {
		return json.RawMessage(`{"redacted":true}`)
	}
	var walk func(any)
	walk = func(n any) {
		switch t := n.(type) {
		case map[string]any:
			for k, child := range t {
				if k == "password_hash" {
					t[k] = redacted
					continue
				}
				walk(child)
			}
		case []any:
			for _, child := range t {
				walk(child)
			}
		}
	}
	walk(v)
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{"redacted":true}`)
	}
	return b
}

// VerifyAudit checks the chain and records the result.
func (e *Engine) VerifyAudit() api.AuditVerifyResult {
	res := e.j.Verify()
	e.mu.Lock()
	defer e.mu.Unlock()
	if !res.OK && e.broken == "" {
		e.broken = fmt.Sprintf("audit chain broken at seq %d", res.FailedAtSeq)
	}
	e.obs.ChainValid(res.OK && e.broken == "")
	return res
}

// Reset puts the seed back. The journal restarts with one line that
// carries the old head, so the chain stays continuous; a broken chain is
// cut off and writes work again.
func (e *Engine) Reset(c Caller) (api.AuditEntry, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return api.AuditEntry{}, err
	}
	if a.Role != api.RoleSupervisor || a.Suspended {
		return api.AuditEntry{}, errf(api.ErrForbidden, "only a supervisor may reset the demo")
	}
	_, head := e.j.Head()
	// The accounts survive a reset: it puts the demo data back, not the logins.
	users := e.st.clone().Users
	en, err := e.j.Restart(now, c.Agent, api.EventDemoReset, resetPayload{meta: metaOf(c), PreviousHead: head, Users: users})
	if err != nil {
		return api.AuditEntry{}, errf(api.ErrUnavailable, "the audit journal cannot be written")
	}
	e.st = Seed()
	if users != nil {
		e.st.Users = users
	}
	en.Payload = redactSecrets(en.Payload)
	e.broken = ""
	e.obs.Appended()
	e.obs.ChainValid(true)
	e.obs.CasesPending(e.st.pending())
	e.publish(now, api.EventDemoReset, c, "", "", api.EdgeCRMAudit, false)
	return en, nil
}

// Fingerprint is a digest of the whole state, to prove a replay rebuilt
// exactly what was there.
func (e *Engine) Fingerprint() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, _ := json.Marshal(e.st)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Head returns the journal's head.
func (e *Engine) Head() (int64, string) { return e.j.Head() }
