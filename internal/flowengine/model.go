// Package flowengine implements the Flow Studio document model, safe expression
// parser, static validator, immutable versioned lifecycle store, and step-by-step
// interpreter/debugger.
//
// It depends only on the Go standard library and internal/ops/api.
package flowengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// Flow lifecycle states.
const (
	StateDraft     = "draft"
	StatePublished = "published"
	StateArchived  = "archived"
)

// All 18 supported Flow Studio node types.
const (
	NodeEntry            = "entry"
	NodePlayPrompt       = "play_prompt"
	NodeCollectInput     = "collect_input"
	NodeAIBot            = "ai_bot"
	NodeDataAction       = "data_action"
	NodeDecision         = "decision"
	NodeSetVariable      = "set_variable"
	NodeSetSkillPriority = "set_skill_priority"
	NodeScheduleCheck    = "schedule_check"
	NodeEmergencyCheck   = "emergency_check"
	NodeDataTableLookup  = "data_table_lookup"
	NodeCallModule       = "call_module"
	NodeTransferACD      = "transfer_acd"
	NodeInQueueLoop      = "in_queue_loop"
	NodeCallbackOffer    = "callback_offer"
	NodeWebhookEmit      = "webhook_emit"
	NodeVoicemail        = "voicemail"
	NodeDisconnect       = "disconnect"
)

// AllNodeTypes lists every valid node type in Flow Studio.
var AllNodeTypes = []string{
	NodeEntry,
	NodePlayPrompt,
	NodeCollectInput,
	NodeAIBot,
	NodeDataAction,
	NodeDecision,
	NodeSetVariable,
	NodeSetSkillPriority,
	NodeScheduleCheck,
	NodeEmergencyCheck,
	NodeDataTableLookup,
	NodeCallModule,
	NodeTransferACD,
	NodeInQueueLoop,
	NodeCallbackOffer,
	NodeWebhookEmit,
	NodeVoicemail,
	NodeDisconnect,
}

var validNodeTypeSet = func() map[string]bool {
	m := make(map[string]bool, len(AllNodeTypes))
	for _, t := range AllNodeTypes {
		m[t] = true
	}
	return m
}()

// IsValidNodeType reports whether nodeType is one of the 18 supported types.
func IsValidNodeType(nodeType string) bool {
	return validNodeTypeSet[nodeType]
}

// IsTerminalNode reports whether nodeType terminates a flow path.
func IsTerminalNode(nodeType string) bool {
	switch nodeType {
	case NodeTransferACD, NodeVoicemail, NodeDisconnect:
		return true
	default:
		return false
	}
}

// IsWaitNode reports whether nodeType yields execution to an external event or clock.
// Cycles that pass through at least one wait node are permitted by the validator.
func IsWaitNode(nodeType string) bool {
	switch nodeType {
	case NodeCollectInput, NodeAIBot, NodeInQueueLoop:
		return true
	default:
		return false
	}
}

// DecisionCase represents one conditional branch inside a decision node.
type DecisionCase struct {
	When string `json:"when"`
	Next string `json:"next"`
}

// SkillRequirement represents a minimum skill constraint in set_skill_priority.
type SkillRequirement struct {
	ID  string `json:"id"`
	Min int    `json:"min"`
}

// Edge represents a directed connection between two nodes in a flow graph.
type Edge struct {
	From  string `json:"from"`
	Label string `json:"label"`
	To    string `json:"to"`
}

// NodeEdges returns all outgoing edges of a FlowNode in deterministic order.
func NodeEdges(n api.FlowNode) []Edge {
	var edges []Edge
	if n.Next != "" {
		edges = append(edges, Edge{From: n.ID, Label: "next", To: n.Next})
	}
	if len(n.On) > 0 {
		keys := make([]string, 0, len(n.On))
		for k := range n.On {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if n.On[k] != "" {
				edges = append(edges, Edge{From: n.ID, Label: "on." + k, To: n.On[k]})
			}
		}
	}
	if n.Type == NodeDecision {
		for i, c := range extractDecisionCases(n.Config) {
			if c.Next != "" {
				edges = append(edges, Edge{
					From:  n.ID,
					Label: fmt.Sprintf("case[%d]", i),
					To:    c.Next,
				})
			}
		}
		if def := configString(n.Config, "default"); def != "" {
			edges = append(edges, Edge{From: n.ID, Label: "default", To: def})
		}
	}
	return edges
}

