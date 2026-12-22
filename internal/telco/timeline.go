package telco

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// The customer timeline: what happened to one customer, read from the audit
// journal. History older than the journal (the day the customer joined, a
// notice given before the seed day, the cases of the seed) is added from
// the seed, so a fresh demo does not start with an empty page.

// timelinePayload reads every field a journal payload may name a customer
// or describe an event with.
type timelinePayload struct {
	Via         string   `json:"via"`
	CustomerID  string   `json:"customer_id"`
	CustomerIDs []string `json:"customer_ids"`
	ChangeID    string   `json:"change_id"`
	ReceiptID   string   `json:"receipt_id"`
	CaseID      string   `json:"case_id"`
	Change      *struct {
		Draft api.ChangeDraft `json:"draft"`
	} `json:"change"`
	OK            *bool                `json:"ok"`
	DeviceID      string               `json:"device_id"`
	Fault         string               `json:"fault"`
	Action        string               `json:"action"`
	Resolved      []string             `json:"resolved"`
	Decision      string               `json:"decision"`
	Reason        string               `json:"reason"`
	ContractID    string               `json:"contract_id"`
	ContractIDs   []string             `json:"contract_ids"`
	Mode          string               `json:"mode"`
	EffectiveDate string               `json:"effective_date"`
	FeeRappen     int64                `json:"early_termination_fee_rappen"`
	OfferCode     string               `json:"offer_code"`
	InvoiceID     string               `json:"invoice_id"`
	Invoice       *api.Invoice         `json:"invoice"`
	Item          *api.InvoiceLineItem `json:"item"`
	Method        string               `json:"method"`
	Status        string               `json:"status"`
	LifecycleDate string               `json:"lifecycle_date"`
	Patch         map[string]any       `json:"patch"`
	Request       *struct {
		Products []string `json:"products"`
	} `json:"request"`
	Announcement *PriceAnnouncement `json:"announcement"`
}

// concerns reports whether a journal entry is about the customer.
func (p *timelinePayload) concerns(st *State, id string) bool {
	switch {
	case p.CustomerID == id, slices.Contains(p.CustomerIDs, id):
		return true
	case p.Change != nil && p.Change.Draft.CustomerID == id:
		return true
	case p.ChangeID != "":
		ch := st.Changes[p.ChangeID]
		return ch != nil && ch.Draft.CustomerID == id
	case p.CaseID != "":
		cs := st.caseByID(p.CaseID)
		return cs != nil && cs.CustomerID == id
	}
	return false
}

// summary says in one sentence what a journal entry did to the customer.
func (p *timelinePayload) summary(kind api.EventKind, cu *Customer) string {
	switch kind {
	case api.EventIdentityVerified:
		if p.OK != nil && *p.OK {
			return "Caller verified by postcode and date of birth."
		}
		return "Identity check failed."
	case api.EventDiagnosticsRun:
		if p.Fault != "" {
			return "Diagnostics on " + p.DeviceID + " found the fault " + p.Fault + "."
		}
		return "Diagnostics on " + p.DeviceID + " found no fault."
	case api.EventRemoteAction:
		if len(p.Resolved) > 0 {
			return "Remote action " + p.Action + " on " + p.DeviceID + " resolved " + strings.Join(p.Resolved, ", ") + "."
		}
		return "Remote action " + p.Action + " on " + p.DeviceID + "."
	case api.EventChangeDrafted:
		if p.Change != nil {
			return "Change " + p.Change.Draft.ID + " (" + string(p.Change.Draft.Outcome) + "): " + p.Change.Draft.Summary
		}
	case api.EventCaseEscalated:
		if p.Change != nil {
			return "Escalated to level 2 as " + p.Change.Draft.CaseID + ": " + p.Change.Draft.Summary
		}
	case api.EventChangeConfirmed:
		return "Change " + p.ChangeID + " confirmed, receipt " + p.ReceiptID + "."
	case api.EventCaseDecided:
		s := "Case " + p.CaseID + " decided: " + p.Decision + "."
		if p.Reason != "" {
			s += " " + p.Reason
		}
		return s
	case api.EventCustomerCreated:
		n := 0
		if p.Request != nil {
			n = len(p.Request.Products)
		}
		return fmt.Sprintf("Customer onboarded with %d products.", n)
	case api.EventCustomerUpdated:
		fields := make([]string, 0, len(p.Patch))
		for k := range p.Patch {
			fields = append(fields, k)
		}
		slices.Sort(fields)
		return "Master data updated: " + strings.Join(fields, ", ") + "."
	case api.EventCancellationScheduled:
		s := fmt.Sprintf("Cancellation (%s) of %s scheduled for %s.", p.Mode, p.ContractID, p.EffectiveDate)
		if p.FeeRappen > 0 {
			s += " Early termination fee " + CHF(p.FeeRappen) + "."
		}
		return s
	case api.EventContractRetained:
		return "Contract " + p.ContractID + " retained with the offer " + p.OfferCode + "."
	case api.EventLifecycleAdvanced:
		var mine []string
		for _, id := range p.ContractIDs {
			if cu.contract(id) != nil {
				mine = append(mine, id)
			}
		}
		return "Lifecycle reached " + p.LifecycleDate + ": terminated " + strings.Join(mine, ", ") + " with a final settlement invoice."
	case api.EventInvoiceCreated:
		if p.Invoice != nil {
			return "Invoice " + p.Invoice.ID + " created over " + CHF(p.Invoice.AmountRappen) + "."
		}
	case api.EventInvoiceItemAdded:
		if p.Item != nil {
			return "Line item on " + p.InvoiceID + ": " + p.Item.Description + " (" + CHF(p.Item.TotalRappen) + ")."
		}
	case api.EventInvoicePaid:
		return "Invoice " + p.InvoiceID + " paid by " + p.Method + "."
	case api.EventInvoiceDunning:
		return "Invoice " + p.InvoiceID + " moved to dunning stage " + p.Status + "."
	case api.EventPriceAnnounced:
		if a := p.Announcement; a != nil {
			return fmt.Sprintf("Price of %s announced: %s instead of %s a month from %s; fee-free cancellation until %s.",
				a.ProductCode, CHF(a.NewMonthlyRappen), CHF(a.OldMonthlyRappen), a.EffectiveDate, a.SpecialCancellationUntil)
		}
	}
	return string(kind)
}

