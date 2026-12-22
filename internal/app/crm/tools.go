package crm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// prop is one input of a tool: a primitive with a description, optionally
// an enum. Schemas stay flat (no $ref, oneOf, anyOf, nesting, format or
// pattern) because providers behind ElevenLabs differ in what they accept.
type prop struct {
	Name, Type, Desc string
	Enum             []string
}

// toolArgs is the union of every tool's inputs. The schema decides which
// a tool takes.
type toolArgs struct {
	Query          string `json:"query"`
	CustomerID     string `json:"customer_id"`
	PostalCode     string `json:"postal_code"`
	BirthDate      string `json:"birth_date"`
	VerificationID string `json:"verification_id"`
	DeviceID       string `json:"device_id"`
	Action         string `json:"action"`
	Bundle         string `json:"bundle"`
	Options        string `json:"options"`
	Kind           string `json:"kind"`
	AmountRappen   int64  `json:"amount_rappen"`
	Target         string `json:"target"`
	Reason         string `json:"reason"`
	ChangeID       string `json:"change_id"`
	CaseID         string `json:"case_id"`
	Decision       string `json:"decision"`
	Limit          int    `json:"limit"`
	ContractID     string `json:"contract_id"`
	Mode           string `json:"mode"`
	OfferCode      string `json:"offer_code"`
}

// toolResult is what a tool answers: one sentence the voice agent can say,
// the data behind it, and the business outcome.
type toolResult struct {
	Outcome api.Outcome
	Say     string
	Data    any
}

type tool struct {
	Name        string
	Title       string
	Description string
	Props       []prop
	Required    []string
	Destructive bool
	run         func(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error)
	schema      *jsonschema.Schema
}

var (
	pCustomer     = prop{"customer_id", "string", "Customer number, for example C-1007.", nil}
	pVerification = prop{"verification_id", "string", "The verification_id returned by verify_customer_identity in this call.", nil}
	pDevice       = prop{"device_id", "string", "Device id from get_customer_overview, for example D-3001.", nil}
	pReason       = prop{"reason", "string", "Short reason in the caller's words.", nil}
	pContract     = prop{"contract_id", "string", "Contract id from get_customer_overview, for example K-2001.", nil}
	kinds         = func() []string {
		out := make([]string, len(api.ChangeKinds))
		for i, k := range api.ChangeKinds {
			out[i] = string(k)
		}
		return out
	}()
)

