package flowengine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

type fakeActionInvoker struct {
	fn func(ctx context.Context, req api.ActionRequest) (api.ActionResponse, error)
}

func (f fakeActionInvoker) Invoke(ctx context.Context, req api.ActionRequest) (api.ActionResponse, error) {
	return f.fn(ctx, req)
}

type fakeScheduleSource struct {
	open   bool
	reason string
}

func (f fakeScheduleSource) Status(_ string, _ time.Time) api.ScheduleStatus {
	return api.ScheduleStatus{Open: f.open, Reason: f.reason}
}

func hasIssueCode(res ValidationResult, code string) bool {
	for _, issue := range res.Issues {
		if issue.Code == code {
			return true
		}
	}
	return false
}

func TestValidatorRules(t *testing.T) {
	t.Run("seed_inbound_main_is_valid", func(t *testing.T) {
		res := Validate(SeedInboundMain(), SeedReferences())
		if !res.Valid {
			t.Fatalf("expected seed flow to be valid, got issues: %+v", res.Issues)
		}
	})

	cases := []struct {
		name     string
		doc      api.FlowDocument
		refs     References
		wantCode string
	}{
		{
			name: "missing_entry",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeDisconnect},
				},
			},
			wantCode: CodeEntryCount,
		},
		{
			name: "multiple_entries",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n3"},
					{ID: "n2", Type: NodeEntry, Next: "n3"},
					{ID: "n3", Type: NodeDisconnect},
				},
			},
			wantCode: CodeEntryCount,
		},
		{
			name: "start_mismatch",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n2",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeDisconnect},
				},
			},
			wantCode: CodeStartMismatch,
		},
		{
			name: "unknown_node_type",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: "telepathy", Next: "n3"},
					{ID: "n3", Type: NodeDisconnect},
				},
			},
			wantCode: CodeUnknownNodeType,
		},
		{
			name: "duplicate_node_id",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeDisconnect},
					{ID: "n2", Type: NodeVoicemail},
				},
			},
			wantCode: CodeDuplicateNodeID,
		},
		{
			name: "invalid_edge_target",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "missing"},
				},
			},
			wantCode: CodeInvalidEdge,
		},
		{
			name: "unreachable_node",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeDisconnect},
					{ID: "orphan", Type: NodePlayPrompt, Next: "n2"},
				},
			},
			wantCode: CodeUnreachableNode,
		},
		{
			name: "dead_end_non_terminal",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodePlayPrompt},
				},
			},
			wantCode: CodeDeadEnd,
		},
		{
			name: "no_terminal_path",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeSetVariable, Next: "n3", Config: map[string]any{"name": "x", "value": "1"}},
					{ID: "n3", Type: NodeSetVariable, Next: "n2", Config: map[string]any{"name": "y", "value": "2"}},
				},
			},
			wantCode: CodeNoTerminalPath,
		},
		{
			name: "cycle_without_wait_node",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeDecision, Config: map[string]any{
						"cases":   []DecisionCase{{When: "call.retry == true", Next: "n3"}},
						"default": "n4",
					}},
					{ID: "n3", Type: NodeSetVariable, Next: "n2", Config: map[string]any{"name": "x", "value": "1"}},
					{ID: "n4", Type: NodeDisconnect},
				},
			},
			wantCode: CodeCycleWithoutWait,
		},
		{
			name: "in_queue_missing_exit",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeInQueueLoop, Next: "n3"},
					{ID: "n3", Type: NodeTransferACD, Config: map[string]any{"vq": "VQ_1"}},
				},
			},
			wantCode: CodeInQueueMissingExit,
		},
		{
			name: "missing_queue_reference",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeTransferACD, Config: map[string]any{"vq": "VQ_UNKNOWN"}},
				},
			},
			refs: References{
				Queues: map[string]bool{"VQ_FIBER_TECH_DE": true},
			},
			wantCode: CodeMissingReference,
		},
		{
			name: "missing_action_reference",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeDataAction, On: map[string]string{"success": "n3", "failure": "n3"}, Config: map[string]any{"action_id": "da_missing"}},
					{ID: "n3", Type: NodeDisconnect},
				},
			},
			refs: References{
				Actions: map[string]bool{"da_crm_customer_lookup": true},
			},
			wantCode: CodeMissingReference,
		},
		{
			name: "missing_skill_reference",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeSetSkillPriority, Next: "n3", Config: map[string]any{"skills": []SkillRequirement{{ID: "quantum", Min: 5}}}},
					{ID: "n3", Type: NodeDisconnect},
				},
			},
			refs: References{
				Skills: map[string]bool{"fiber": true},
			},
			wantCode: CodeMissingReference,
		},
		{
			name: "undefined_variable_read_before_write",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeDecision, Config: map[string]any{
						"cases":   []DecisionCase{{When: "flow.undeclared_tier == 'vip'", Next: "n3"}},
						"default": "n3",
					}},
					{ID: "n3", Type: NodeDisconnect},
				},
			},
			wantCode: CodeUndefinedVariable,
		},
		{
			name: "invalid_expression_syntax",
			doc: api.FlowDocument{
				ID:    "f1",
				Start: "n1",
				Nodes: []api.FlowNode{
					{ID: "n1", Type: NodeEntry, Next: "n2"},
					{ID: "n2", Type: NodeDecision, Config: map[string]any{
						"cases":   []DecisionCase{{When: "flow.x = 1", Next: "n3"}},
						"default": "n3",
					}},
					{ID: "n3", Type: NodeDisconnect},
				},
			},
			wantCode: CodeInvalidExpression,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Validate(tc.doc, tc.refs)
			if res.Valid {
				t.Fatalf("expected invalid result containing %q, got valid", tc.wantCode)
			}
			if !hasIssueCode(res, tc.wantCode) {
				t.Fatalf("expected issue code %q, got %+v", tc.wantCode, res.Issues)
			}
		})
	}

	t.Run("cycle_with_wait_node_allowed", func(t *testing.T) {
		doc := api.FlowDocument{
			ID:        "f_wait_cycle",
			Start:     "n1",
			Variables: []api.FlowVariable{{Name: "choice", Type: "string"}},
			Nodes: []api.FlowNode{
				{ID: "n1", Type: NodeEntry, Next: "n2"},
				{ID: "n2", Type: NodeCollectInput, Next: "n3", Config: map[string]any{"store_as": "flow.choice"}},
				{ID: "n3", Type: NodeDecision, Config: map[string]any{
					"cases":   []DecisionCase{{When: "flow.choice == '9'", Next: "n2"}},
					"default": "n4",
				}},
				{ID: "n4", Type: NodeDisconnect},
			},
		}
		res := Validate(doc, References{})
		if !res.Valid {
			t.Fatalf("expected wait-node cycle to be valid, got %+v", res.Issues)
		}
	})
}

