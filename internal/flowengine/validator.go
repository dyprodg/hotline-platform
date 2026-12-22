package flowengine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// ValidationIssue describes one rule violation found during Validate.
type ValidationIssue struct {
	Code    string `json:"code"`
	NodeID  string `json:"node_id,omitempty"`
	Message string `json:"message"`
}

// ValidationResult summarizes all issues discovered for a flow document.
type ValidationResult struct {
	Valid  bool              `json:"valid"`
	Issues []ValidationIssue `json:"issues,omitempty"`
}

// References supplies external entity sets checked by Validate.
// A nil map skips existence checking for that entity kind; an empty non-nil map
// rejects every reference of that kind.
type References struct {
	Queues          map[string]bool
	Skills          map[string]bool
	Actions         map[string]bool
	Prompts         map[string]bool
	Modules         map[string]bool
	Schedules       map[string]bool
	EmergencyGroups map[string]bool
	DataTables      map[string]bool
}

// Validation issue codes.
const (
	CodeInvalidID          = "invalid_id"
	CodeDuplicateNodeID    = "duplicate_node_id"
	CodeUnknownNodeType    = "unknown_node_type"
	CodeEntryCount         = "entry_count"
	CodeStartMismatch      = "start_mismatch"
	CodeInvalidEdge        = "invalid_edge"
	CodeUnreachableNode    = "unreachable_node"
	CodeDeadEnd            = "dead_end"
	CodeNoTerminalPath     = "no_terminal_path"
	CodeCycleWithoutWait   = "cycle_without_wait"
	CodeInQueueMissingExit = "in_queue_missing_exit"
	CodeMissingReference   = "missing_reference"
	CodeInvalidExpression  = "invalid_expression"
	CodeUndefinedVariable  = "undefined_variable"
)

// Validate checks a FlowDocument against all Flow Studio structural, safety,
// reference, and variable-definition rules.
func Validate(doc api.FlowDocument, refs References) ValidationResult {
	var issues []ValidationIssue
	add := func(code, nodeID, msg string) {
		issues = append(issues, ValidationIssue{Code: code, NodeID: nodeID, Message: msg})
	}

	if strings.TrimSpace(doc.ID) == "" {
		add(CodeInvalidID, "", "flow id must not be empty")
	}

	nodeByID := make(map[string]api.FlowNode, len(doc.Nodes))
	var entryIDs []string
	for _, n := range doc.Nodes {
		if strings.TrimSpace(n.ID) == "" {
			add(CodeInvalidID, "", "node id must not be empty")
			continue
		}
		if _, dup := nodeByID[n.ID]; dup {
			add(CodeDuplicateNodeID, n.ID, fmt.Sprintf("duplicate node id %q", n.ID))
			continue
		}
		if !IsValidNodeType(n.Type) {
			add(CodeUnknownNodeType, n.ID, fmt.Sprintf("unknown node type %q", n.Type))
		}
		nodeByID[n.ID] = n
		if n.Type == NodeEntry {
			entryIDs = append(entryIDs, n.ID)
		}
	}

	// Rule 1: Single entry node matching doc.Start.
	if len(entryIDs) != 1 {
		add(CodeEntryCount, "", fmt.Sprintf("flow must have exactly 1 entry node, found %d", len(entryIDs)))
	}
	if doc.Start == "" {
		add(CodeStartMismatch, "", "flow start node must not be empty")
	} else if _, ok := nodeByID[doc.Start]; !ok {
		add(CodeStartMismatch, doc.Start, fmt.Sprintf("start node %q does not exist", doc.Start))
	} else if len(entryIDs) == 1 && doc.Start != entryIDs[0] {
		add(CodeStartMismatch, doc.Start, fmt.Sprintf("start node %q does not match entry node %q", doc.Start, entryIDs[0]))
	}

	// Rule 2: Valid edges + outgoing adjacency map.
	adj := make(map[string][]string, len(nodeByID))
	for _, n := range doc.Nodes {
		if n.ID == "" {
			continue
		}
		edges := NodeEdges(n)
		for _, e := range edges {
			if _, ok := nodeByID[e.To]; !ok {
				add(CodeInvalidEdge, n.ID, fmt.Sprintf("edge %s points to missing node %q", e.Label, e.To))
				continue
			}
			adj[n.ID] = append(adj[n.ID], e.To)
		}
		// Non-terminal nodes must have at least one outgoing edge.
		if IsValidNodeType(n.Type) && !IsTerminalNode(n.Type) && len(edges) == 0 {
			add(CodeDeadEnd, n.ID, fmt.Sprintf("non-terminal node %q (%s) has no outgoing edges", n.ID, n.Type))
		}
		// Rule: in_queue_loop must have an explicit exit edge.
		if n.Type == NodeInQueueLoop {
			exitTarget := n.On["exit"]
			if exitTarget == "" {
				exitTarget = n.On["timeout"]
			}
			if exitTarget == "" {
				exitTarget = n.On["callback"]
			}
			if exitTarget == "" {
				add(CodeInQueueMissingExit, n.ID, "in_queue_loop must define an exit edge (on.exit, on.timeout, or on.callback)")
			}
		}
		// Reference checks.
		validateReferences(n, refs, add)
	}

	// Rule 3: Reachability from doc.Start.
	reachable := make(map[string]bool, len(nodeByID))
	if _, ok := nodeByID[doc.Start]; ok {
		queue := []string{doc.Start}
		reachable[doc.Start] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, next := range adj[cur] {
				if !reachable[next] {
					reachable[next] = true
					queue = append(queue, next)
				}
			}
		}
		for _, n := range doc.Nodes {
			if n.ID != "" && !reachable[n.ID] {
				add(CodeUnreachableNode, n.ID, fmt.Sprintf("node %q is unreachable from start %q", n.ID, doc.Start))
			}
		}
	}

	// Rule 4: Every reachable node must have a path to a terminal node.
	canReachTerminal := make(map[string]bool, len(nodeByID))
	revAdj := make(map[string][]string, len(nodeByID))
	var termQueue []string
	for id, n := range nodeByID {
		if IsTerminalNode(n.Type) {
			canReachTerminal[id] = true
			termQueue = append(termQueue, id)
		}
		for _, next := range adj[id] {
			revAdj[next] = append(revAdj[next], id)
		}
	}
	for len(termQueue) > 0 {
		cur := termQueue[0]
		termQueue = termQueue[1:]
		for _, prev := range revAdj[cur] {
			if !canReachTerminal[prev] {
				canReachTerminal[prev] = true
				termQueue = append(termQueue, prev)
			}
		}
	}
	for _, n := range doc.Nodes {
		if reachable[n.ID] && !canReachTerminal[n.ID] {
			add(CodeNoTerminalPath, n.ID, fmt.Sprintf("node %q has no path to a terminal node (transfer_acd, voicemail, disconnect)", n.ID))
		}
	}

	// Rule 5: No cycles without at least one wait node.
	checkCyclesWithoutWait(doc.Nodes, nodeByID, adj, reachable, add)

	// Rule 6: Expressions valid & variables defined before read.
	validateVariablesAndExpressions(doc, nodeByID, adj, add)

	return ValidationResult{
		Valid:  len(issues) == 0,
		Issues: issues,
	}
}