// toolList is the registry in the order of api.AllTools.
var toolList = []*tool{
	{Name: api.ToolFindCustomer, Title: "Find customer",
		Description: "Search customers by name, customer number, phone number or e-mail. Returns at most five matches without personal details.",
		Props:       []prop{{"query", "string", "Name, customer number, phone number or e-mail address the caller gave.", nil}},
		Required:    []string{"query"}, run: runFindCustomer},
	{Name: api.ToolVerifyCustomerIdentity, Title: "Verify caller",
		Description: "Verify the caller with postcode and date of birth before any customer-specific information or change. Returns a verification_id valid for 15 minutes; three misses lock the customer for 15 minutes.",
		Props: []prop{pCustomer, {"postal_code", "string", "Swiss postcode of the customer's address, four digits.", nil},
			{"birth_date", "string", "Date of birth as YYYY-MM-DD.", nil}},
		Required: []string{"customer_id", "postal_code", "birth_date"}, run: runVerify},
	{Name: api.ToolGetCustomerOverview, Title: "Customer overview",
		Description: "Contracts, Kombi bundle, devices with status, open level-2 cases and the invoice situation of a verified customer.",
		Props:       []prop{pCustomer, pVerification}, Required: []string{"customer_id", "verification_id"}, run: runOverview},
	{Name: api.ToolListInvoices, Title: "List invoices",
		Description: "The latest invoices of a verified customer, newest first, with amount and status (open, paid, overdue, disputed, credited).",
		Props:       []prop{pCustomer, pVerification, {"limit", "integer", "How many invoices, 1 to 6. Default 3.", nil}},
		Required:    []string{"customer_id", "verification_id"}, run: runInvoices},
	{Name: api.ToolRunDiagnostics, Title: "Run diagnostics",
		Description: "Check one device (router, TV-Box or SIM) remotely. Returns the checks, a fault code and the recommended fix.",
		Props:       []prop{pCustomer, pDevice, pVerification}, Required: []string{"customer_id", "device_id", "verification_id"}, run: runDiagnostics},
	{Name: api.ToolRunRemoteAction, Title: "Remote action",
		Description: "Restart the router, reset the TV-Box or move the Wi-Fi to a free channel. Tell the caller first: the service is down for about three minutes.",
		Props: []prop{pCustomer, pDevice, {"action", "string", "What to do.", []string{api.ActionRebootRouter, api.ActionResetTVBox, api.ActionOptimizeWiFi}},
			pVerification},
		Required: []string{"customer_id", "device_id", "action", "verification_id"}, Destructive: true, run: runAction},
	{Name: api.ToolQuoteBundle, Title: "Quote bundle",
		Description: "Price a Kombi bundle or extra options for a verified customer. Changes nothing.",
		Props: []prop{pCustomer, {"bundle", "string", "Target bundle; none prices only the options.", []string{telco.BundleNone, telco.BundleDuo, telco.BundleTrio, telco.BundleQuattro}},
			{"options", "string", "Comma-separated product codes to add or switch to, for example tv_basic,landline. May be empty.", nil},
			pVerification},
		Required: []string{"customer_id", "bundle", "verification_id"}, run: runQuote},
	{Name: api.ToolRequestChange, Title: "Request change",
		Description: "Ask for a credit, plan change, option, SIM swap, cancellation or technician visit. Never commits: the answer is a draft to confirm with confirm_change, an escalation to level 2, or a denial, with the policy trace.",
		Props: []prop{pCustomer, {"kind", "string", "What the customer wants.", kinds},
			{"amount_rappen", "integer", "Credits: amount in Rappen (CHF x 100, so 2500 is CHF 25). Plan changes: optional monthly retention discount in Rappen. Otherwise 0.", nil},
			{"target", "string", "plan_change and add_option: product code. sim_swap: SIM device id. cancellation: contract id. Otherwise empty.", nil},
			pReason, pVerification},
		Required: []string{"customer_id", "kind", "reason", "verification_id"}, run: runRequestChange},
	{Name: api.ToolConfirmChange, Title: "Confirm change",
		Description: "Commit a draft after the caller agreed to its summary. Only the agent who drafted it can confirm, within 15 minutes. Returns a receipt number.",
		Props:       []prop{{"change_id", "string", "The draft id, for example CHG-000123.", nil}},
		Required:    []string{"change_id"}, Destructive: true, run: runConfirm},
	{Name: api.ToolEscalateCase, Title: "Escalate to level 2",
		Description: "Hand a request to a level-2 specialist on purpose, for example when the caller disputes a decision. Returns the case id to tell the caller.",
		Props: []prop{pCustomer, {"kind", "string", "What the customer wants.", kinds},
			{"amount_rappen", "integer", "Amount in Rappen for credits, otherwise 0.", nil},
			{"target", "string", "Product code, SIM device id or contract id where the kind needs one, otherwise empty.", nil},
			pReason, pVerification},
		Required: []string{"customer_id", "kind", "reason", "verification_id"}, run: runEscalate},
	{Name: api.ToolGetCase, Title: "Get case",
		Description: "Status, summary, evidence and policy trace of one level-2 case.",
		Props:       []prop{{"case_id", "string", "Case id, for example L2-0004.", nil}},
		Required:    []string{"case_id"}, run: runGetCase},
	{Name: api.ToolListL2Queue, Title: "Level-2 queue",
		Description: "Cases waiting for a level-2 decision, most urgent first, optionally for one customer.",
		Props:       []prop{{"customer_id", "string", "Only this customer's cases; empty for all.", nil}},
		run:         runQueue},
	{Name: api.ToolDecideCase, Title: "Decide case",
		Description: "Approve or reject a level-2 case. Four-eyes rule: the requester cannot decide; the voice AI may approve credits up to CHF 100 only and never a SIM swap, cancellation or optical dispatch.",
		Props: []prop{{"case_id", "string", "Case id, for example L2-0004.", nil},
			{"decision", "string", "approve or reject.", []string{api.DecisionApprove, api.DecisionReject}}, pReason},
		Required: []string{"case_id", "decision", "reason"}, Destructive: true, run: runDecide},
	{Name: api.ToolGetMyPolicy, Title: "My limits",
		Description: "What this agent may do: credit and discount limits, allowed changes, whether it may decide cases.",
		run:         runMyPolicy},
	{Name: api.ToolListCatalog, Title: "List catalog",
		Description: "Products on sale with monthly prices, the Kombi bundles and the retention offers. Needs no customer.",
		Props:       []prop{{"kind", "string", "Only products of this kind; all lists every subscription and option, hardware the devices. Default all.", catalogKinds}},
		run:         runListCatalog},
	{Name: api.ToolCheckFiberAvailability, Title: "Check fibre availability",
		Description: "Which internet products reach a Swiss postcode: Fiber 10G, Fiber 1G or 5G Home only, with the recommended product. Use before selling internet or when a customer moves.",
		Props:       []prop{{"postal_code", "string", "Swiss postcode of the address, four digits.", nil}},
		Required:    []string{"postal_code"}, run: runCoverage},
	{Name: api.ToolGetCustomerTimeline, Title: "Customer timeline",
		Description: "The latest events of a verified customer, newest first: changes, cases, cancellations, payments and dunning.",
		Props:       []prop{pCustomer, pVerification, {"limit", "integer", "How many events, 1 to 10. Default 5.", nil}},
		Required:    []string{"customer_id", "verification_id"}, run: runTimeline},
	{Name: api.ToolScheduleCancellation, Title: "Schedule cancellation",
		Description: "Put one contract of a verified customer under notice. ordinary ends at the end of the minimum term and notice period without a fee; extraordinary ends in 14 days and may cost an early termination fee. Returns the effective date and the fee to tell the caller. Nothing ends yet: apply_retention_offer can take it back.",
		Props: []prop{pCustomer, pContract, {"mode", "string", "How the customer cancels.", []string{api.CancelOrdinary, api.CancelExtraordinary}},
			pReason, pVerification},
		Required: []string{"customer_id", "contract_id", "mode", "reason", "verification_id"}, Destructive: true, run: runScheduleCancellation},
	{Name: api.ToolApplyRetentionOffer, Title: "Apply retention offer",
		Description: "Keep a customer who gave notice: the contract under notice is active again with a retention offer from list_catalog. The voice agent may only apply offers within its discount limit.",
		Props: []prop{pCustomer, pContract, {"offer_code", "string", "Code of the retention offer, for example ret_15_6m.", nil},
			pReason, pVerification},
		Required: []string{"customer_id", "contract_id", "offer_code", "reason", "verification_id"}, run: runApplyRetention},
}