func TestInterpreterGoldenTraces(t *testing.T) {
	ctx := context.Background()
	seed := SeedInboundMain()

	t.Run("vip_business_customer", func(t *testing.T) {
		eng := &Engine{
			EmergencyActive: func(string) bool { return false },
			ActionInvoker: fakeActionInvoker{
				fn: func(_ context.Context, req api.ActionRequest) (api.ActionResponse, error) {
					if req.ActionID != "da_crm_customer_lookup" {
						t.Fatalf("unexpected action id: %s", req.ActionID)
					}
					if req.Inputs["customer_id"] != "C-0012" {
						t.Fatalf("unexpected customer_id input: %v", req.Inputs["customer_id"])
					}
					return api.ActionResponse{
						ActionID: req.ActionID,
						Status:   200,
						Outputs:  map[string]any{"segment": "business"},
					}, nil
				},
			},
		}
		sess, err := eng.Start(seed, map[string]any{
			"call.id":          "call-001",
			"call.customer_id": "C-0012",
		})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		steps, err := sess.Continue(ctx)
		if err != nil {
			t.Fatalf("Continue: %v", err)
		}
		wantNodes := []string{"n1", "n2", "n3", "n4", "n5", "n6"}
		if len(steps) != len(wantNodes) {
			t.Fatalf("got %d steps, want %d: %+v", len(steps), len(wantNodes), steps)
		}
		for i, want := range wantNodes {
			if steps[i].Node != want {
				t.Fatalf("step %d: got node %s, want %s", i, steps[i].Node, want)
			}
		}
		if !sess.Done() {
			t.Fatal("expected session to be done")
		}
		if got := sess.Vars()["routing.priority"]; got != 10 {
			t.Fatalf("routing.priority = %v, want 10", got)
		}
		if got := sess.Vars()["routing.vq"]; got != "VQ_FIBER_TECH_DE" {
			t.Fatalf("routing.vq = %v, want VQ_FIBER_TECH_DE", got)
		}
	})

	t.Run("residential_customer_skips_vip_priority", func(t *testing.T) {
		eng := &Engine{
			EmergencyActive: func(string) bool { return false },
			ActionInvoker: fakeActionInvoker{
				fn: func(_ context.Context, req api.ActionRequest) (api.ActionResponse, error) {
					return api.ActionResponse{
						ActionID: req.ActionID,
						Status:   200,
						Outputs:  map[string]any{"segment": "residential"},
					}, nil
				},
			},
		}
		sess, err := eng.Start(seed, map[string]any{"call.customer_id": "C-0044"})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		steps, err := sess.Continue(ctx)
		if err != nil {
			t.Fatalf("Continue: %v", err)
		}
		wantNodes := []string{"n1", "n2", "n3", "n4", "n6"}
		if len(steps) != len(wantNodes) {
			t.Fatalf("got %d steps, want %d", len(steps), len(wantNodes))
		}
		for i, want := range wantNodes {
			if steps[i].Node != want {
				t.Fatalf("step %d: got node %s, want %s", i, steps[i].Node, want)
			}
		}
	})

	t.Run("crm_failure_falls_back_to_transfer", func(t *testing.T) {
		eng := &Engine{
			EmergencyActive: func(string) bool { return false },
			ActionInvoker: fakeActionInvoker{
				fn: func(_ context.Context, req api.ActionRequest) (api.ActionResponse, error) {
					return api.ActionResponse{ActionID: req.ActionID, Status: 500, Error: "boom"}, nil
				},
			},
		}
		sess, err := eng.Start(seed, map[string]any{"call.customer_id": "C-0099"})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		steps, err := sess.Continue(ctx)
		if err != nil {
			t.Fatalf("Continue: %v", err)
		}
		wantNodes := []string{"n1", "n2", "n3", "n6"}
		if len(steps) != len(wantNodes) {
			t.Fatalf("got %d steps, want %d", len(steps), len(wantNodes))
		}
		for i, want := range wantNodes {
			if steps[i].Node != want {
				t.Fatalf("step %d: got node %s, want %s", i, steps[i].Node, want)
			}
		}
	})

	t.Run("emergency_active_routes_to_voicemail", func(t *testing.T) {
		eng := &Engine{
			EmergencyActive: func(group string) bool { return group == "eg_outage" },
		}
		sess, err := eng.Start(seed, map[string]any{"call.customer_id": "C-0012"})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		steps, err := sess.Continue(ctx)
		if err != nil {
			t.Fatalf("Continue: %v", err)
		}
		wantNodes := []string{"n1", "n2", "n7", "n8"}
		if len(steps) != len(wantNodes) {
			t.Fatalf("got %d steps, want %d", len(steps), len(wantNodes))
		}
		for i, want := range wantNodes {
			if steps[i].Node != want {
				t.Fatalf("step %d: got node %s, want %s", i, steps[i].Node, want)
			}
		}
		if !strings.Contains(steps[2].PromptText, "fiber outage") {
			t.Fatalf("unexpected outage prompt: %q", steps[2].PromptText)
		}
	})

	t.Run("interactive_collect_input_schedule_table_and_inqueue", func(t *testing.T) {
		doc := api.FlowDocument{
			ID:    "flow_interactive",
			Start: "e",
			Nodes: []api.FlowNode{
				{ID: "e", Type: NodeEntry, Next: "sch"},
				{ID: "sch", Type: NodeScheduleCheck, On: map[string]string{"open": "inp", "closed": "disc"}, Config: map[string]any{"group": "sch_business_ch"}},
				{ID: "inp", Type: NodeCollectInput, On: map[string]string{"collected": "tbl"}, Config: map[string]any{"store_as": "flow.digit"}},
				{ID: "tbl", Type: NodeDataTableLookup, On: map[string]string{"found": "ai", "not_found": "disc"}, Config: map[string]any{
					"table":   "dt_vip_tiers",
					"key":     "{{flow.digit}}",
					"outputs": map[string]string{"tier": "flow.tier"},
				}},
				{ID: "ai", Type: NodeAIBot, On: map[string]string{"completed": "mod"}, Config: map[string]any{"bot_id": "nina_l1", "outputs": map[string]string{"intent": "flow.intent"}}},
				{ID: "mod", Type: NodeCallModule, Next: "cb", Config: map[string]any{"module_id": "mod_auth"}},
				{ID: "cb", Type: NodeCallbackOffer, On: map[string]string{"declined": "iq"}},
				{ID: "iq", Type: NodeInQueueLoop, On: map[string]string{"exit": "wh"}},
				{ID: "wh", Type: NodeWebhookEmit, Next: "disc", Config: map[string]any{"event": "flow.done"}},
				{ID: "disc", Type: NodeDisconnect, Config: map[string]any{"reason": "complete"}},
			},
		}
		eng := &Engine{
			ScheduleSource: fakeScheduleSource{open: true, reason: "business_hours"},
			DataTables: map[string]map[string]map[string]any{
				"dt_vip_tiers": {"1": {"tier": "gold"}},
			},
		}
		sess, err := eng.Start(doc, nil)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		// Continue pauses at collect_input.
		steps, err := sess.Continue(ctx)
		if err != nil {
			t.Fatalf("Continue 1: %v", err)
		}
		if last := steps[len(steps)-1]; !last.WaitingForInput || last.Node != "inp" {
			t.Fatalf("expected wait for input at inp, got %+v", last)
		}
		// Supply DTMF "1" -> table lookup -> ai_bot -> module -> callback -> in_queue wait.
		if _, err := sess.SendInput(ctx, "1"); err != nil {
			t.Fatalf("SendInput 1: %v", err)
		}
		steps, err = sess.Continue(ctx)
		if err != nil {
			t.Fatalf("Continue 2: %v", err)
		}
		if last := steps[len(steps)-1]; !last.WaitingInQueue || last.Node != "iq" {
			t.Fatalf("expected wait in queue at iq, got %+v", last)
		}
		if sess.Vars()["flow.tier"] != "gold" {
			t.Fatalf("expected flow.tier=gold, got %v", sess.Vars()["flow.tier"])
		}
		// Exit in-queue loop -> webhook -> disconnect.
		if _, err := sess.SendInput(ctx, "exit"); err != nil {
			t.Fatalf("SendInput exit: %v", err)
		}
		if _, err := sess.Continue(ctx); err != nil {
			t.Fatalf("Continue 3: %v", err)
		}
		if !sess.Done() {
			t.Fatal("expected session done after exiting in-queue loop")
		}
	})
}

