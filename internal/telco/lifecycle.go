package telco

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// The contract lifecycle: a cancellation puts a contract under notice with a
// calculated effective date, a retention offer takes it back, and the
// lifecycle ticker terminates what is due, deprovisions the devices and
// writes the final settlement invoice. The ticker runs on the lifecycle
// date, a business date that only moves when it is advanced, so a demo can
// play months in seconds.

// Notice periods of the cancellation modes that do not follow the contract.
const (
	specialNoticeDays       = 30
	extraordinaryNoticeDays = 14
	providerDunningDays     = 7
	maxAdvanceDays          = 365
	finalInvoiceDueDays     = 30
)

func parseDay(s string) time.Time {
	t, err := time.ParseInLocation(time.DateOnly, s, Zurich)
	if err != nil {
		return time.Time{}
	}
	return t
}

func day(t time.Time) string { return t.Format(time.DateOnly) }

// endOfMonth is the last day of t's month.
func endOfMonth(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, t.Location())
}

// monthsUntil counts the months from one day to a later one; a started
// month counts in full. It is 0 when to is not after from.
func monthsUntil(from, to time.Time) int64 {
	if !to.After(from) {
		return 0
	}
	n := int64(to.Year()-from.Year())*12 + int64(to.Month()-from.Month())
	if to.Day() > from.Day() {
		n++
	}
	return max(n, 1)
}

// effectiveDate is when a contract under notice ends. A contract put under
// notice by v2 without a date is due at once.
func effectiveDate(k *Contract, fallback string) string {
	if k.EffectiveDate != "" {
		return k.EffectiveDate
	}
	return fallback
}

// cancellationTerms are the calculated consequences of a cancellation.
type cancellationTerms struct {
	Effective   string
	FeeRappen   int64 // after the cap
	UncappedFee int64
	Special     bool // a price announcement gives a fee-free cancellation right
	InMinTerm   bool
	CancelledBy string
}

// calculateCancellation works out the effective date and the fee of a
// cancellation on the lifecycle date:
//
//   - ordinary: the end of the month in which both the minimum term and the
//     notice period have passed; with a special cancellation right, the end
//     of the month 30 days from now. No fee.
//   - extraordinary: 14 days from now. Inside the minimum term and without
//     a special right it costs half of the remaining monthly fees, at most
//     CHF 400.
//   - provider_fraud: at once; provider_dunning: in 7 days.
func calculateCancellation(k *Contract, mode, lifecycleDate string) cancellationTerms {
	today := parseDay(lifecycleDate)
	minEnd := parseDay(k.MinTermEnd)
	t := cancellationTerms{CancelledBy: api.CancelledByCustomer}
	t.Special = k.SpecialCancellationUntil != "" && k.SpecialCancellationUntil >= lifecycleDate
	notice := k.NoticeDays
	if notice <= 0 {
		notice = DefaultNoticeDays
	}
	switch mode {
	case api.CancelExtraordinary:
		eff := today.AddDate(0, 0, extraordinaryNoticeDays)
		t.Effective = day(eff)
		t.InMinTerm = eff.Before(minEnd)
		if t.InMinTerm && !t.Special {
			t.UncappedFee = monthsUntil(eff, minEnd) * k.MonthlyRappen / 2
			t.FeeRappen = min(t.UncappedFee, api.MaxEarlyTerminationFeeRappen)
		}
	case api.CancelProviderFraud:
		t.Effective, t.CancelledBy = lifecycleDate, api.CancelledByProvider
	case api.CancelProviderDunning:
		t.Effective, t.CancelledBy = day(today.AddDate(0, 0, providerDunningDays)), api.CancelledByProvider
	default: // ordinary
		base := today.AddDate(0, 0, notice)
		if t.Special {
			base = today.AddDate(0, 0, specialNoticeDays)
		} else if minEnd.After(base) {
			base = minEnd
		}
		t.InMinTerm = today.Before(minEnd)
		t.Effective = day(endOfMonth(base))
	}
	return t
}

// --- payloads -------------------------------------------------------------