// catalogKinds are the filters of list_catalog.
var catalogKinds = []string{"all", string(telco.KindMobile), string(telco.KindInternet), string(telco.KindTV),
	string(telco.KindLandline), string(telco.KindAddOn), string(telco.KindHardware)}

var toolsByName = func() map[string]*tool {
	m := map[string]*tool{}
	for _, t := range toolList {
		m[t.Name] = t
	}
	return m
}()

// inputSchema is the schema tools/list publishes.
func (t *tool) inputSchema() map[string]any {
	props := map[string]any{}
	for _, p := range t.Props {
		s := map[string]any{"type": p.Type, "description": p.Desc}
		if len(p.Enum) > 0 {
			s["enum"] = p.Enum
		}
		props[p.Name] = s
	}
	s := map[string]any{"type": "object", "properties": props}
	if len(t.Required) > 0 {
		s["required"] = t.Required
	}
	return s
}

// descriptor is the tools/list entry.
func (t *tool) descriptor() map[string]any {
	return map[string]any{
		"name":        t.Name,
		"title":       t.Title,
		"description": t.Description,
		"inputSchema": t.inputSchema(),
		"annotations": map[string]any{
			"title":           t.Title,
			"readOnlyHint":    slices.Contains(api.ReadOnlyTools, t.Name),
			"destructiveHint": t.Destructive,
			"idempotentHint":  slices.Contains(api.ReadOnlyTools, t.Name),
			"openWorldHint":   false,
		},
	}
}