func TestLoopGuard(t *testing.T) {
	doc := api.FlowDocument{
		ID:    "flow_loop",
		Start: "n1",
		Nodes: []api.FlowNode{
			{ID: "n1", Type: NodeEntry, Next: "n2"},
			{ID: "n2", Type: NodeSetVariable, Next: "n3", Config: map[string]any{"name": "flow.x", "value": 1}},
			{ID: "n3", Type: NodeSetVariable, Next: "n2", Config: map[string]any{"name": "flow.y", "value": 2}},
		},
	}
	eng := &Engine{}
	sess, err := eng.Start(doc, nil)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	steps, err := sess.Continue(context.Background())
	if !errors.Is(err, ErrLoopGuardExceeded) {
		t.Fatalf("expected ErrLoopGuardExceeded, got %v", err)
	}
	if len(steps) != MaxSteps {
		t.Fatalf("expected %d steps before abort, got %d", MaxSteps, len(steps))
	}
}

func TestPublishedVersionImmutable(t *testing.T) {
	store := NewStore(func() time.Time { return time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) })
	refs := SeedReferences()
	seed := SeedInboundMain()

	if _, err := store.SaveDraft(seed); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	v1, err := store.Publish(seed.ID, refs)
	if err != nil {
		t.Fatalf("Publish v1: %v", err)
	}
	if v1.Version != 1 || v1.State != StatePublished || len(v1.SHA256) != 64 {
		t.Fatalf("unexpected v1 metadata: %+v", v1)
	}

	// Mutate the returned v1 copy and verify the stored version is unaffected.
	v1.Nodes[0].Next = "corrupted"
	v1.Variables[0].Name = "mutated"
	storedV1, ok := store.GetVersion(seed.ID, 1)
	if !ok {
		t.Fatal("missing stored v1")
	}
	if storedV1.Nodes[0].Next != "n2" || storedV1.Variables[0].Name != "customer_id" {
		t.Fatalf("stored v1 was mutated: %+v", storedV1)
	}

	// Publish a v2 draft change and verify v1 snapshot & hash remain unchanged.
	draft2 := storedV1
	draft2.Nodes = append(draft2.Nodes, api.FlowNode{
		ID:   "n9",
		Type: NodePlayPrompt,
		Next: "n6",
		Config: map[string]any{
			"prompt_id": "pr_outage_notice",
			"text":      "VIP greeting",
		},
	})
	draft2.Nodes[4].Next = "n9"
	if _, err := store.SaveDraft(draft2); err != nil {
		t.Fatalf("SaveDraft v2: %v", err)
	}
	v2, err := store.Publish(seed.ID, refs)
	if err != nil {
		t.Fatalf("Publish v2: %v", err)
	}
	if v2.Version != 2 || v2.SHA256 == storedV1.SHA256 {
		t.Fatalf("expected distinct v2 hash, got v1=%s v2=%s", storedV1.SHA256, v2.SHA256)
	}

	// Rollback to v1 and verify active version is v1 with original hash.
	rolled, err := store.Rollback(seed.ID, 1)
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if rolled.Version != 1 || rolled.SHA256 != storedV1.SHA256 {
		t.Fatalf("rollback mismatch: %+v", rolled)
	}
	active, ok := store.GetPublished(seed.ID)
	if !ok || active.Version != 1 {
		t.Fatalf("expected active version 1, got %+v", active)
	}
	// Journal should record draft_saved, published, draft_saved, published, rolled_back.
	if got := len(store.Journal()); got != 5 {
		t.Fatalf("expected 5 journal entries, got %d", got)
	}
}

