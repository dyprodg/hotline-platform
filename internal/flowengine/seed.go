package flowengine

import "github.com/dyprodg/hotline-platform/internal/ops/api"

// SeedInboundMain returns the canonical seed flow flow_inbound_main:
// Entry -> Emergency check -> CRM lookup -> VIP decision -> Skill priority -> Transfer ACD.
// When the emergency group is active, callers hear an outage prompt and go to voicemail.
func SeedInboundMain() api.FlowDocument {
	return api.FlowDocument{
		ID:      "flow_inbound_main",
		Type:    "inbound_voice",
		Version: 1,
		State:   StateDraft,
		Start:   "n1",
		Variables: []api.FlowVariable{
			{Name: "customer_id", Type: "string"},
			{Name: "segment", Type: "string"},
		},
		Nodes: []api.FlowNode{
			{
				ID:   "n1",
				Type: NodeEntry,
				X:    40,
				Y:    120,
				Next: "n2",
			},
			{
				ID:   "n2",
				Type: NodeEmergencyCheck,
				X:    200,
				Y:    120,
				On: map[string]string{
					"active":   "n7",
					"inactive": "n3",
				},
				Config: map[string]any{
					"group": "eg_outage",
				},
			},
			{
				ID:   "n3",
				Type: NodeDataAction,
				X:    380,
				Y:    120,
				On: map[string]string{
					"success": "n4",
					"failure": "n6",
					"timeout": "n6",
				},
				Config: map[string]any{
					"action_id": "da_crm_customer_lookup",
					"inputs": map[string]string{
						"customer_id": "{{call.customer_id}}",
					},
					"outputs": map[string]string{
						"segment": "flow.segment",
					},
				},
			},
			{
				ID:   "n4",
				Type: NodeDecision,
				X:    560,
				Y:    120,
				Config: map[string]any{
					"cases": []DecisionCase{
						{When: "flow.segment == 'business'", Next: "n5"},
					},
					"default": "n6",
				},
			},
			{
				ID:   "n5",
				Type: NodeSetSkillPriority,
				X:    740,
				Y:    60,
				Next: "n6",
				Config: map[string]any{
					"skills": []SkillRequirement{
						{ID: "fiber", Min: 3},
					},
					"priority": 10,
				},
			},
			{
				ID:   "n6",
				Type: NodeTransferACD,
				X:    920,
				Y:    120,
				Config: map[string]any{
					"vq":            "VQ_FIBER_TECH_DE",
					"in_queue_flow": "flow_inqueue_default",
				},
			},
			{
				ID:   "n7",
				Type: NodePlayPrompt,
				X:    200,
				Y:    280,
				Next: "n8",
				Config: map[string]any{
					"prompt_id": "pr_outage_notice",
					"text":      "We are currently experiencing a regional fiber outage.",
				},
			},
			{
				ID:   "n8",
				Type: NodeVoicemail,
				X:    380,
				Y:    280,
				Config: map[string]any{
					"mailbox": "mb_outage",
				},
			},
		},
	}
}

// SeedReferences returns the entity references matching SeedInboundMain.
func SeedReferences() References {
	return References{
		Queues: map[string]bool{
			"VQ_FIBER_TECH_DE":   true,
			"VQ_MOBILE_BILL_DE":  true,
			"VQ_WRITTEN_DE":      true,
		},
		Skills: map[string]bool{
			"fiber":   true,
			"billing": true,
			"de":      true,
			"written": true,
		},
		Actions: map[string]bool{
			"da_crm_customer_lookup": true,
		},
		Prompts: map[string]bool{
			"pr_outage_notice": true,
		},
		Modules: map[string]bool{
			"flow_inqueue_default": true,
		},
		Schedules: map[string]bool{
			"sch_business_ch": true,
		},
		EmergencyGroups: map[string]bool{
			"eg_outage": true,
		},
		DataTables: map[string]bool{
			"dt_vip_tiers": true,
		},
	}
}