func validateReferences(n api.FlowNode, refs References, add func(code, nodeID, msg string)) {
	check := func(set map[string]bool, kind, id string) {
		if set == nil || id == "" {
			return
		}
		if !set[id] {
			add(CodeMissingReference, n.ID, fmt.Sprintf("referenced %s %q does not exist", kind, id))
		}
	}

	switch n.Type {
	case NodeTransferACD:
		check(refs.Queues, "queue", configString(n.Config, "vq"))
		if iq := configString(n.Config, "in_queue_flow"); iq != "" && refs.Modules != nil {
			check(refs.Modules, "in_queue_flow", iq)
		}
	case NodeSetSkillPriority:
		for _, sk := range extractSkills(n.Config) {
			check(refs.Skills, "skill", sk.ID)
		}
	case NodeDataAction:
		check(refs.Actions, "action", configString(n.Config, "action_id"))
	case NodePlayPrompt:
		check(refs.Prompts, "prompt", configString(n.Config, "prompt_id"))
	case NodeCallModule:
		check(refs.Modules, "module", configString(n.Config, "module_id"))
	case NodeScheduleCheck:
		check(refs.Schedules, "schedule", configString(n.Config, "group"))
	case NodeEmergencyCheck:
		check(refs.EmergencyGroups, "emergency_group", configString(n.Config, "group"))
	case NodeDataTableLookup:
		check(refs.DataTables, "data_table", configString(n.Config, "table"))
	}
}

func checkCyclesWithoutWait(
	nodes []api.FlowNode,
	nodeByID map[string]api.FlowNode,
	adj map[string][]string,
	reachable map[string]bool,
	add func(code, nodeID, msg string),
) {
	// 3-color DFS over non-wait nodes only: a cycle among non-wait nodes has no wait node.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int, len(nodeByID))
	reported := make(map[string]bool)

	var dfs func(id string)
	dfs = func(id string) {
		color[id] = visiting
		for _, next := range adj[id] {
			nn, ok := nodeByID[next]
			if !ok || IsWaitNode(nn.Type) {
				continue
			}
			switch color[next] {
			case visiting:
				if !reported[next] {
					reported[next] = true
					add(CodeCycleWithoutWait, next, fmt.Sprintf("cycle detected at node %q without a wait node", next))
				}
			case unvisited:
				dfs(next)
			}
		}
		color[id] = visited
	}

	for _, n := range nodes {
		if n.ID == "" || !reachable[n.ID] || IsWaitNode(n.Type) {
			continue
		}
		if color[n.ID] == unvisited {
			dfs(n.ID)
		}
	}
}