// compileSchemas compiles each published schema, made strict with
// additionalProperties: false, so tools/list and validation cannot drift.
func compileSchemas() error {
	c := jsonschema.NewCompiler()
	for _, t := range toolList {
		s := t.inputSchema()
		s["additionalProperties"] = false
		b, err := json.Marshal(s)
		if err != nil {
			return err
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
		if err != nil {
			return err
		}
		url := "https://hotline.invalid/mcp/" + t.Name + ".json"
		if err := c.AddResource(url, doc); err != nil {
			return err
		}
		if t.schema, err = c.Compile(url); err != nil {
			return fmt.Errorf("tool %s: %w", t.Name, err)
		}
	}
	return nil
}

func init() {
	if err := compileSchemas(); err != nil {
		panic(err) // static schemas; a test covers them
	}
}

// --- tool implementations -------------------------------------------------

func runFindCustomer(e *telco.Engine, _ telco.Caller, a toolArgs) (toolResult, error) {
	q := strings.TrimSpace(a.Query)
	if len([]rune(q)) < 2 {
		return toolResult{}, errInput("query needs at least two characters")
	}
	type hit struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		City     string `json:"city"`
		Segment  string `json:"segment"`
		Language string `json:"language"`
	}
	hits := []hit{}
	for _, c := range e.Customers(q, 5) {
		hits = append(hits, hit{c.ID, c.Name, c.City, c.Segment, c.Language})
	}
	say := "No customer matches; ask for the customer number or the phone number."
	switch len(hits) {
	case 0:
	case 1:
		say = fmt.Sprintf("I found %s in %s, customer %s.", hits[0].Name, hits[0].City, hits[0].ID)
	default:
		say = fmt.Sprintf("%d customers match; ask for the city or customer number to pick one.", len(hits))
	}
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: map[string]any{"customers": hits}}, nil
}

func runVerify(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	res, err := e.Verify(c, a.CustomerID, a.PostalCode, a.BirthDate)
	if err != nil {
		return toolResult{}, err
	}
	var say string
	switch res.Outcome {
	case api.OutcomeOK:
		say = fmt.Sprintf("The caller is verified for %s until %s; pass verification_id %s to the next tools.",
			res.CustomerID, clock(res.ExpiresAt), res.VerificationID)
	case api.OutcomeDenied:
		say = "Verification is locked for 15 minutes after three failed attempts; offer a call back."
	default:
		say = "The details do not match. Ask once more; after three misses the account is locked for 15 minutes."
	}
	return toolResult{Outcome: res.Outcome, Say: say, Data: res}, nil
}

// clock shows the time of day of a timestamp, "10:15".
func clock(ts string) string {
	if len(ts) >= 16 {
		return ts[11:16]
	}
	return ts
}

