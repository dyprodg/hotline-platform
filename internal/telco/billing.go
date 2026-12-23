package telco

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Billing: itemised invoices with Swiss VAT, payments and the dunning
// workflow. Every price includes VAT, so the VAT of an invoice is taken out
// of its total, never put on top.

// Bounds of a manual invoice.
const (
	maxInvoiceItems  = 20
	maxItemQuantity  = 1000
	maxItemRappen    = 1000000  // CHF 10'000 a unit
	maxInvoiceRappen = 10000000 // CHF 100'000 an invoice
)

// vatRates are the accepted rates in basis points: none (fees and damages),
// the reduced and the standard Swiss rate.
var vatRates = []int{0, 260, api.VATRateBps}

// dunningStatuses are the invoice states that keep a customer suspended.
var dunningStatuses = []string{
	api.InvoiceOverdue, api.InvoiceReminder1, api.InvoiceReminder2,
	api.InvoiceDunningSuspended, api.InvoiceTerminatedByProvider,
}

// lineItem builds a single position over an amount.
func lineItem(description string, rappen int64, vatBps int) api.InvoiceLineItem {
	return api.InvoiceLineItem{Description: description, Quantity: 1, UnitRappen: rappen, TotalRappen: rappen, VATRateBps: vatBps}
}

// quoteItems turns the lines of a price into invoice positions. Lines
// without an amount (free hardware) are left out.
func quoteItems(lines []api.QuoteLine) []api.InvoiceLineItem {
	items := []api.InvoiceLineItem{}
	for _, l := range lines {
		if l.MonthlyRappen != 0 {
			items = append(items, lineItem(l.Label, l.MonthlyRappen, api.VATRateBps))
		}
	}
	return items
}

// includedVAT is the VAT contained in a VAT-inclusive amount, rounded half
// away from zero: 8.1 % of CHF 108.10 is CHF 8.10.
func includedVAT(totalRappen int64, bps int) int64 {
	if bps <= 0 || totalRappen == 0 {
		return 0
	}
	num, den := totalRappen*int64(bps), int64(10000+bps)
	if num < 0 {
		return -((-num + den/2) / den)
	}
	return (num + den/2) / den
}

// IncludedVAT is includedVAT for the storefront: catalog prices already
// include VAT, so the share is taken out of a price, never put on top.
func IncludedVAT(totalRappen int64, bps int) int64 { return includedVAT(totalRappen, bps) }

// recalcInvoice derives the amount, the VAT and the subtotal from the
// positions. VAT is computed per rate on the sum of its positions.
func recalcInvoice(inv *api.Invoice) {
	byRate := map[int]int64{}
	var total int64
	for _, it := range inv.LineItems {
		byRate[it.VATRateBps] += it.TotalRappen
		total += it.TotalRappen
	}
	var vat int64
	for _, bps := range vatRates {
		vat += includedVAT(byRate[bps], bps)
	}
	// A credit can outweigh the taxed positions; the VAT never leaves [0, total].
	vat = max(0, min(vat, total))
	inv.AmountRappen, inv.VATRappen, inv.SubtotalRappen = total, vat, total-vat
}

// qrReference builds a synthetic 27-digit Swiss QR reference from the
// customer number, the period and a serial: 26 digits and the recursive
// modulo-10 check digit.
func qrReference(customerID, period string, serial int64) string {
	digits := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return r
			}
			return -1
		}, s)
	}
	body := fmt.Sprintf("%010s%06s%010d", digits(customerID), digits(period), serial)
	if len(body) > 26 {
		body = body[len(body)-26:]
	}
	table := [10]int{0, 9, 4, 6, 8, 2, 7, 1, 3, 5}
	carry := 0
	for _, r := range body {
		carry = table[(carry+int(r-'0'))%10]
	}
	return body + fmt.Sprint((10-carry)%10)
}

// newInvoice builds an invoice from its positions.
func newInvoice(id, customerID, period, status, due string, items []api.InvoiceLineItem, serial int64) *api.Invoice {
	inv := &api.Invoice{ID: id, CustomerID: customerID, Period: period, Status: status, DueDate: due,
		LineItems: items, QRReference: qrReference(customerID, period, serial), CreditorIBAN: api.CreditorIBAN}
	recalcInvoice(inv)
	return inv
}