type cancelPayload struct {
	meta
	CustomerID                string `json:"customer_id"`
	ContractID                string `json:"contract_id"`
	Mode                      string `json:"mode"`
	Reason                    string `json:"reason"`
	CancelledBy               string `json:"cancelled_by"`
	EffectiveDate             string `json:"effective_date"`
	EarlyTerminationFeeRappen int64  `json:"early_termination_fee_rappen"`
}

type retainPayload struct {
	meta
	CustomerID      string `json:"customer_id"`
	ContractID      string `json:"contract_id"`
	OfferCode       string `json:"offer_code"`
	Reason          string `json:"reason"`
	DiscountPercent int    `json:"discount_percent"`
	MonthlyRappen   int64  `json:"monthly_rappen"`
	RetentionUntil  string `json:"retention_until,omitempty"`
	MinTermEnd      string `json:"min_term_end"`
	CreditRappen    int64  `json:"credit_rappen,omitempty"`
}

type advancePayload struct {
	meta
	Days        int      `json:"days"`
	Date        string   `json:"lifecycle_date"`
	ContractIDs []string `json:"contract_ids"`
	CustomerIDs []string `json:"customer_ids"`
}

// lifecycleOut collects what terminations carried out.
type lifecycleOut struct {
	Contracts []api.Contract
	Devices   []api.Device
	Invoices  []api.Invoice
}

// --- cancellation and retention -------------------------------------------

func (e *Engine) contractFor(customerID, contractID string) (*Customer, *Contract, error) {
	cu, err := e.customerFor(customerID)
	if err != nil {
		return nil, nil, err
	}
	k := cu.contract(strings.ToUpper(strings.TrimSpace(contractID)))
	if k == nil {
		return nil, nil, errf(api.ErrNotFound, "contract not found for this customer")
	}
	return cu, k, nil
}

// CancelContract schedules the cancellation of one contract. Nothing ends
// yet: the contract is under notice until the lifecycle ticker reaches its
// effective date, and a retention offer can still take it back. A provider
// cancellation needs a human level-2 specialist or supervisor.
func (e *Engine) CancelContract(c Caller, customerID, contractID string, req api.CancellationRequest) (api.ContractResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return api.ContractResult{}, err
	}
	cu, k, err := e.contractFor(customerID, contractID)
	if err != nil {
		return api.ContractResult{}, err
	}
	if !slices.Contains(api.CancellationModes, req.Mode) {
		return api.ContractResult{}, errf(api.ErrBadRequest, "mode must be ordinary, extraordinary, provider_dunning or provider_fraud")
	}
	byProvider := req.Mode == api.CancelProviderDunning || req.Mode == api.CancelProviderFraud
	res := api.ContractResult{Contract: k.Contract}
	var ev evaluator
	deny := func(outcome api.Outcome, msg string) (api.ContractResult, error) {
		res.Outcome, res.Message, res.Trace = outcome, msg, ev.d.Trace
		return res, nil
	}
	if !ev.boolRule("agent.active", !a.Suspended, api.TraceDeny) {
		return deny(api.OutcomeDenied, "this agent profile is suspended")
	}
	if byProvider {
		if !ev.boolRule("cancellation.provider_authorised", isHuman(a) && a.Policy.CanDecideCases, api.TraceDeny) {
			return deny(api.OutcomeDenied, "a provider cancellation needs a human level-2 specialist or supervisor")
		}
	} else if !ev.boolRule("identity.verified", e.verified(c, a, cu.ID, req.VerificationID, now), api.TraceDeny) {
		return deny(api.OutcomeVerificationRequired, "the caller must be verified first")
	}
	if cu.Status == api.CustomerStatusCancelled {
		return api.ContractResult{}, errf(api.ErrConflict, "the customer account is cancelled")
	}
	if k.Status != api.ContractStatusActive {
		return api.ContractResult{}, errf(api.ErrConflict, "the contract is already under notice or terminated")
	}
	t := calculateCancellation(k, req.Mode, e.st.LifecycleDate)
	ev.boolRule("cancellation.special_right", t.Special, api.TraceAllow)
	ev.boolRule("cancellation.min_term_passed", !t.InMinTerm, api.TraceAllow)
	if req.Mode == api.CancelExtraordinary {
		ev.limitRule("cancellation.fee_cap", api.MaxEarlyTerminationFeeRappen, t.UncappedFee, unitRappen, api.TraceAllow)
	}
	p := cancelPayload{meta: metaOf(c), CustomerID: cu.ID, ContractID: k.ID, Mode: req.Mode, Reason: clean(req.Reason, 300),
		CancelledBy: t.CancelledBy, EffectiveDate: t.Effective, EarlyTerminationFeeRappen: t.FeeRappen}
	if _, err := e.write(c, now, api.EventCancellationScheduled, p); err != nil {
		return api.ContractResult{}, err
	}
	e.publish(now, api.EventCancellationScheduled, c, cu.ID, "", edgeFor(c), byProvider)
	res.Contract, res.Outcome, res.Trace = k.Contract, api.OutcomeOK, ev.d.Trace
	res.Message = fmt.Sprintf("%s (%s) is under notice and ends on %s.", k.Product, k.ID, t.Effective)
	switch {
	case t.FeeRappen > 0:
		res.Message += " An early termination fee of " + CHF(t.FeeRappen) + " is on the final invoice."
	case t.Special:
		res.Message += " The price announcement gives a fee-free cancellation right."
	}
	return res, nil
}

