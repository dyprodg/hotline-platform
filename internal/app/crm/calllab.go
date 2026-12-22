package crm

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Call Lab plays a scripted call against a fresh clone of the seed: real
// JSON-RPC tools/call messages through the same MCP code path the voice
// agents use, with a step clock and counting tokens, so a scenario gives
// the same transcript every time and never touches the shared state. Its
// events still go to the live event stream, so the flow view lights up.

// CallLabTVBoxFreeze is a sixth scenario beyond the five of the contract.
const CallLabTVBoxFreeze = "tv_box_freeze"

// labScenarios are the scenarios Call Lab plays, contract ones first.
var labScenarios = append(slices.Clone(api.CallLabScenarios), CallLabTVBoxFreeze)

// labStep is the clock step between two operations of a run.
const labStep = 7 * time.Second

// rpcExchange is one request and its answer, as sent on the wire.
type rpcExchange struct {
	Agent    string          `json:"agent"`
	Request  json.RawMessage `json:"request"`
	Response json.RawMessage `json:"response"`
}

type labRun struct {
	mcp       *mcpServer
	scenario  string
	steps     []api.CallLabStep
	exchanges []rpcExchange
	outcome   api.Outcome
	ver       map[string]string // agent -> verification id
	err       error
}

// runCallLab plays one scenario.
func (s *Service) runCallLab(scenario string) (api.CallLabRunResult, []rpcExchange, error) {
	if !slices.Contains(labScenarios, scenario) {
		return api.CallLabRunResult{}, nil, errInput("unknown scenario")
	}
	fork := s.labBase.Clone(telco.Options{
		Clock:  telco.NewStepClock(telco.SeedTime, labStep),
		Tokens: telco.NewSequentialTokens("LAB"),
		Hub:    s.eng.Hub(),
	})
	r := &labRun{mcp: newMCPServer(fork, nil), scenario: scenario, outcome: api.OutcomeOK, ver: map[string]string{}}
	scripts[scenario](r)
	if r.err != nil {
		return api.CallLabRunResult{}, nil, r.err
	}
	return api.CallLabRunResult{Scenario: scenario, Outcome: r.outcome, Steps: r.steps}, r.exchanges, nil
}

func (s *Service) callLab(w http.ResponseWriter, r *http.Request) {
	var req api.CallLabRunRequest
	if !decode(w, r, &req) {
		return
	}
	if !slices.Contains(labScenarios, req.Scenario) {
		writeError(w, http.StatusBadRequest, api.ErrBadRequest, "unknown scenario")
		return
	}
	select {
	case s.labSlots <- struct{}{}:
		defer func() { <-s.labSlots }()
	default:
		writeError(w, http.StatusTooManyRequests, api.ErrRateLimited, "Call Lab is busy; try again in a second")
		return
	}
	res, _, err := s.runCallLab(req.Scenario)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// edgeOf is the flow edge a tool call of an agent travels on.
func edgeOf(agent string) api.EdgeID {
	if agent == telco.AgentAIL1 {
		return api.EdgeAIL1MCP
	}
	return api.EdgeL2CRM
}

func (r *labRun) say(actor, text string) {
	edge := api.EdgeCallerIVR
	switch actor {
	case "caller":
	case telco.AgentAIL1:
		edge = api.EdgeQueueAgent
	default:
		edge = api.EdgeL2CRM
	}
	r.steps = append(r.steps, api.CallLabStep{Seq: len(r.steps) + 1, Actor: actor, Edge: edge, Say: text})
}

// call sends one tools/call and returns its structuredContent.
func (r *labRun) call(agent, tool string, args map[string]any) map[string]any {
	if r.err != nil {
		return map[string]any{}
	}
	if v, ok := r.ver[agent]; ok && slices.ContainsFunc(toolsByName[tool].Props, func(p prop) bool { return p.Name == "verification_id" }) {
		args["verification_id"] = v
	}
	argBytes, _ := json.Marshal(args)
	req, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": len(r.exchanges) + 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": json.RawMessage(argBytes),
			"_meta": map[string]any{"conversation_id": "calllab-" + r.scenario}},
	})
	resp, _ := r.mcp.handle(agent, "", req)
	respBytes, _ := json.Marshal(resp)
	r.exchanges = append(r.exchanges, rpcExchange{Agent: agent, Request: req, Response: respBytes})
	res, ok := resp.Result.(*callResult)
	if resp.Error != nil || !ok || res.IsError {
		r.err = fmt.Errorf("call lab %s: %s failed", r.scenario, tool)
		return map[string]any{}
	}
	data := res.StructuredContent
	if id, ok := data["verification_id"].(string); ok && tool == api.ToolVerifyCustomerIdentity {
		r.ver[agent] = id
	}
	step := api.CallLabStep{Seq: len(r.steps) + 1, Actor: agent, Edge: edgeOf(agent), Tool: tool, Request: argBytes}
	step.Response, _ = json.Marshal(data)
	if t, ok := data["trace"]; ok {
		b, _ := json.Marshal(t)
		_ = json.Unmarshal(b, &step.Trace)
	}
	out, _ := data["outcome"].(string)
	switch {
	case out == string(api.OutcomeEscalated):
		step.Edge = api.EdgeCRML2
	case tool == api.ToolConfirmChange:
		step.Edge = api.EdgeCRMAudit
	}
	r.steps = append(r.steps, step)
	switch api.Outcome(out) {
	case api.OutcomeOK, "":
	default:
		r.outcome = api.Outcome(out)
	}
	return data
}