// addDunningFee books the reminder fee of a dunning level. Reminder fees
// are damages, not a service, and carry no VAT.
func addDunningFee(inv *api.Invoice, level int) {
	fee := int64(api.DunningFee1Rappen)
	if level >= 2 {
		fee = api.DunningFee2Rappen
	}
	inv.LineItems = append(inv.LineItems, lineItem(fmt.Sprintf("Reminder fee, level %d", level), fee, 0))
	inv.DunningLevel, inv.DunningFeeRappen = level, inv.DunningFeeRappen+fee
	recalcInvoice(inv)
}

// discounted takes percent off a monthly price.
func discounted(rappen int64, percent int) int64 { return rappen * int64(100-percent) / 100 }

// nextDunning is the stage after a status, or false when dunning cannot go
// on from there.
func nextDunning(status string) (string, bool) {
	switch status {
	case api.InvoiceOpen:
		return api.InvoiceOverdue, true
	case api.InvoiceOverdue:
		return api.InvoiceReminder1, true
	case api.InvoiceReminder1:
		return api.InvoiceReminder2, true
	case api.InvoiceReminder2:
		return api.InvoiceDunningSuspended, true
	case api.InvoiceDunningSuspended:
		return api.InvoiceTerminatedByProvider, true
	}
	return "", false
}

// --- payloads -------------------------------------------------------------

type invoicePayload struct {
	meta
	CustomerID string       `json:"customer_id"`
	Invoice    *api.Invoice `json:"invoice"`
}

type invoiceItemPayload struct {
	meta
	CustomerID string              `json:"customer_id"`
	InvoiceID  string              `json:"invoice_id"`
	Item       api.InvoiceLineItem `json:"item"`
}

type paymentPayload struct {
	meta
	CustomerID string `json:"customer_id"`
	InvoiceID  string `json:"invoice_id"`
	Method     string `json:"method"`
	Reference  string `json:"reference,omitempty"`
}

type dunningPayload struct {
	meta
	CustomerID string `json:"customer_id"`
	InvoiceID  string `json:"invoice_id"`
	Status     string `json:"status"` // the stage reached
	Reason     string `json:"reason,omitempty"`
}

// --- operations -----------------------------------------------------------

// deskAgent checks that the caller is an active human agent: billing and
// master data are changed at the desk, never by the voice AI.
func (e *Engine) deskAgent(c Caller) error {
	a, err := e.agentFor(c)
	if err != nil {
		return err
	}
	if a.Suspended {
		return errf(api.ErrForbidden, "this agent profile is suspended")
	}
	if !isHuman(a) {
		return errf(api.ErrForbidden, "only a human agent may do this")
	}
	return nil
}

// cleanItem validates one position of a request and computes its total.
func cleanItem(it api.InvoiceLineItem) (api.InvoiceLineItem, error) {
	it.Description = clean(it.Description, 120)
	if it.Description == "" {
		return it, errf(api.ErrBadRequest, "every line item needs a description")
	}
	if it.Quantity == 0 {
		it.Quantity = 1
	}
	if it.Quantity < 1 || it.Quantity > maxItemQuantity {
		return it, errf(api.ErrBadRequest, "quantity must be between 1 and 1000")
	}
	if it.UnitRappen == 0 || it.UnitRappen > maxItemRappen || it.UnitRappen < -maxItemRappen {
		return it, errf(api.ErrBadRequest, "unit_rappen must be a non-zero amount up to CHF 10'000")
	}
	if it.VATRateBps == 0 && it.UnitRappen > 0 {
		it.VATRateBps = api.VATRateBps
	}
	if !slices.Contains(vatRates, it.VATRateBps) {
		return it, errf(api.ErrBadRequest, "vat_rate_bps must be 0, 260 or 810")
	}
	it.TotalRappen = it.Quantity * it.UnitRappen
	return it, nil
}

// validDate reports whether s is a calendar date in the given layout.
func validDate(layout, s string) bool {
	_, err := time.ParseInLocation(layout, s, Zurich)
	return err == nil
}