func runOverview(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	ov, err := e.Overview(c, a.CustomerID, a.VerificationID)
	if err != nil {
		return toolResult{}, err
	}
	type contract struct {
		ID            string `json:"id"`
		Product       string `json:"product"`
		Kind          string `json:"kind"`
		Status        string `json:"status"`
		MonthlyRappen int64  `json:"monthly_rappen"`
	}
	type device struct {
		ID     string `json:"id"`
		Kind   string `json:"kind"`
		Model  string `json:"model"`
		Status string `json:"status"`
	}
	type kase struct {
		ID     string `json:"id"`
		Kind   string `json:"kind"`
		Status string `json:"status"`
	}
	data := struct {
		Customer  map[string]string `json:"customer"`
		Bundle    string            `json:"bundle"`
		Monthly   int64             `json:"monthly_rappen"`
		Contracts []contract        `json:"contracts"`
		Devices   []device          `json:"devices"`
		OpenCases []kase            `json:"open_cases"`
		Invoices  map[string]int64  `json:"invoices"`
	}{
		Customer: map[string]string{"id": ov.Customer.ID, "name": ov.Customer.Name, "city": ov.Customer.City,
			"segment": ov.Customer.Segment, "language": ov.Customer.Language, "status": ov.Customer.Status},
		Bundle: "none", Contracts: []contract{}, Devices: []device{}, OpenCases: []kase{}, Invoices: map[string]int64{},
	}
	for _, k := range ov.Contracts {
		data.Contracts = append(data.Contracts, contract{k.ID, k.Product, k.Kind, k.Status, k.MonthlyRappen})
		if k.Status == "active" {
			data.Monthly += k.MonthlyRappen
		}
	}
	if ov.Bundle != nil {
		data.Bundle, data.Monthly = ov.Bundle.Name, ov.Bundle.MonthlyRappen
	}
	degraded := 0
	for _, d := range ov.Devices {
		data.Devices = append(data.Devices, device{d.ID, d.Kind, d.Model, d.Status})
		if d.Status != "online" {
			degraded++
		}
	}
	for _, cs := range ov.OpenCases {
		data.OpenCases = append(data.OpenCases, kase{cs.ID, string(cs.Kind), cs.Status})
	}
	for _, inv := range ov.Invoices {
		data.Invoices[inv.Status]++
	}
	say := fmt.Sprintf("%s has %s with %d contracts at %s a month; %d of %d devices need attention; %d level-2 cases are open.",
		ov.Customer.Name, bundleWords(data.Bundle), len(ov.Contracts), telco.CHF(data.Monthly), degraded, len(ov.Devices), len(ov.OpenCases))
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: data}, nil
}

func bundleWords(b string) string {
	if b == "none" {
		return "no Kombi bundle"
	}
	return b
}

func runInvoices(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	limit := a.Limit
	if limit <= 0 {
		limit = 3
	}
	all, err := e.Invoices(c, a.CustomerID, a.VerificationID, min(limit, 6))
	if err != nil {
		return toolResult{}, err
	}
	// A voice turn stays short: the head of each invoice, not its positions.
	type brief struct {
		ID           string `json:"id"`
		CustomerID   string `json:"customer_id"`
		Period       string `json:"period"`
		AmountRappen int64  `json:"amount_rappen"`
		Status       string `json:"status"`
		DueDate      string `json:"due_date"`
	}
	inv := make([]brief, 0, len(all))
	for _, i := range all {
		inv = append(inv, brief{i.ID, i.CustomerID, i.Period, i.AmountRappen, i.Status, i.DueDate})
	}
	say := "There are no invoices."
	if len(inv) > 0 {
		say = fmt.Sprintf("%d invoices; the latest, %s for %s, is %s.", len(inv), inv[0].ID, telco.CHF(inv[0].AmountRappen), inv[0].Status)
		for _, i := range inv {
			if i.Status != api.InvoiceOpen && i.Status != api.InvoicePaid && i.Status != api.InvoiceCredited {
				say += fmt.Sprintf(" %s for %s is %s.", i.ID, telco.CHF(i.AmountRappen), i.Status)
			}
		}
	}
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: map[string]any{"invoices": inv}}, nil
}

func runDiagnostics(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	res, err := e.Diagnostics(c, a.CustomerID, a.DeviceID, a.VerificationID)
	if err != nil {
		return toolResult{}, err
	}
	say := fmt.Sprintf("Device %s is %s; every check passed.", res.DeviceID, res.Status)
	if res.Fault != "" {
		say = fmt.Sprintf("Device %s is %s with fault %s; recommended fix: %s.", res.DeviceID, res.Status, res.Fault, res.RecommendedAction)
	}
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: res}, nil
}