// RetainContract takes a contract under notice back with a retention offer:
// it is active again, the offer's discount lowers the monthly price until
// the offer runs out, and the minimum term renews for that time. Offers are
// pre-approved by product management, so every human agent may apply them;
// the voice AI stays bound by its discount limit.
func (e *Engine) RetainContract(c Caller, customerID, contractID string, req api.RetentionRequest) (api.ContractResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	a, err := e.agentFor(c)
	if err != nil {
		return api.ContractResult{}, err
	}
	cu, k, err := e.contractFor(customerID, contractID)
	if err != nil {
		return api.ContractResult{}, err
	}
	offer := e.st.retentionOffer(strings.ToLower(strings.TrimSpace(req.OfferCode)))
	if offer == nil || !offer.Active {
		return api.ContractResult{}, errf(api.ErrBadRequest, "unknown or inactive retention offer; list_catalog shows the offers")
	}
	res := api.ContractResult{Contract: k.Contract}
	var ev evaluator
	deny := func(outcome api.Outcome, msg string) (api.ContractResult, error) {
		res.Outcome, res.Message, res.Trace = outcome, msg, ev.d.Trace
		return res, nil
	}
	if !ev.boolRule("agent.active", !a.Suspended, api.TraceDeny) {
		return deny(api.OutcomeDenied, "this agent profile is suspended")
	}
	if !ev.boolRule("identity.verified", e.verified(c, a, cu.ID, req.VerificationID, now), api.TraceDeny) {
		return deny(api.OutcomeVerificationRequired, "the caller must be verified first")
	}
	if !underNotice(k.Status) {
		return api.ContractResult{}, errf(api.ErrConflict, "only a contract under notice can be retained")
	}
	if k.CancelledBy == api.CancelledByProvider {
		return api.ContractResult{}, errf(api.ErrConflict, "a provider cancellation cannot be undone with a retention offer")
	}
	if isHuman(a) {
		ev.boolRule("retention.catalog_offer", true, api.TraceDeny)
	} else if !ev.limitRule("retention.ai_discount_cap", int64(a.Policy.MaxDiscountPercent), int64(offer.DiscountPercent), unitPercent, api.TraceDeny) {
		return deny(api.OutcomeDenied, "the offer exceeds this voice agent's discount limit; a human agent can apply it")
	}
	p := retainPayload{meta: metaOf(c), CustomerID: cu.ID, ContractID: k.ID, OfferCode: offer.Code, Reason: clean(req.Reason, 300),
		DiscountPercent: offer.DiscountPercent, MonthlyRappen: k.MonthlyRappen, MinTermEnd: k.MinTermEnd, CreditRappen: offer.OneOffCreditRappen}
	if offer.DiscountPercent > 0 {
		list := k.MonthlyRappen
		if prod, ok := e.st.catalog().Product(k.Code); ok {
			list = prod.MonthlyRappen
		}
		p.MonthlyRappen = discounted(list, offer.DiscountPercent)
		if offer.DurationMonths > 0 {
			p.RetentionUntil = day(endOfMonth(parseDay(e.st.LifecycleDate).AddDate(0, offer.DurationMonths, 0)))
			p.MinTermEnd = max(k.MinTermEnd, p.RetentionUntil)
		}
	}
	if _, err := e.write(c, now, api.EventContractRetained, p); err != nil {
		return api.ContractResult{}, err
	}
	e.publish(now, api.EventContractRetained, c, cu.ID, "", edgeFor(c), false)
	res.Contract, res.Outcome, res.Trace = k.Contract, api.OutcomeOK, ev.d.Trace
	res.Message = fmt.Sprintf("%s (%s) stays active with the offer %s.", k.Product, k.ID, offer.Name)
	if offer.DiscountPercent > 0 {
		res.Message += fmt.Sprintf(" The monthly price is %s", CHF(k.MonthlyRappen))
		if p.RetentionUntil != "" {
			res.Message += " until " + p.RetentionUntil
		}
		res.Message += "."
	}
	return res, nil
}