// CreateInvoice books a manual invoice from line items.
func (e *Engine) CreateInvoice(c Caller, customerID string, req api.InvoiceCreateRequest) (api.Invoice, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if err := e.deskAgent(c); err != nil {
		return api.Invoice{}, err
	}
	cu, err := e.customerFor(customerID)
	if err != nil {
		return api.Invoice{}, err
	}
	if !validDate("2006-01", req.Period) {
		return api.Invoice{}, errf(api.ErrBadRequest, "period must be YYYY-MM")
	}
	if !validDate(time.DateOnly, req.DueDate) {
		return api.Invoice{}, errf(api.ErrBadRequest, "due_date must be YYYY-MM-DD")
	}
	if len(req.LineItems) == 0 || len(req.LineItems) > maxInvoiceItems {
		return api.Invoice{}, errf(api.ErrBadRequest, "an invoice needs 1 to 20 line items")
	}
	items := make([]api.InvoiceLineItem, 0, len(req.LineItems))
	for _, it := range req.LineItems {
		it, err := cleanItem(it)
		if err != nil {
			return api.Invoice{}, err
		}
		items = append(items, it)
	}
	serial := e.st.Counters[counterInvoice] + 1
	id := fmt.Sprintf("R-%s-%s-M%d", req.Period, strings.TrimPrefix(cu.ID, "C-"), serial)
	inv := newInvoice(id, cu.ID, req.Period, api.InvoiceOpen, req.DueDate, items, serial)
	if inv.AmountRappen <= 0 || inv.AmountRappen > maxInvoiceRappen {
		return api.Invoice{}, errf(api.ErrBadRequest, "the invoice total must be above 0 and at most CHF 100'000")
	}
	if _, err := e.write(c, now, api.EventInvoiceCreated, invoicePayload{meta: metaOf(c), CustomerID: cu.ID, Invoice: inv}); err != nil {
		return api.Invoice{}, err
	}
	e.publish(now, api.EventInvoiceCreated, c, cu.ID, "", api.EdgeAgentCRM, false)
	return *cu.invoice(id), nil
}

// AddInvoiceItem adds a charge or a credit to an invoice that is still
// open, overdue or disputed and recalculates its totals.
func (e *Engine) AddInvoiceItem(c Caller, customerID, invoiceID string, item api.InvoiceLineItem) (api.Invoice, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if err := e.deskAgent(c); err != nil {
		return api.Invoice{}, err
	}
	cu, inv, err := e.invoiceFor(customerID, invoiceID)
	if err != nil {
		return api.Invoice{}, err
	}
	if !slices.Contains([]string{api.InvoiceOpen, api.InvoiceOverdue, api.InvoiceDisputed}, inv.Status) {
		return api.Invoice{}, errf(api.ErrConflict, "line items can only be added to an open, overdue or disputed invoice")
	}
	if len(inv.LineItems) >= maxInvoiceItems+10 {
		return api.Invoice{}, errf(api.ErrConflict, "the invoice has too many line items")
	}
	item, err = cleanItem(item)
	if err != nil {
		return api.Invoice{}, err
	}
	if total := inv.AmountRappen + item.TotalRappen; total < 0 || total > maxInvoiceRappen {
		return api.Invoice{}, errf(api.ErrBadRequest, "the credit exceeds the invoice, or the total exceeds CHF 100'000")
	}
	if _, err := e.write(c, now, api.EventInvoiceItemAdded, invoiceItemPayload{meta: metaOf(c), CustomerID: cu.ID, InvoiceID: inv.ID, Item: item}); err != nil {
		return api.Invoice{}, err
	}
	e.publish(now, api.EventInvoiceItemAdded, c, cu.ID, "", api.EdgeAgentCRM, false)
	return *inv, nil
}

// PayInvoice records a payment. A customer suspended by dunning who has no
// invoice left in dunning is active again, and so are their devices.
func (e *Engine) PayInvoice(c Caller, customerID, invoiceID string, req api.PaymentRequest) (api.Invoice, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if err := e.deskAgent(c); err != nil {
		return api.Invoice{}, err
	}
	cu, inv, err := e.invoiceFor(customerID, invoiceID)
	if err != nil {
		return api.Invoice{}, err
	}
	if !slices.Contains(api.PaymentMethods, req.Method) {
		return api.Invoice{}, errf(api.ErrBadRequest, "method must be qr_bill, lsv, card or twint")
	}
	if inv.Status == api.InvoicePaid || inv.Status == api.InvoiceCredited {
		return api.Invoice{}, errf(api.ErrConflict, "the invoice is already settled")
	}
	p := paymentPayload{meta: metaOf(c), CustomerID: cu.ID, InvoiceID: inv.ID, Method: req.Method, Reference: clean(req.Reference, 64)}
	if _, err := e.write(c, now, api.EventInvoicePaid, p); err != nil {
		return api.Invoice{}, err
	}
	e.publish(now, api.EventInvoicePaid, c, cu.ID, "", api.EdgeCRMAudit, false)
	return *inv, nil
}

