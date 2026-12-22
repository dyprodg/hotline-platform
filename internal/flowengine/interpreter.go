package flowengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// MaxSteps is the hard execution step limit per flow run (loop guard).
const MaxSteps = 200

var (
	// ErrLoopGuardExceeded is returned when an execution exceeds MaxSteps.
	ErrLoopGuardExceeded = errors.New("flow loop guard exceeded")
	// ErrNodeNotFound is returned when the interpreter jumps to an unknown node ID.
	ErrNodeNotFound = errors.New("flow node not found")
	// ErrSessionDone is returned when stepping a completed session.
	ErrSessionDone = errors.New("flow session already completed")
)

// Engine holds external dependencies injected into the flow interpreter.
type Engine struct {
	ActionInvoker   api.ActionInvoker
	ScheduleSource  api.ScheduleSource
	EmergencyActive func(groupID string) bool
	DataTables      map[string]map[string]map[string]any
	Clock           func() time.Time
}

func (e *Engine) now() time.Time {
	if e != nil && e.Clock != nil {
		return e.Clock()
	}
	return time.Now().UTC()
}

// DebugStep extends api.StepResult with debugger metadata for a single step.
type DebugStep struct {
	api.StepResult
	StepNumber      int                 `json:"step_number"`
	NodeType        string              `json:"node_type"`
	WaitingForInput bool                `json:"waiting_for_input,omitempty"`
	WaitingInQueue  bool                `json:"waiting_in_queue,omitempty"`
	ActionRequest   *api.ActionRequest  `json:"action_request,omitempty"`
	ActionResponse  *api.ActionResponse `json:"action_response,omitempty"`
	PromptText      string              `json:"prompt_text,omitempty"`
}

// Session represents a stateful step-by-step execution / debug session.
type Session struct {
	engine      *Engine
	doc         api.FlowDocument
	nodes       map[string]api.FlowNode
	currentNode string
	vars        map[string]any
	pendingIn   *string
	queueEvent  string
	steps       int
	done        bool
	waitingIn   bool
	waitingQ    bool
	trace       []DebugStep
}

// Start creates a new debug/execution session for doc with initial variables.
func (e *Engine) Start(doc api.FlowDocument, initialVars map[string]any) (*Session, error) {
	nodes := make(map[string]api.FlowNode, len(doc.Nodes))
	for _, n := range doc.Nodes {
		nodes[n.ID] = n
	}
	if _, ok := nodes[doc.Start]; !ok {
		return nil, fmt.Errorf("%w: start node %q", ErrNodeNotFound, doc.Start)
	}
	vars := make(map[string]any, len(initialVars))
	maps.Copy(vars, initialVars)
	return &Session{
		engine:      e,
		doc:         CloneFlow(doc),
		nodes:       nodes,
		currentNode: doc.Start,
		vars:        vars,
	}, nil
}

// Vars returns a shallow snapshot of the session's current variables.
func (s *Session) Vars() map[string]any {
	out := make(map[string]any, len(s.vars))
	maps.Copy(out, s.vars)
	return out
}

// Trace returns a copy of all executed DebugSteps so far.
func (s *Session) Trace() []DebugStep {
	out := make([]DebugStep, len(s.trace))
	copy(out, s.trace)
	return out
}

// Done reports whether the session reached a terminal node.
func (s *Session) Done() bool { return s.done }

// CurrentNode returns the next node ID to execute.
func (s *Session) CurrentNode() string { return s.currentNode }

// Step executes a single node in the session.
func (s *Session) Step(ctx context.Context) (DebugStep, error) {
	if s.done {
		return DebugStep{}, ErrSessionDone
	}
	if s.steps >= MaxSteps {
		return DebugStep{}, fmt.Errorf("%w (%d steps)", ErrLoopGuardExceeded, MaxSteps)
	}
	node, ok := s.nodes[s.currentNode]
	if !ok {
		return DebugStep{}, fmt.Errorf("%w: %s", ErrNodeNotFound, s.currentNode)
	}

	s.steps++
	ds, err := s.engine.executeNode(ctx, node, s.vars, &s.pendingIn, &s.queueEvent)
	if err != nil {
		return DebugStep{}, err
	}
	ds.StepNumber = s.steps

	s.waitingIn = ds.WaitingForInput
	s.waitingQ = ds.WaitingInQueue
	if ds.Done {
		s.done = true
		s.currentNode = ""
	} else if ds.Next != "" {
		s.currentNode = ds.Next
	}
	s.trace = append(s.trace, ds)
	return ds, nil
}