func runAction(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	res, err := e.RemoteAction(c, a.CustomerID, a.DeviceID, api.RemoteActionRequest{Action: a.Action, VerificationID: a.VerificationID})
	if err != nil {
		return toolResult{}, err
	}
	return toolResult{Outcome: res.Outcome, Say: res.Message, Data: res}, nil
}

func runQuote(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	var opts []string
	for o := range strings.SplitSeq(a.Options, ",") {
		if o = strings.TrimSpace(o); o != "" {
			opts = append(opts, o)
		}
	}
	q, err := e.Quote(c, api.QuoteRequest{CustomerID: a.CustomerID, Bundle: a.Bundle, Options: opts}, a.VerificationID)
	if err != nil {
		return toolResult{}, err
	}
	say := fmt.Sprintf("With %s the customer would pay %s a month and %s once; the offer is valid until %s.",
		bundleWords(q.Bundle), telco.CHF(q.MonthlyRappen), telco.CHF(q.OneOffRappen), q.ValidUntil)
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: q}, nil
}

func changeRequest(a toolArgs) api.ChangeRequest {
	return api.ChangeRequest{CustomerID: a.CustomerID, Kind: api.ChangeKind(a.Kind), AmountRappen: a.AmountRappen,
		Target: a.Target, Reason: a.Reason, VerificationID: a.VerificationID}
}

func draftResult(d api.ChangeDraft) toolResult {
	var say string
	switch d.Outcome {
	case api.OutcomeDraft:
		say = fmt.Sprintf("Draft %s is ready: %s Read it to the caller, then call confirm_change before %s.", d.ID, d.Summary, clock(d.ExpiresAt))
	case api.OutcomeEscalated:
		say = fmt.Sprintf("I passed this to a level-2 specialist as case %s; tell the caller the case number.", d.CaseID)
	case api.OutcomeVerificationRequired:
		say = "I need to verify the caller first: ask for postcode and date of birth."
	default:
		say = "This is not possible: " + d.Summary
	}
	return toolResult{Outcome: d.Outcome, Say: say, Data: d}
}

func runRequestChange(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	d, err := e.RequestChange(c, changeRequest(a), false)
	if err != nil {
		return toolResult{}, err
	}
	return draftResult(d), nil
}

func runEscalate(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	d, err := e.RequestChange(c, changeRequest(a), true)
	if err != nil {
		return toolResult{}, err
	}
	return draftResult(d), nil
}

func runConfirm(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	r, err := e.Confirm(c, a.ChangeID)
	if err != nil {
		return toolResult{}, err
	}
	return toolResult{Outcome: api.OutcomeConfirmed, Say: fmt.Sprintf("Done, receipt %s: %s", r.ID, r.Summary), Data: r}, nil
}

func runGetCase(e *telco.Engine, _ telco.Caller, a toolArgs) (toolResult, error) {
	cs, err := e.Case(a.CaseID)
	if err != nil {
		return toolResult{}, err
	}
	say := fmt.Sprintf("Case %s (%s) is %s: %s", cs.ID, cs.Kind, cs.Status, cs.Summary)
	if cs.Status == api.CaseStatusPendingL2 {
		say += fmt.Sprintf(" Due at %s.", clock(cs.DueAt))
	}
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: cs}, nil
}

func runQueue(e *telco.Engine, _ telco.Caller, a toolArgs) (toolResult, error) {
	cases := e.Cases(api.CaseStatusPendingL2, a.CustomerID, 10)
	type brief struct {
		ID           string         `json:"id"`
		CustomerID   string         `json:"customer_id"`
		Kind         api.ChangeKind `json:"kind"`
		AmountRappen int64          `json:"amount_rappen,omitempty"`
		RequestedBy  string         `json:"requested_by"`
		DueAt        string         `json:"due_at"`
	}
	out := []brief{}
	for _, cs := range cases {
		out = append(out, brief{cs.ID, cs.CustomerID, cs.Kind, cs.AmountRappen, cs.RequestedBy, cs.DueAt})
	}
	say := "No case is waiting for level 2."
	if len(out) > 0 {
		waiting := fmt.Sprintf("%d cases wait", len(out))
		if len(out) == 1 {
			waiting = "1 case waits"
		}
		say = fmt.Sprintf("%s for level 2; the most urgent is %s (%s for %s), due at %s.",
			waiting, out[0].ID, out[0].Kind, out[0].CustomerID, clock(out[0].DueAt))
	}
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: map[string]any{"cases": out}}, nil
}