// seedHistory is what the seed knows about a customer from before the
// journal.
func seedHistory(st *State, cu *Customer) []api.TimelineEvent {
	i := slices.IndexFunc(seedCustomers, func(sc seedCustomer) bool { return sc.id == cu.ID })
	if i < 0 {
		return nil
	}
	sc := seedCustomers[i]
	var out []api.TimelineEvent
	if since, err := time.ParseInLocation(time.DateOnly, sc.since, Zurich); err == nil {
		out = append(out, api.TimelineEvent{TS: ts(since.Add(9 * time.Hour)), Kind: api.EventCustomerCreated, Actor: "seed",
			Summary: "Became a HelvetiaTel customer."})
	}
	if n := sc.notice; n != nil && n.product < len(cu.Contracts) {
		k := cu.Contracts[n.product]
		out = append(out, api.TimelineEvent{TS: n.at, Kind: api.EventCancellationScheduled, Actor: "seed",
			Summary: fmt.Sprintf("Cancellation (%s) of %s scheduled for %s. %s", api.CancelOrdinary, k.ID, n.effective, n.cause)})
	}
	for _, cs := range st.Cases {
		if cs.CustomerID == cu.ID && parseTS(cs.RequestedAt).Before(SeedTime) {
			out = append(out, api.TimelineEvent{TS: cs.RequestedAt, Kind: api.EventCaseEscalated, Actor: cs.RequestedBy,
				Summary: "Escalated to level 2 as " + cs.ID + ": " + cs.Summary})
		}
	}
	return out
}

// Timeline lists the latest events of a customer in chronological order,
// oldest first; newestFirst turns the order around. The voice AI needs a
// verification, as for every customer-specific answer.
func (e *Engine) Timeline(c Caller, customerID, verificationID string, limit int, newestFirst bool) ([]api.TimelineEvent, error) {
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
	events := seedHistory(e.st, cu)
	for _, en := range e.j.All() {
		var p timelinePayload
		if json.Unmarshal(en.Payload, &p) != nil || !p.concerns(e.st, cu.ID) {
			continue
		}
		events = append(events, api.TimelineEvent{Seq: en.Seq, TS: en.TS, Kind: en.Kind, Actor: en.Actor, Via: p.Via,
			Summary: p.summary(en.Kind, cu)})
	}
	slices.SortStableFunc(events, func(a, b api.TimelineEvent) int {
		return cmp.Or(parseTS(a.TS).Compare(parseTS(b.TS)), cmp.Compare(a.Seq, b.Seq))
	})
	if limit > 0 && len(events) > limit {
		events = events[len(events)-limit:]
	}
	if newestFirst {
		slices.Reverse(events)
	}
	if events == nil {
		events = []api.TimelineEvent{}
	}
	return events, nil
}