// Continue advances the session until it completes, pauses for input or
// in-queue wait, or hits the MaxSteps loop guard.
func (s *Session) Continue(ctx context.Context) ([]DebugStep, error) {
	var executed []DebugStep
	for !s.done {
		ds, err := s.Step(ctx)
		if err != nil {
			return executed, err
		}
		executed = append(executed, ds)
		if ds.WaitingForInput || ds.WaitingInQueue {
			return executed, nil
		}
	}
	return executed, nil
}

// SendInput supplies DTMF/text input (or an in-queue event such as "exit",
// "timeout", or "callback") and executes the current waiting node once.
func (s *Session) SendInput(ctx context.Context, input string) (DebugStep, error) {
	if s.done {
		return DebugStep{}, ErrSessionDone
	}
	val := input
	if s.waitingQ {
		s.queueEvent = val
	} else {
		s.pendingIn = &val
	}
	return s.Step(ctx)
}

// Runner implements api.FlowRunner backed by a Store and an Engine.
type Runner struct {
	Store  *Store
	Engine *Engine
}

// Step executes a single node of the currently published flow identified by flowID.
func (r *Runner) Step(ctx context.Context, flowID string, nodeID string, vars map[string]any) (api.StepResult, error) {
	doc, ok := r.Store.GetPublished(flowID)
	if !ok {
		return api.StepResult{}, fmt.Errorf("%w: %s", ErrFlowNotFound, flowID)
	}
	targetID := nodeID
	if targetID == "" {
		targetID = doc.Start
	}
	var node *api.FlowNode
	for i := range doc.Nodes {
		if doc.Nodes[i].ID == targetID {
			node = &doc.Nodes[i]
			break
		}
	}
	if node == nil {
		return api.StepResult{}, fmt.Errorf("%w: %s", ErrNodeNotFound, targetID)
	}
	ds, err := r.Engine.executeNode(ctx, *node, vars, nil, nil)
	if err != nil {
		return api.StepResult{}, err
	}
	return ds.StepResult, nil
}