// ComputeHash returns the SHA-256 hex digest of the canonical flow content
// (excluding transient State and SHA256 fields).
func ComputeHash(doc api.FlowDocument) (string, error) {
	canonical := struct {
		ID        string             `json:"id"`
		Type      string             `json:"type"`
		Version   int                `json:"version"`
		Start     string             `json:"start"`
		Variables []api.FlowVariable `json:"variables,omitempty"`
		Nodes     []api.FlowNode     `json:"nodes"`
	}{
		ID:        doc.ID,
		Type:      doc.Type,
		Version:   doc.Version,
		Start:     doc.Start,
		Variables: doc.Variables,
		Nodes:     doc.Nodes,
	}
	b, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("marshal canonical flow: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// CloneFlow returns a deep copy of doc so callers cannot mutate stored snapshots.
func CloneFlow(doc api.FlowDocument) api.FlowDocument {
	out := doc
	if doc.Variables != nil {
		out.Variables = make([]api.FlowVariable, len(doc.Variables))
		copy(out.Variables, doc.Variables)
	}
	if doc.Nodes != nil {
		out.Nodes = make([]api.FlowNode, len(doc.Nodes))
		for i, n := range doc.Nodes {
			out.Nodes[i] = cloneNode(n)
		}
	}
	return out
}

func cloneNode(n api.FlowNode) api.FlowNode {
	out := n
	if n.On != nil {
		out.On = make(map[string]string, len(n.On))
		for k, v := range n.On {
			out.On[k] = v
		}
	}
	if n.Config != nil {
		out.Config = cloneMap(n.Config)
	}
	return out
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneValue(v)
	}
	return dst
}

func cloneValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneMap(tv)
	case map[string]string:
		m := make(map[string]string, len(tv))
		for k, val := range tv {
			m[k] = val
		}
		return m
	case []any:
		s := make([]any, len(tv))
		for i, elem := range tv {
			s[i] = cloneValue(elem)
		}
		return s
	case []DecisionCase:
		s := make([]DecisionCase, len(tv))
		copy(s, tv)
		return s
	case []SkillRequirement:
		s := make([]SkillRequirement, len(tv))
		copy(s, tv)
		return s
	case []string:
		s := make([]string, len(tv))
		copy(s, tv)
		return s
	default:
		return v
	}
}

func configString(cfg map[string]any, key string) string {
	if cfg == nil {
		return ""
	}
	v, ok := cfg[key]
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func configStringMap(cfg map[string]any, key string) map[string]string {
	if cfg == nil {
		return nil
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return nil
	}
	switch m := v.(type) {
	case map[string]string:
		out := make(map[string]string, len(m))
		for k, val := range m {
			out[k] = val
		}
		return out
	case map[string]any:
		out := make(map[string]string, len(m))
		for k, val := range m {
			if s, ok := val.(string); ok {
				out[k] = s
			}
		}
		return out
	default:
		return nil
	}
}

func configInt(cfg map[string]any, key string) (int, bool) {
	if cfg == nil {
		return 0, false
	}
	v, ok := cfg[key]
	if !ok {
		return 0, false
	}
	switch tv := v.(type) {
	case int:
		return tv, true
	case int64:
		return int(tv), true
	case float64:
		return int(tv), true
	default:
		return 0, false
	}
}

func extractDecisionCases(cfg map[string]any) []DecisionCase {
	if cfg == nil {
		return nil
	}
	raw, ok := cfg["cases"]
	if !ok || raw == nil {
		return nil
	}
	switch tv := raw.(type) {
	case []DecisionCase:
		return tv
	case []any:
		cases := make([]DecisionCase, 0, len(tv))
		for _, elem := range tv {
			m, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			cases = append(cases, DecisionCase{
				When: configString(m, "when"),
				Next: configString(m, "next"),
			})
		}
		return cases
	default:
		return nil
	}
}

func extractSkills(cfg map[string]any) []SkillRequirement {
	if cfg == nil {
		return nil
	}
	raw, ok := cfg["skills"]
	if !ok || raw == nil {
		return nil
	}
	switch tv := raw.(type) {
	case []SkillRequirement:
		return tv
	case []any:
		out := make([]SkillRequirement, 0, len(tv))
		for _, elem := range tv {
			m, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			minVal, _ := configInt(m, "min")
			out = append(out, SkillRequirement{
				ID:  configString(m, "id"),
				Min: minVal,
			})
		}
		return out
	default:
		return nil
	}
}