func TestDiffDetectsChanges(t *testing.T) {
	base := SeedInboundMain()
	if d := Diff(base, CloneFlow(base)); !d.Empty() {
		t.Fatalf("expected empty diff for identical flows, got %+v", d)
	}

	modified := CloneFlow(base)
	modified.Start = "n2"
	modified.Variables = append(modified.Variables, api.FlowVariable{Name: "tier", Type: "string"})
	modified.Variables[0].Type = "int"
	modified.Nodes = append(modified.Nodes, api.FlowNode{
		ID:   "n9",
		Type: NodePlayPrompt,
		Next: "n6",
	})
	modified.Nodes[4].Next = "n9"
	// Remove n8.
	modified.Nodes = append(modified.Nodes[:7], modified.Nodes[8:]...)

	d := Diff(base, modified)
	if !d.StartChanged || d.OldStart != "n1" || d.NewStart != "n2" {
		t.Fatalf("expected start change, got %+v", d)
	}
	if len(d.AddedVariables) != 1 || d.AddedVariables[0].Name != "tier" {
		t.Fatalf("expected added variable tier, got %+v", d.AddedVariables)
	}
	if len(d.ChangedVariables) != 1 || d.ChangedVariables[0].Name != "customer_id" {
		t.Fatalf("expected changed variable customer_id, got %+v", d.ChangedVariables)
	}
	if len(d.AddedNodes) != 1 || d.AddedNodes[0] != "n9" {
		t.Fatalf("expected added node n9, got %+v", d.AddedNodes)
	}
	if len(d.RemovedNodes) != 1 || d.RemovedNodes[0] != "n8" {
		t.Fatalf("expected removed node n8, got %+v", d.RemovedNodes)
	}
	if len(d.AddedEdges) == 0 || len(d.RemovedEdges) == 0 {
		t.Fatalf("expected added and removed edges, got %+v", d)
	}
}