// str reads a string field of a tool answer.
func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// deviceOf finds a seed device of a customer by kind.
func deviceOf(customer, kind string) string {
	for _, c := range telco.Seed().Customers {
		if c.ID != customer {
			continue
		}
		for _, d := range c.Devices {
			if d.Kind == kind {
				return d.ID
			}
		}
	}
	return ""
}

func verifyCaller(r *labRun, customer, postal, birth string) {
	r.call(telco.AgentAIL1, api.ToolVerifyCustomerIdentity, map[string]any{"customer_id": customer, "postal_code": postal, "birth_date": birth})
}

var scripts = map[string]func(*labRun){
	api.CallLabRouterFault: func(r *labRun) {
		const c = "C-1007"
		router := deviceOf(c, "router")
		r.say("caller", "Buongiorno, my internet keeps dropping since last week and the TV freezes with it.")
		r.call(telco.AgentAIL1, api.ToolFindCustomer, map[string]any{"query": "Luca Beispiel"})
		r.say(telco.AgentAIL1, "I found your account. For your security: your postcode and date of birth, please?")
		r.say("caller", "6900, and I was born on the fourth of October 1985.")
		verifyCaller(r, c, "6900", "1985-10-04")
		r.call(telco.AgentAIL1, api.ToolRunDiagnostics, map[string]any{"customer_id": c, "device_id": router})
		r.say(telco.AgentAIL1, "I will restart your FiberBox now; it is back in about three minutes.")
		r.call(telco.AgentAIL1, api.ToolRunRemoteAction, map[string]any{"customer_id": c, "device_id": router, "action": api.ActionRebootRouter})
		r.say(telco.AgentAIL1, "The restart did not help: the light signal on your fibre is too weak. A technician has to fix the connector.")
		r.call(telco.AgentAIL1, api.ToolRequestChange, map[string]any{"customer_id": c, "kind": string(api.ChangeOpticalDispatch),
			"reason": "Optical receive level too low after a router restart."})
		d := r.call(telco.AgentAIL1, api.ToolRequestChange, map[string]any{"customer_id": c, "kind": string(api.ChangeCredit),
			"amount_rappen": 2500, "reason": "Five days of unstable internet."})
		r.call(telco.AgentAIL1, api.ToolConfirmChange, map[string]any{"change_id": str(d, "id")})
		r.say(telco.AgentAIL1, "You get a credit of 25 francs, and a specialist books the technician under case L2-0004.")
		r.call(telco.AgentAIL2, api.ToolListL2Queue, map[string]any{"customer_id": c})
		r.call(telco.AgentAIL2, api.ToolDecideCase, map[string]any{"case_id": "L2-0004", "decision": api.DecisionApprove,
			"reason": "Diagnostics show a receive level below the minimum."})
		r.say(telco.AgentAIL2, "An optical dispatch needs a human specialist; I leave it in the queue.")
		r.call(telco.AgentL2, api.ToolDecideCase, map[string]any{"case_id": "L2-0004", "decision": api.DecisionApprove,
			"reason": "Receive level -28.6 dBm confirmed; technician booked."})
	},
	api.CallLabBillingDisputeSmall: func(r *labRun) {
		const c = "C-1001"
		r.say("caller", "Grüezi, my November bill has roaming charges, but I was not abroad.")
		r.call(telco.AgentAIL1, api.ToolFindCustomer, map[string]any{"query": "Anna Muster"})
		verifyCaller(r, c, "3011", "1984-03-12")
		r.call(telco.AgentAIL1, api.ToolListInvoices, map[string]any{"customer_id": c, "limit": 3})
		r.say(telco.AgentAIL1, "I see 23.50 francs of roaming on the November invoice. I can credit that right away.")
		d := r.call(telco.AgentAIL1, api.ToolRequestChange, map[string]any{"customer_id": c, "kind": string(api.ChangeCredit),
			"amount_rappen": 2350, "reason": "Roaming billed although the customer stayed in Switzerland."})
		r.say("caller", "Yes, please do that.")
		r.call(telco.AgentAIL1, api.ToolConfirmChange, map[string]any{"change_id": str(d, "id")})
		r.say(telco.AgentAIL1, "Done: the credit is on your November invoice, receipt CNF-000123.")
	},
	api.CallLabBillingDisputeLarge: func(r *labRun) {
		const c = "C-1012"
		r.say("caller", "Bonjour, the installation fee of 180 francs was billed twice to our carpentry.")
		r.call(telco.AgentAIL1, api.ToolFindCustomer, map[string]any{"query": "Schreinerei"})
		verifyCaller(r, c, "1700", "1968-06-15")
		r.call(telco.AgentAIL1, api.ToolListInvoices, map[string]any{"customer_id": c, "limit": 3})
		r.call(telco.AgentAIL1, api.ToolRequestChange, map[string]any{"customer_id": c, "kind": string(api.ChangeCredit),
			"amount_rappen": 18000, "reason": "Installation fee billed twice in November."})
		r.say(telco.AgentAIL1, "This is above what I may credit; a specialist decides today under case L2-0004.")
		r.call(telco.AgentAIL2, api.ToolGetCase, map[string]any{"case_id": "L2-0004"})
		r.call(telco.AgentAIL2, api.ToolDecideCase, map[string]any{"case_id": "L2-0004", "decision": api.DecisionApprove,
			"reason": "Duplicate installation fee."})
		r.say(telco.AgentAIL2, "180 francs is above my limit of 100; a human specialist approves it.")
		r.call(telco.AgentL2, api.ToolDecideCase, map[string]any{"case_id": "L2-0004", "decision": api.DecisionApprove,
			"reason": "Duplicate fee confirmed in billing."})
	},
	api.CallLabSIMSwap: func(r *labRun) {
		const c = "C-1017"
		r.say("caller", "My phone was stolen this morning in Luzern. I need a new SIM.")
		r.call(telco.AgentAIL1, api.ToolFindCustomer, map[string]any{"query": "Sara Wyss"})
		verifyCaller(r, c, "6005", "1998-09-09")
		r.call(telco.AgentAIL1, api.ToolGetCustomerOverview, map[string]any{"customer_id": c})
		r.call(telco.AgentAIL1, api.ToolRequestChange, map[string]any{"customer_id": c, "kind": string(api.ChangeSIMSwap),
			"target": deviceOf(c, "sim"), "reason": "Phone stolen; replacement eSIM."})
		r.say(telco.AgentAIL1, "A SIM swap always needs a human check. Case L2-0004 is with a specialist now.")
		r.call(telco.AgentAIL2, api.ToolDecideCase, map[string]any{"case_id": "L2-0004", "decision": api.DecisionApprove,
			"reason": "Caller verified."})
		r.call(telco.AgentSupervisor, api.ToolDecideCase, map[string]any{"case_id": "L2-0004", "decision": api.DecisionApprove,
			"reason": "Verified caller, old SIM blocked, eSIM issued."})
	},
	api.CallLabPlanUpgrade: func(r *labRun) {
		const c = "C-1008"
		r.say("caller", "Another provider offers me TV for less. I am thinking about leaving.")
		r.call(telco.AgentAIL1, api.ToolFindCustomer, map[string]any{"query": "Nora Steiner"})
		verifyCaller(r, c, "6003", "1990-12-19")
		r.call(telco.AgentAIL1, api.ToolGetCustomerOverview, map[string]any{"customer_id": c})
		r.call(telco.AgentAIL1, api.ToolQuoteBundle, map[string]any{"customer_id": c, "bundle": telco.BundleTrio, "options": ""})
		r.say(telco.AgentAIL1, "With TV Basic you move to Kombi Trio: 25 francs off every month and a free Wi-Fi 7 Mesh Pod.")
		d := r.call(telco.AgentAIL1, api.ToolRequestChange, map[string]any{"customer_id": c, "kind": string(api.ChangeAddOption),
			"target": telco.ProductTVBasic, "reason": "Retention: Kombi Trio instead of leaving."})
		r.say("caller", "That sounds good, let's do it.")
		r.call(telco.AgentAIL1, api.ToolConfirmChange, map[string]any{"change_id": str(d, "id")})
		r.call(telco.AgentAIL1, api.ToolGetCustomerOverview, map[string]any{"customer_id": c})
	},
	CallLabTVBoxFreeze: func(r *labRun) {
		const c = "C-1004"
		box := deviceOf(c, "tv_box")
		r.say("caller", "The TV picture freezes every few minutes since yesterday.")
		r.call(telco.AgentAIL1, api.ToolFindCustomer, map[string]any{"query": "Lukas Meier"})
		verifyCaller(r, c, "4051", "1988-05-30")
		r.call(telco.AgentAIL1, api.ToolRunDiagnostics, map[string]any{"customer_id": c, "device_id": box})
		r.call(telco.AgentAIL1, api.ToolRunRemoteAction, map[string]any{"customer_id": c, "device_id": box, "action": api.ActionResetTVBox})
		r.call(telco.AgentAIL1, api.ToolRunDiagnostics, map[string]any{"customer_id": c, "device_id": box})
		r.say(telco.AgentAIL1, "Your TV-Box was reset and plays without stalls again.")
	},
}