// applyCancel puts a contract under notice.
func applyCancel(k *Contract, p cancelPayload, at string) {
	k.Status = api.ContractStatusPendingCancellation
	k.CancellationReason, k.CancelledBy, k.CancelledAt = p.Reason, p.CancelledBy, at
	k.EffectiveDate, k.EarlyTerminationFeeRappen = p.EffectiveDate, p.EarlyTerminationFeeRappen
}

// applyRetain takes a contract back from notice.
func applyRetain(c *Customer, k *Contract, p retainPayload) {
	k.Status = api.ContractStatusActive
	k.CancellationReason, k.CancelledBy, k.CancelledAt, k.EffectiveDate, k.EarlyTerminationFeeRappen = "", "", "", "", 0
	k.RetentionOfferCode, k.RetentionDiscountPercent, k.RetentionUntil = p.OfferCode, p.DiscountPercent, p.RetentionUntil
	k.MonthlyRappen, k.MinTermEnd = p.MonthlyRappen, p.MinTermEnd
	if p.CreditRappen > 0 {
		applyCredit(c, p.CreditRappen, "Retention credit "+p.OfferCode)
	}
}

// --- the ticker -----------------------------------------------------------

// LifecycleStatus tells where the lifecycle stands.
func (e *Engine) LifecycleStatus() api.LifecycleStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.st
	out := api.LifecycleStatus{LifecycleDate: st.LifecycleDate, PendingCancellations: []api.PendingCancellation{}}
	today := parseDay(st.LifecycleDate)
	for _, c := range st.Customers {
		if c.Status == api.CustomerStatusSuspended {
			out.SuspendedCustomersCount++
		}
		for _, k := range c.Contracts {
			switch {
			case k.Status == api.ContractStatusTerminated:
				out.TerminatedCount++
			case underNotice(k.Status):
				eff := effectiveDate(k, st.LifecycleDate)
				out.PendingCancellations = append(out.PendingCancellations, api.PendingCancellation{
					CustomerID: c.ID, CustomerName: c.Name, ContractID: k.ID, Product: k.Product, Status: k.Status,
					EffectiveDate: eff, CancelledBy: k.CancelledBy, CancellationReason: k.CancellationReason,
					EarlyTerminationFeeRappen: k.EarlyTerminationFeeRappen,
					DaysLeft:                  int(parseDay(eff).Sub(today).Round(24*time.Hour).Hours() / 24),
				})
			}
		}
		for _, inv := range c.Invoices {
			if inv.Status != api.InvoiceTerminatedByProvider && slices.Contains(dunningStatuses, inv.Status) {
				out.DunningInvoicesCount++
			}
		}
	}
	slices.SortStableFunc(out.PendingCancellations, func(a, b api.PendingCancellation) int {
		return cmp.Or(cmp.Compare(a.EffectiveDate, b.EffectiveDate), cmp.Compare(a.ContractID, b.ContractID))
	})
	return out
}