func TestExprAndInterpolate(t *testing.T) {
	vars := map[string]any{
		"flow.segment": "business",
		"flow.score":   42,
		"call.ani":     "+41441234567",
		"call":         map[string]any{"lang": "de"},
	}
	cases := []struct {
		expr string
		want bool
	}{
		{`flow.segment == 'business'`, true},
		{`flow.segment != "residential"`, true},
		{`flow.score > 10 and flow.score < 100`, true},
		{`flow.score > 100 or flow.segment == 'business'`, true},
		{`flow.segment in ['business', 'enterprise']`, true},
		{`flow.segment in ['residential', 'smb']`, false},
		{`call.ani starts_with '+41'`, true},
		{`call.ani starts_with '+49'`, false},
		{`(call.lang == 'de' or call.lang == 'fr') and flow.score > 40`, true},
	}
	for _, tc := range cases {
		got, err := EvalExpr(tc.expr, vars)
		if err != nil {
			t.Fatalf("EvalExpr(%q) error: %v", tc.expr, err)
		}
		if got != tc.want {
			t.Fatalf("EvalExpr(%q) = %v, want %v", tc.expr, got, tc.want)
		}
	}

	rendered, err := Interpolate("Hello {{call.ani}} ({{flow.segment}})", vars)
	if err != nil {
		t.Fatalf("Interpolate error: %v", err)
	}
	if rendered != "Hello +41441234567 (business)" {
		t.Fatalf("unexpected rendered template: %q", rendered)
	}
}

func FuzzExprParser(f *testing.F) {
	seeds := []string{
		"flow.segment == 'business'",
		"flow.score > 10 and flow.score < 50",
		"call.ani starts_with '+41' or flow.tier in ['gold', 'platinum']",
		"((((flow.a == '1'))))",
		"",
		"flow.a = 1",
		"unterminated 'string",
		strings.Repeat("(", 64) + "a" + strings.Repeat(")", 64),
		strings.Repeat("a == '1' and ", 100) + "a == '1'",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	vars := map[string]any{
		"flow.segment": "business",
		"flow.score":   25,
		"call.ani":     "+41440000000",
	}
	f.Fuzz(func(_ *testing.T, input string) {
		expr, err := ParseExpr(input)
		if err != nil {
			return
		}
		_, _ = expr.eval(vars)
	})
}