func validateVariablesAndExpressions(
	doc api.FlowDocument,
	nodeByID map[string]api.FlowNode,
	adj map[string][]string,
	add func(code, nodeID, msg string),
) {
	// Initially declared variables (available from start).
	declared := make(map[string]bool, len(doc.Variables))
	for _, v := range doc.Variables {
		name := normalizeVarName(v.Name)
		if name != "" {
			declared[name] = true
		}
	}

	// Compute the set of defined variables at each node using a fixed-point
	// forward dataflow (intersection across incoming paths so reads on any
	// uninitialized path are caught).
	definedIn := make(map[string]map[string]bool, len(nodeByID))
	if _, ok := nodeByID[doc.Start]; ok {
		definedIn[doc.Start] = copyBoolSet(declared)
		changed := true
		for iter := 0; iter < len(nodeByID)*4+1 && changed; iter++ {
			changed = false
			for _, n := range doc.Nodes {
				inSet, reached := definedIn[n.ID]
				if !reached {
					continue
				}
				outSet := copyBoolSet(inSet)
				for _, w := range nodeWrittenVars(n) {
					outSet[w] = true
				}
				for _, next := range adj[n.ID] {
					existing, seen := definedIn[next]
					if !seen {
						definedIn[next] = copyBoolSet(outSet)
						changed = true
						continue
					}
					inter := intersectBoolSet(existing, outSet)
					if len(inter) != len(existing) {
						definedIn[next] = inter
						changed = true
					}
				}
			}
		}
	}

	// Validate expressions and template reads at each node.
	for _, n := range doc.Nodes {
		if n.ID == "" {
			continue
		}
		available := definedIn[n.ID]
		if available == nil {
			available = declared
		}
		checkVarRead := func(varPath string) {
			if isBuiltinVarNamespace(varPath) {
				return
			}
			norm := normalizeVarName(varPath)
			if !available[norm] {
				add(CodeUndefinedVariable, n.ID, fmt.Sprintf("variable %q may be read before it is defined", varPath))
			}
		}

		// Decision node case conditions.
		if n.Type == NodeDecision {
			for i, c := range extractDecisionCases(n.Config) {
				if strings.TrimSpace(c.When) == "" {
					add(CodeInvalidExpression, n.ID, fmt.Sprintf("decision case[%d] has empty condition", i))
					continue
				}
				vars, err := ExtractExprVars(c.When)
				if err != nil {
					add(CodeInvalidExpression, n.ID, fmt.Sprintf("decision case[%d] invalid expression: %v", i, err))
					continue
				}
				for _, vp := range vars {
					checkVarRead(vp)
				}
			}
		}

		// Variable expression or template in set_variable.
		if n.Type == NodeSetVariable {
			if exprStr := configString(n.Config, "expr"); exprStr != "" {
				vars, err := ExtractExprVars(exprStr)
				if err != nil {
					add(CodeInvalidExpression, n.ID, fmt.Sprintf("set_variable invalid expression: %v", err))
				} else {
					for _, vp := range vars {
						checkVarRead(vp)
					}
				}
			}
		}

		// Template strings across all node configs.
		for _, tmpl := range nodeTemplateStrings(n) {
			vars, err := ExtractTemplateVars(tmpl)
			if err != nil {
				add(CodeInvalidExpression, n.ID, fmt.Sprintf("invalid template %q: %v", tmpl, err))
				continue
			}
			for _, vp := range vars {
				checkVarRead(vp)
			}
		}
	}
}

func nodeWrittenVars(n api.FlowNode) []string {
	var out []string
	switch n.Type {
	case NodeSetVariable:
		if name := configString(n.Config, "name"); name != "" {
			out = append(out, normalizeVarName(name))
		}
	case NodeCollectInput:
		if name := configString(n.Config, "store_as"); name != "" {
			out = append(out, normalizeVarName(name))
		}
	case NodeDataAction, NodeDataTableLookup, NodeAIBot:
		for _, target := range configStringMap(n.Config, "outputs") {
			if target != "" {
				out = append(out, normalizeVarName(target))
			}
		}
	}
	sort.Strings(out)
	return out
}

func nodeTemplateStrings(n api.FlowNode) []string {
	var tmpls []string
	for _, key := range []string{"text", "prompt", "message", "value", "key", "url"} {
		if s := configString(n.Config, key); strings.Contains(s, "{{") {
			tmpls = append(tmpls, s)
		}
	}
	for _, v := range configStringMap(n.Config, "inputs") {
		if strings.Contains(v, "{{") {
			tmpls = append(tmpls, v)
		}
	}
	for _, v := range configStringMap(n.Config, "payload") {
		if strings.Contains(v, "{{") {
			tmpls = append(tmpls, v)
		}
	}
	return tmpls
}

func normalizeVarName(path string) string {
	return strings.TrimPrefix(path, "flow.")
}

func isBuiltinVarNamespace(path string) bool {
	return strings.HasPrefix(path, "call.") ||
		strings.HasPrefix(path, "system.") ||
		strings.HasPrefix(path, "input.") ||
		strings.HasPrefix(path, "env.")
}

func copyBoolSet(src map[string]bool) map[string]bool {
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func intersectBoolSet(a, b map[string]bool) map[string]bool {
	out := make(map[string]bool)
	for k, va := range a {
		if va && b[k] {
			out[k] = true
		}
	}
	return out
}