// AdvanceLifecycle moves the lifecycle date forward by up to a year and
// processes every contract under notice whose effective date is reached:
// the contract is terminated, its devices are deprovisioned, a final
// settlement invoice is written, and a customer without a contract left is
// cancelled. Zero days processes what is due today.
func (e *Engine) AdvanceLifecycle(c Caller, req api.LifecycleAdvanceRequest) (api.LifecycleAdvanceResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if err := e.deskAgent(c); err != nil {
		return api.LifecycleAdvanceResult{}, err
	}
	if req.Days < 0 || req.Days > maxAdvanceDays {
		return api.LifecycleAdvanceResult{}, errf(api.ErrBadRequest, "days must be between 0 and 365")
	}
	p := advancePayload{meta: metaOf(c), Days: req.Days, ContractIDs: []string{}, CustomerIDs: []string{},
		Date: day(parseDay(e.st.LifecycleDate).AddDate(0, 0, req.Days))}
	for _, cu := range e.st.Customers {
		for _, k := range cu.Contracts {
			if underNotice(k.Status) && effectiveDate(k, e.st.LifecycleDate) <= p.Date {
				p.ContractIDs = append(p.ContractIDs, k.ID)
				if !slices.Contains(p.CustomerIDs, cu.ID) {
					p.CustomerIDs = append(p.CustomerIDs, cu.ID)
				}
			}
		}
	}
	if _, err := e.write(c, now, api.EventLifecycleAdvanced, p); err != nil {
		return api.LifecycleAdvanceResult{}, err
	}
	e.publish(now, api.EventLifecycleAdvanced, c, "", "", api.EdgeCRMAudit, len(p.ContractIDs) > 0)
	out := e.out
	res := api.LifecycleAdvanceResult{LifecycleDate: e.st.LifecycleDate, TerminatedContracts: []api.Contract{},
		DeprovisionedDevices: []api.Device{}, GeneratedInvoices: []api.Invoice{}}
	res.TerminatedContracts = append(res.TerminatedContracts, out.Contracts...)
	res.DeprovisionedDevices = append(res.DeprovisionedDevices, out.Devices...)
	res.GeneratedInvoices = append(res.GeneratedInvoices, out.Invoices...)
	return res, nil
}

// applyAdvance moves the lifecycle date and terminates the listed
// contracts. Retention offers that ran out give way to the list price.
func applyAdvance(st *State, p advancePayload, out *lifecycleOut) {
	previous := st.LifecycleDate
	st.LifecycleDate = p.Date
	cat := st.catalog()
	for _, c := range st.Customers {
		var due []*Contract
		for _, k := range c.Contracts {
			if slices.Contains(p.ContractIDs, k.ID) && underNotice(k.Status) {
				k.EffectiveDate = effectiveDate(k, previous)
				due = append(due, k)
				continue
			}
			if k.RetentionDiscountPercent > 0 && k.RetentionUntil != "" && k.RetentionUntil < p.Date {
				if prod, ok := cat.Product(k.Code); ok {
					k.MonthlyRappen = prod.MonthlyRappen
				}
				k.RetentionDiscountPercent = 0
			}
		}
		if len(due) > 0 {
			terminateContracts(st, c, due, p.Date, out)
		}
	}
}

// deviceKinds are the devices a contract kind runs on.
var deviceKinds = map[string][]string{"internet": {"router", "ont"}, "tv": {"tv_box"}, "mobile": {"sim"}}