func (e *Engine) executeNode(
	ctx context.Context,
	node api.FlowNode,
	vars map[string]any,
	pendingInput **string,
	queueEvent *string,
) (DebugStep, error) {
	ds := DebugStep{
		StepResult: api.StepResult{
			Node: node.ID,
		},
		NodeType: node.Type,
	}
	diff := make(map[string]any)
	setVar := func(key string, val any) {
		vars[key] = val
		diff[key] = val
	}

	switch node.Type {
	case NodeEntry:
		ds.Effects = append(ds.Effects, "flow_entered")
		ds.Next = node.Next

	case NodePlayPrompt:
		textTmpl := configString(node.Config, "text")
		if textTmpl == "" {
			textTmpl = configString(node.Config, "prompt")
		}
		if textTmpl != "" {
			rendered, err := Interpolate(textTmpl, vars)
			if err != nil {
				return ds, fmt.Errorf("play_prompt %s: %w", node.ID, err)
			}
			ds.PromptText = rendered
		}
		promptID := configString(node.Config, "prompt_id")
		if promptID != "" {
			ds.Effects = append(ds.Effects, "play_prompt:"+promptID)
		} else {
			ds.Effects = append(ds.Effects, "play_prompt")
		}
		ds.Next = node.Next

	case NodeCollectInput:
		storeAs := configString(node.Config, "store_as")
		if storeAs == "" {
			storeAs = "flow.input"
		}
		if pendingInput != nil && *pendingInput != nil {
			val := **pendingInput
			*pendingInput = nil
			setVar(storeAs, val)
			setVar("input.dtmf", val)
			ds.Effects = append(ds.Effects, "collected_input:"+storeAs)
			if next := node.On["collected"]; next != "" {
				ds.Next = next
			} else {
				ds.Next = node.Next
			}
		} else {
			ds.WaitingForInput = true
			ds.Effects = append(ds.Effects, "await_input:"+storeAs)
			ds.Next = node.ID
		}

	case NodeAIBot:
		botID := configString(node.Config, "bot_id")
		if botID == "" {
			botID = "nina_l1"
		}
		ds.Effects = append(ds.Effects, "ai_bot:"+botID)
		for outKey, targetVar := range configStringMap(node.Config, "outputs") {
			if outKey == "intent" {
				setVar(targetVar, "general")
			}
		}
		if next := node.On["completed"]; next != "" {
			ds.Next = next
		} else if next := node.On["escalate"]; next != "" {
			ds.Next = next
		} else {
			ds.Next = node.Next
		}

	case NodeDataAction:
		actionID := configString(node.Config, "action_id")
		inputs := make(map[string]any)
		for k, tmpl := range configStringMap(node.Config, "inputs") {
			rendered, err := Interpolate(tmpl, vars)
			if err != nil {
				return ds, fmt.Errorf("data_action %s input %q: %w", node.ID, k, err)
			}
			inputs[k] = rendered
		}
		req := api.ActionRequest{
			ActionID: actionID,
			Inputs:   inputs,
			TraceID:  fmt.Sprintf("%v", vars["call.id"]),
		}
		ds.ActionRequest = &req

		if e == nil || e.ActionInvoker == nil {
			ds.Effects = append(ds.Effects, "data_action_failure:no_invoker")
			ds.Next = firstNonEmpty(node.On["failure"], node.On["timeout"], node.Next)
			break
		}

		resp, err := e.ActionInvoker.Invoke(ctx, req)
		ds.ActionResponse = &resp
		if errors.Is(err, context.DeadlineExceeded) || resp.Status == 504 {
			ds.Effects = append(ds.Effects, "data_action_timeout:"+actionID)
			ds.Next = firstNonEmpty(node.On["timeout"], node.On["failure"], node.Next)
			break
		}
		if err != nil || resp.Status >= 400 || resp.Error != "" {
			ds.Effects = append(ds.Effects, "data_action_failure:"+actionID)
			ds.Next = firstNonEmpty(node.On["failure"], node.On["timeout"], node.Next)
			break
		}

		for outKey, targetVar := range configStringMap(node.Config, "outputs") {
			if val, ok := resp.Outputs[outKey]; ok {
				setVar(targetVar, val)
			}
		}
		ds.Effects = append(ds.Effects, "data_action_success:"+actionID)
		ds.Next = firstNonEmpty(node.On["success"], node.Next)

	case NodeDecision:
		matched := false
		for i, c := range extractDecisionCases(node.Config) {
			ok, err := EvalExpr(c.When, vars)
			if err != nil {
				return ds, fmt.Errorf("decision %s case[%d]: %w", node.ID, i, err)
			}
			if ok {
				ds.Effects = append(ds.Effects, fmt.Sprintf("decision_case:%d", i))
				ds.Next = c.Next
				matched = true
				break
			}
		}
		if !matched {
			ds.Effects = append(ds.Effects, "decision_default")
			ds.Next = configString(node.Config, "default")
		}

	case NodeSetVariable:
		name := configString(node.Config, "name")
		if exprStr := configString(node.Config, "expr"); exprStr != "" {
			val, err := EvalExprValue(exprStr, vars)
			if err != nil {
				return ds, fmt.Errorf("set_variable %s: %w", node.ID, err)
			}
			setVar(name, val)
		} else if strVal := configString(node.Config, "value"); strings.Contains(strVal, "{{") {
			rendered, err := Interpolate(strVal, vars)
			if err != nil {
				return ds, fmt.Errorf("set_variable %s: %w", node.ID, err)
			}
			setVar(name, rendered)
		} else if rawVal, ok := node.Config["value"]; ok {
			setVar(name, rawVal)
		}
		ds.Effects = append(ds.Effects, "set_variable:"+name)
		ds.Next = node.Next

	case NodeSetSkillPriority:
		prio, hasPrio := configInt(node.Config, "priority")
		if hasPrio {
			setVar("routing.priority", prio)
		}
		skills := extractSkills(node.Config)
		if len(skills) > 0 {
			setVar("routing.skills", skills)
		}
		ds.Effects = append(ds.Effects, fmt.Sprintf("set_skill_priority:prio=%d,skills=%d", prio, len(skills)))
		ds.Next = node.Next

	case NodeScheduleCheck:
		group := configString(node.Config, "group")
		open := true
		reason := "no_schedule_source"
		if e != nil && e.ScheduleSource != nil {
			st := e.ScheduleSource.Status(group, e.now())
			open = st.Open
			reason = st.Reason
		}
		if open {
			ds.Effects = append(ds.Effects, "schedule_open:"+group+":"+reason)
			ds.Next = firstNonEmpty(node.On["open"], node.Next)
		} else {
			ds.Effects = append(ds.Effects, "schedule_closed:"+group+":"+reason)
			ds.Next = firstNonEmpty(node.On["closed"], node.Next)
		}

	case NodeEmergencyCheck:
		group := configString(node.Config, "group")
		active := false
		if e != nil && e.EmergencyActive != nil {
			active = e.EmergencyActive(group)
		}
		if active {
			ds.Effects = append(ds.Effects, "emergency_active:"+group)
			ds.Next = firstNonEmpty(node.On["active"], node.Next)
		} else {
			ds.Effects = append(ds.Effects, "emergency_inactive:"+group)
			ds.Next = firstNonEmpty(node.On["inactive"], node.Next)
		}

	case NodeDataTableLookup:
		table := configString(node.Config, "table")
		keyTmpl := configString(node.Config, "key")
		key, err := Interpolate(keyTmpl, vars)
		if err != nil {
			return ds, fmt.Errorf("data_table_lookup %s: %w", node.ID, err)
		}
		var row map[string]any
		found := false
		if e != nil && e.DataTables != nil {
			if tbl, ok := e.DataTables[table]; ok {
				row, found = tbl[key]
			}
		}
		if found {
			for outKey, targetVar := range configStringMap(node.Config, "outputs") {
				if val, ok := row[outKey]; ok {
					setVar(targetVar, val)
				}
			}
			ds.Effects = append(ds.Effects, "data_table_found:"+table+":"+key)
			ds.Next = firstNonEmpty(node.On["found"], node.Next)
		} else {
			ds.Effects = append(ds.Effects, "data_table_not_found:"+table+":"+key)
			ds.Next = firstNonEmpty(node.On["not_found"], node.Next)
		}

	case NodeCallModule:
		modID := configString(node.Config, "module_id")
		ds.Effects = append(ds.Effects, "call_module:"+modID)
		ds.Next = firstNonEmpty(node.On["done"], node.Next)

	case NodeInQueueLoop:
		if queueEvent != nil && *queueEvent != "" {
			ev := *queueEvent
			*queueEvent = ""
			ds.Effects = append(ds.Effects, "in_queue_event:"+ev)
			ds.Next = firstNonEmpty(node.On[ev], node.On["exit"], node.Next)
		} else {
			ds.WaitingInQueue = true
			ds.Effects = append(ds.Effects, "in_queue_wait")
			ds.Next = node.ID
		}

	case NodeCallbackOffer:
		ds.Effects = append(ds.Effects, "callback_offer")
		ds.Next = firstNonEmpty(node.On["accepted"], node.On["declined"], node.Next)

	case NodeWebhookEmit:
		eventName := configString(node.Config, "event")
		ds.Effects = append(ds.Effects, "webhook_emit:"+eventName)
		ds.Next = node.Next

	case NodeTransferACD:
		vq := configString(node.Config, "vq")
		iq := configString(node.Config, "in_queue_flow")
		effect := "transfer_acd:" + vq
		if iq != "" {
			effect += ":in_queue=" + iq
		}
		setVar("routing.vq", vq)
		ds.Effects = append(ds.Effects, effect)
		ds.Done = true

	case NodeVoicemail:
		box := configString(node.Config, "mailbox")
		if box == "" {
			box = "default"
		}
		ds.Effects = append(ds.Effects, "voicemail:"+box)
		ds.Done = true

	case NodeDisconnect:
		reason := configString(node.Config, "reason")
		if reason == "" {
			reason = "normal"
		}
		ds.Effects = append(ds.Effects, "disconnect:"+reason)
		ds.Done = true

	default:
		return ds, fmt.Errorf("unsupported node type %q", node.Type)
	}

	if len(diff) > 0 {
		ds.VarsDiff = diff
	}
	return ds, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