// DunInvoice moves an invoice one dunning stage further: overdue, first
// reminder (CHF 20), second reminder (CHF 35), suspension of the customer
// and their devices, and at last termination by the provider.
func (e *Engine) DunInvoice(c Caller, customerID, invoiceID string, req api.DunningRequest) (api.Invoice, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	if err := e.deskAgent(c); err != nil {
		return api.Invoice{}, err
	}
	cu, inv, err := e.invoiceFor(customerID, invoiceID)
	if err != nil {
		return api.Invoice{}, err
	}
	next, ok := nextDunning(inv.Status)
	if !ok {
		return api.Invoice{}, errf(api.ErrConflict, "this invoice cannot be dunned: it is paid, credited, disputed or already terminated")
	}
	p := dunningPayload{meta: metaOf(c), CustomerID: cu.ID, InvoiceID: inv.ID, Status: next, Reason: clean(req.Reason, 300)}
	if _, err := e.write(c, now, api.EventInvoiceDunning, p); err != nil {
		return api.Invoice{}, err
	}
	e.publish(now, api.EventInvoiceDunning, c, cu.ID, "", api.EdgeCRMAudit, true)
	return *inv, nil
}

func (e *Engine) invoiceFor(customerID, invoiceID string) (*Customer, *api.Invoice, error) {
	cu, err := e.customerFor(customerID)
	if err != nil {
		return nil, nil, err
	}
	inv := cu.invoice(strings.ToUpper(strings.TrimSpace(invoiceID)))
	if inv == nil {
		return nil, nil, errf(api.ErrNotFound, "invoice not found for this customer")
	}
	return cu, inv, nil
}

// --- effects --------------------------------------------------------------

// applyPayment settles an invoice and lifts a dunning suspension that no
// longer has a cause.
func applyPayment(c *Customer, inv *api.Invoice, method, at string) {
	inv.Status, inv.PaidAt, inv.PaymentMethod = api.InvoicePaid, at, method
	if c.Status != api.CustomerStatusSuspended {
		return
	}
	if slices.ContainsFunc(c.Invoices, func(i *api.Invoice) bool { return slices.Contains(dunningStatuses, i.Status) }) {
		return
	}
	c.Status = api.CustomerStatusActive
	for _, d := range c.Devices {
		if d.Status != api.DeviceStatusSuspended {
			continue
		}
		d.Status, d.LastSeen = api.DeviceStatusOnline, at
		if len(d.Faults) > 0 {
			d.Status = "degraded"
		}
	}
}

// applyDunning carries out the stage an invoice reached.
func applyDunning(st *State, c *Customer, inv *api.Invoice, status, at string, out *lifecycleOut) {
	inv.Status = status
	switch status {
	case api.InvoiceReminder1:
		addDunningFee(inv, 1)
	case api.InvoiceReminder2:
		addDunningFee(inv, 2)
	case api.InvoiceDunningSuspended:
		inv.DunningLevel = 3
		c.Status = api.CustomerStatusSuspended
		for _, d := range c.Devices {
			if d.Status == api.DeviceStatusOnline || d.Status == "degraded" {
				d.Status = api.DeviceStatusSuspended
			}
		}
	case api.InvoiceTerminatedByProvider:
		inv.DunningLevel = 3
		var due []*Contract
		for _, k := range c.Contracts {
			if inService(k.Status) {
				k.CancelledBy, k.CancelledAt, k.EffectiveDate = api.CancelledByProvider, at, st.LifecycleDate
				k.CancellationReason, k.EarlyTerminationFeeRappen = "Terminated by the provider after the dunning process.", 0
				due = append(due, k)
			}
		}
		terminateContracts(st, c, due, st.LifecycleDate, out)
	}
}

// applyCredit sets a credit off against the customer's unpaid invoices,
// disputed ones first, and keeps the rest as a balance.
func applyCredit(c *Customer, amount int64, label string) {
	left := amount
	for _, want := range []string{api.InvoiceDisputed, api.InvoiceOverdue, api.InvoiceReminder1, api.InvoiceReminder2,
		api.InvoiceDunningSuspended, api.InvoiceOpen} {
		for _, inv := range c.Invoices {
			if left == 0 || inv.Status != want {
				continue
			}
			take := min(left, inv.AmountRappen)
			if take > 0 {
				inv.LineItems = append(inv.LineItems, lineItem(label, -take, api.VATRateBps))
				recalcInvoice(inv)
			}
			left -= take
			switch {
			case inv.AmountRappen == 0:
				inv.Status = api.InvoiceCredited
			case inv.Status == api.InvoiceDisputed:
				inv.Status = api.InvoiceOpen
			}
		}
	}
	c.CreditRappen += left
}