// terminateContracts ends contracts of one customer: they are terminated,
// add-ons whose base subscription is gone end with it, the devices are
// deprovisioned, a final settlement invoice is written, and a customer
// without a contract in service is cancelled.
func terminateContracts(st *State, c *Customer, due []*Contract, today string, out *lifecycleOut) {
	if len(due) == 0 {
		return
	}
	cat := st.catalog()
	isAddOn := func(k *Contract) bool {
		p, ok := cat.Product(k.Code)
		return ok && p.Kind == KindAddOn
	}
	coreLeft := func(kind string) bool {
		return slices.ContainsFunc(c.Contracts, func(k *Contract) bool { return k.Kind == kind && inService(k.Status) && !isAddOn(k) })
	}
	for _, k := range due {
		k.Status = api.ContractStatusTerminated
		if k.EffectiveDate == "" {
			k.EffectiveDate = today
		}
	}
	// Add-ons cannot outlive the subscription they belong to.
	for _, base := range slices.Clone(due) {
		if isAddOn(base) || coreLeft(base.Kind) {
			continue
		}
		for _, k := range c.Contracts {
			if k.Kind == base.Kind && inService(k.Status) && isAddOn(k) {
				k.Status, k.EffectiveDate, k.EarlyTerminationFeeRappen = api.ContractStatusTerminated, base.EffectiveDate, 0
				k.CancelledBy, k.CancelledAt = base.CancelledBy, base.CancelledAt
				k.CancellationReason = "Ended with " + base.Product + " (" + base.ID + ")."
				due = append(due, k)
			}
		}
	}
	deprovision := func(d *Device) {
		if d.Status != api.DeviceStatusDeprovisioned {
			d.Status = api.DeviceStatusDeprovisioned
			out.Devices = append(out.Devices, d.Device)
		}
	}
	for _, k := range due {
		out.Contracts = append(out.Contracts, k.Contract)
		for _, d := range c.Devices {
			if d.ContractID == k.ID {
				deprovision(d)
			}
		}
		if !isAddOn(k) && !coreLeft(k.Kind) {
			for _, d := range c.Devices {
				if slices.Contains(deviceKinds[k.Kind], d.Kind) {
					deprovision(d)
				}
			}
		}
	}
	inv := finalInvoice(st, c, due)
	c.Invoices = slices.Insert(c.Invoices, 0, inv)
	out.Invoices = append(out.Invoices, *inv)
	if !slices.ContainsFunc(c.Contracts, func(k *Contract) bool { return inService(k.Status) }) {
		c.Status = api.CustomerStatusCancelled
	}
}

// finalInvoice writes the final settlement of terminated contracts: the
// closing month pro rata (a refund of the unused days when the month was
// already billed), the early termination fee, and the customer's credit
// balance set off against it.
func finalInvoice(st *State, c *Customer, ks []*Contract) *api.Invoice {
	num := strings.TrimPrefix(c.ID, "C-")
	last := ""
	for _, k := range ks {
		last = max(last, k.EffectiveDate)
	}
	period := last[:min(7, len(last))]
	var items []api.InvoiceLineItem
	for _, k := range ks {
		end := parseDay(k.EffectiveDate)
		days := int64(endOfMonth(end).Day())
		used := int64(end.Day())
		month := k.EffectiveDate[:min(7, len(k.EffectiveDate))]
		regular := "R-" + month + "-" + num
		switch billed := c.invoice(regular) != nil; {
		case billed && used < days:
			items = append(items, lineItem(fmt.Sprintf("Pro-rata refund %s (%d of %d days unused)", k.Product, days-used, days),
				-(k.MonthlyRappen*(days-used)/days), api.VATRateBps))
		case billed:
			items = append(items, api.InvoiceLineItem{Description: "Final month " + k.Product + ", billed in full on " + regular,
				Quantity: 1, VATRateBps: api.VATRateBps})
		default:
			items = append(items, lineItem(fmt.Sprintf("Closing charge %s (%d of %d days)", k.Product, used, days),
				k.MonthlyRappen*used/days, api.VATRateBps))
		}
		if k.EarlyTerminationFeeRappen > 0 {
			// A fee for leaving early is damages and carries no VAT.
			items = append(items, lineItem("Early termination fee "+k.Product, k.EarlyTerminationFeeRappen, 0))
		}
	}
	var sum int64
	for _, it := range items {
		sum += it.TotalRappen
	}
	switch {
	case sum > 0 && c.CreditRappen > 0:
		use := min(sum, c.CreditRappen)
		c.CreditRappen -= use
		items = append(items, lineItem("Customer credit balance", -use, api.VATRateBps))
		sum -= use
	case sum < 0:
		// A refund stays on the account as a credit balance.
		c.CreditRappen += -sum
		items = append(items, lineItem("Carried to the customer's credit balance", -sum, api.VATRateBps))
		sum = 0
	}
	status := api.InvoiceOpen
	if sum == 0 {
		status = api.InvoiceCredited
	}
	st.Counters[counterInvoice]++
	serial := st.Counters[counterInvoice]
	due := day(parseDay(last).AddDate(0, 0, finalInvoiceDueDays))
	return newInvoice(fmt.Sprintf("R-%s-%s-F%d", period, num, serial), c.ID, period, status, due, items, serial)
}