func runDecide(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	res, err := e.Decide(c, a.CaseID, api.DecisionRequest{Decision: a.Decision, Reason: a.Reason})
	if err != nil {
		return toolResult{}, err
	}
	data := map[string]any{"case_id": res.Case.ID, "status": res.Case.Status, "kind": res.Case.Kind, "trace": res.Trace}
	var say string
	switch res.Outcome {
	case api.OutcomeApproved:
		say = fmt.Sprintf("Case %s is approved and carried out.", res.Case.ID)
	case api.OutcomeRejected:
		say = fmt.Sprintf("Case %s is rejected.", res.Case.ID)
	default:
		data["reason"] = res.Reason
		say = fmt.Sprintf("I may not decide case %s: %s; it stays in the queue for a human specialist.", res.Case.ID, res.Reason)
	}
	return toolResult{Outcome: res.Outcome, Say: say, Data: data}, nil
}

func runMyPolicy(e *telco.Engine, c telco.Caller, _ toolArgs) (toolResult, error) {
	a, ok := e.Agent(c.Agent)
	if !ok {
		return toolResult{}, errInput("unknown agent")
	}
	allowed := make([]string, len(a.Policy.AllowedChanges))
	for i, k := range a.Policy.AllowedChanges {
		allowed[i] = string(k)
	}
	decide := "may not"
	if a.Policy.CanDecideCases {
		decide = "may"
	}
	say := fmt.Sprintf("I may grant credits up to %s and discounts up to %d percent, request %s on my own, and I %s decide level-2 cases.",
		telco.CHF(a.Policy.MaxCreditRappen), a.Policy.MaxDiscountPercent, strings.Join(allowed, ", "), decide)
	if a.Suspended {
		say = "This agent profile is suspended by a supervisor; hand the caller to a human."
	}
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: map[string]any{
		"agent_id": a.ID, "role": a.Role, "suspended": a.Suspended, "policy": a.Policy}}, nil
}

func runListCatalog(e *telco.Engine, _ telco.Caller, a toolArgs) (toolResult, error) {
	cat := e.Catalog()
	type product struct {
		Code          string `json:"code"`
		Name          string `json:"name"`
		Kind          string `json:"kind"`
		MonthlyRappen int64  `json:"monthly_rappen"`
		OneOffRappen  int64  `json:"one_off_rappen,omitempty"`
	}
	type bundle struct {
		Code           string `json:"code"`
		Name           string `json:"name"`
		DiscountRappen int64  `json:"discount_rappen"`
	}
	type offer struct {
		Code            string `json:"code"`
		Name            string `json:"name"`
		DiscountPercent int    `json:"discount_percent"`
		DurationMonths  int    `json:"duration_months"`
	}
	data := struct {
		Products              []product `json:"products"`
		Bundles               []bundle  `json:"bundles"`
		RetentionOffers       []offer   `json:"retention_offers"`
		FamilyDiscountPercent int       `json:"family_discount_percent"`
	}{Products: []product{}, Bundles: []bundle{}, RetentionOffers: []offer{}, FamilyDiscountPercent: cat.FamilyDiscountPercent}
	for _, p := range cat.Products {
		// Hardware comes with its subscription; it is listed on request only.
		every := (a.Kind == "" || a.Kind == "all") && p.Kind != telco.KindHardware
		if p.Active && (every || a.Kind == string(p.Kind)) {
			data.Products = append(data.Products, product{p.Code, p.Name, string(p.Kind), p.MonthlyRappen, p.OneOffRappen})
		}
	}
	for _, b := range cat.Bundles {
		data.Bundles = append(data.Bundles, bundle{b.Code, b.Name, b.DiscountRappen})
	}
	for _, o := range cat.RetentionOffers {
		if o.Active {
			data.RetentionOffers = append(data.RetentionOffers, offer{o.Code, o.Name, o.DiscountPercent, o.DurationMonths})
		}
	}
	say := fmt.Sprintf("%d products are on sale, with %d Kombi bundles and %d retention offers; every further mobile plan costs %d percent less.",
		len(data.Products), len(data.Bundles), len(data.RetentionOffers), data.FamilyDiscountPercent)
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: data}, nil
}

func runCoverage(_ *telco.Engine, _ telco.Caller, a toolArgs) (toolResult, error) {
	cov, err := telco.CheckCoverage(a.PostalCode)
	if err != nil {
		return toolResult{}, err
	}
	say := fmt.Sprintf("At %s %s: %s The recommended product is %s.", cov.PostalCode, cov.City, cov.Note, cov.RecommendedProduct)
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: cov}, nil
}

func runTimeline(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	limit := a.Limit
	if limit <= 0 {
		limit = 5
	}
	events, err := e.Timeline(c, a.CustomerID, a.VerificationID, min(limit, 10), true)
	if err != nil {
		return toolResult{}, err
	}
	type brief struct {
		TS      string        `json:"ts"`
		Kind    api.EventKind `json:"kind"`
		Summary string        `json:"summary"`
	}
	out := make([]brief, 0, len(events))
	for _, ev := range events {
		summary := ev.Summary
		if r := []rune(summary); len(r) > 110 {
			summary = string(r[:110]) + "…"
		}
		out = append(out, brief{ev.TS, ev.Kind, summary})
	}
	say := "There is no history for this customer yet."
	if len(out) > 0 {
		say = fmt.Sprintf("%d recent events; the latest on %s: %s", len(out), out[0].TS[:min(10, len(out[0].TS))], out[0].Summary)
	}
	return toolResult{Outcome: api.OutcomeOK, Say: say, Data: map[string]any{"events": out}}, nil
}

// contractResult renders a cancellation or a retention for the voice agent.
func contractResult(res api.ContractResult) toolResult {
	k := res.Contract
	data := map[string]any{"contract_id": k.ID, "product": k.Product, "status": k.Status, "monthly_rappen": k.MonthlyRappen,
		"trace": res.Trace}
	if k.EffectiveDate != "" {
		data["effective_date"] = k.EffectiveDate
		data["early_termination_fee_rappen"] = k.EarlyTerminationFeeRappen
	}
	if k.RetentionOfferCode != "" {
		data["retention_offer_code"], data["retention_until"] = k.RetentionOfferCode, k.RetentionUntil
	}
	say := res.Message
	switch res.Outcome {
	case api.OutcomeOK:
	case api.OutcomeVerificationRequired:
		say = "I need to verify the caller first: ask for postcode and date of birth."
	default:
		data["reason"] = res.Message
		say = "This is not possible: " + res.Message + "."
	}
	return toolResult{Outcome: res.Outcome, Say: say, Data: data}
}

func runScheduleCancellation(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	res, err := e.CancelContract(c, a.CustomerID, a.ContractID, api.CancellationRequest{Mode: a.Mode, Reason: a.Reason, VerificationID: a.VerificationID})
	if err != nil {
		return toolResult{}, err
	}
	return contractResult(res), nil
}

func runApplyRetention(e *telco.Engine, c telco.Caller, a toolArgs) (toolResult, error) {
	res, err := e.RetainContract(c, a.CustomerID, a.ContractID, api.RetentionRequest{OfferCode: a.OfferCode, Reason: a.Reason, VerificationID: a.VerificationID})
	if err != nil {
		return toolResult{}, err
	}
	return contractResult(res), nil
}
