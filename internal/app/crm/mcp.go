package crm

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/dyprodg/hotline-platform/internal/platform"
	"github.com/dyprodg/hotline-platform/internal/telco"
	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// mcpServer answers MCP JSON-RPC messages for one engine. The HTTP endpoint
// and Call Lab both go through handle, so Call Lab transcripts are real
// protocol exchanges.
type mcpServer struct {
	eng     *telco.Engine
	metrics *api.Metrics // nil: not counted (Call Lab)
}

func newMCPServer(eng *telco.Engine, m *api.Metrics) *mcpServer {
	return &mcpServer{eng: eng, metrics: m}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var null = json.RawMessage("null")

const mcpInstructions = "CRM of HelvetiaTel AG, a fictional Swiss telco; all data is synthetic. " +
	"Find the customer, verify the caller with verify_customer_identity before anything customer-specific, " +
	"and pass the verification_id on. Changes are drafts: read the summary to the caller, then confirm_change. " +
	"Escalated or denied outcomes are normal answers: tell the caller the case number or the reason. " +
	"A customer who wants to leave: schedule_cancellation names the end date and any fee; " +
	"apply_retention_offer takes a contract under notice back."

// visibleTools are the tools an agent may list and call.
func (m *mcpServer) visibleTools(agent string) []string {
	a, ok := m.eng.Agent(agent)
	if !ok {
		return nil
	}
	if a.Role == api.RoleAIVoiceL1 {
		return api.L1Tools
	}
	return api.AllTools
}

// handle answers one message; ok is false for notifications and responses.
func (m *mcpServer) handle(agent, conversation string, raw json.RawMessage) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.JSONRPC != "2.0" {
		return rpcResponse{JSONRPC: "2.0", ID: null, Error: &rpcError{Code: api.RPCInvalidRequest, Message: "invalid request"}}, true
	}
	// A notification has no id; a response from the client has no method.
	if req.ID == nil || req.Method == "" {
		return rpcResponse{}, false
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := api.MCPDefaultProtocolVersion
		if slices.Contains(api.MCPProtocolVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": api.MCPServerName, "title": "HelvetiaTel CRM", "version": platform.Version},
			"instructions":    mcpInstructions,
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		list := []map[string]any{}
		for _, name := range m.visibleTools(agent) {
			list = append(list, toolsByName[name].descriptor())
		}
		resp.Result = map[string]any{"tools": list}
	case "tools/call":
		result, rpcErr := m.call(agent, conversation, req.Params)
		if rpcErr != nil {
			resp.Error = rpcErr
		} else {
			resp.Result = result
		}
	default:
		resp.Error = &rpcError{Code: api.RPCMethodNotFound, Message: "method not found"}
	}
	return resp, true
}

// inputError is a mistake in the arguments the model should correct.
type inputError string

func (e inputError) Error() string { return string(e) }
func errInput(msg string) error    { return inputError(msg) }

// callResult is the MCP CallToolResult.
type callResult struct {
	Content           []textContent  `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	IsError           bool           `json:"isError"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// call runs a tool. Business outcomes (escalated, denied, verification
// needed) are results with isError false; input mistakes are results with
// isError true; unknown tools and schema violations are JSON-RPC errors.
func (m *mcpServer) call(agent, conversation string, params json.RawMessage) (*callResult, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      struct {
			ConversationID string `json:"conversation_id"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{Code: api.RPCInvalidParams, Message: "invalid params"}
	}
	t := toolsByName[p.Name]
	if t == nil || !slices.Contains(m.visibleTools(agent), p.Name) {
		return nil, &rpcError{Code: api.RPCInvalidParams, Message: "unknown tool"}
	}
	start := time.Now()
	outcome := api.MCPCallError
	defer func() {
		if m.metrics != nil {
			m.metrics.MCPCalls.WithLabelValues(t.Name, outcome).Inc()
			m.metrics.MCPCallDuration.WithLabelValues(t.Name).Observe(time.Since(start).Seconds())
		}
	}()
	args := bytes.TrimSpace(p.Arguments)
	if len(args) == 0 || bytes.Equal(args, null) {
		args = []byte("{}")
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(args))
	if err == nil {
		err = t.schema.Validate(doc)
	}
	if err != nil {
		msg := "invalid arguments for " + t.Name
		if len(t.Required) > 0 {
			msg += "; required: " + strings.Join(t.Required, ", ")
		}
		return nil, &rpcError{Code: api.RPCInvalidParams, Message: msg}
	}
	var a toolArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &rpcError{Code: api.RPCInvalidParams, Message: "invalid arguments for " + t.Name}
	}
	if conversation == "" {
		conversation = p.Meta.ConversationID
	}
	c := telco.Caller{Agent: agent, Via: telco.ViaMCP, Conversation: conversation}
	var res toolResult
	if prof, ok := m.eng.Agent(agent); ok && prof.Suspended && t.Name != api.ToolGetMyPolicy {
		res = toolResult{Outcome: api.OutcomeDenied, Say: "This voice agent is suspended by a supervisor; transfer the caller to a human.",
			Data: map[string]any{"reason": "agent suspended"}}
	} else {
		res, err = t.run(m.eng, c, a)
	}
	if err != nil {
		res = errorResult(err)
	}
	// Input mistakes and outages have no business outcome.
	failed := res.Outcome == ""
	if !failed {
		outcome = string(res.Outcome)
	}
	m.eng.PublishMCPCall(c, failed)
	return toResult(res, failed), nil
}

// errorResult turns a refusal into what the voice agent can work with.
func errorResult(err error) toolResult {
	var in inputError
	if errors.As(err, &in) {
		return toolResult{Say: in.Error() + "."}
	}
	switch telco.CodeOf(err) {
	case api.ErrVerificationRequired:
		return toolResult{Outcome: api.OutcomeVerificationRequired,
			Say:  "I need to verify the caller first: ask for postcode and date of birth, then call verify_customer_identity.",
			Data: map[string]any{"reason": err.Error()}}
	case api.ErrForbidden, api.ErrFourEyes:
		return toolResult{Outcome: api.OutcomeDenied, Say: "This is not allowed: " + err.Error() + ".",
			Data: map[string]any{"reason": err.Error()}}
	case api.ErrNotFound, api.ErrBadRequest, api.ErrConflict:
		return toolResult{Say: capitalise(err.Error()) + "."}
	default:
		return toolResult{Say: "The CRM is not available right now; apologise and offer a call back."}
	}
}

func capitalise(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// toResult renders the spoken sentence plus a DATA line (an LLM may see
// only the text) and the same data as structuredContent.
func toResult(r toolResult, isError bool) *callResult {
	data := map[string]any{}
	if r.Data != nil {
		if b, err := json.Marshal(r.Data); err == nil {
			_ = json.Unmarshal(b, &data)
		}
	}
	if !isError {
		data["outcome"] = string(r.Outcome)
	} else {
		data["error"] = r.Say
	}
	compact, _ := json.Marshal(data)
	return &callResult{
		Content:           []textContent{{Type: "text", Text: r.Say + "\nDATA: " + string(compact)}},
		StructuredContent: data,
		IsError:           isError,
	}
}

// --- HTTP -----------------------------------------------------------------

// MCPHandler returns the MCP endpoint (port 8090): JSON-RPC 2.0 over
// Streamable HTTP, stateless (no Mcp-Session-Id), JSON answers only.
func (s *Service) MCPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", s.serveMCP)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, api.ErrBadRequest, "use POST")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, api.ErrNotFound, "no such route")
	})
	return s.count("mcp", s.checkOrigin(limitBody(mux)))
}

// checkOrigin refuses browsers from unknown origins (DNS rebinding).
func (s *Service) checkOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && !slices.Contains(s.cfg.MCPAllowedOrigins, o) {
			writeError(w, http.StatusForbidden, api.ErrForbidden, "origin not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP is the peer address. Behind the ingress it is the ingress pod,
// which still bounds a brute force through it.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// rpcFail refuses a request before any message is read (invalid request).
func rpcFail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, rpcResponse{JSONRPC: "2.0", ID: null, Error: &rpcError{Code: api.RPCInvalidRequest, Message: msg}})
}

func (s *Service) serveMCP(w http.ResponseWriter, r *http.Request) {
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !slices.Contains(api.MCPProtocolVersions, v) {
		rpcFail(w, http.StatusBadRequest, "unsupported MCP-Protocol-Version")
		return
	}
	ip := clientIP(r)
	if s.authFails.blocked(ip) {
		s.metrics.MCPAuthFailures.Inc()
		w.Header().Set("Retry-After", "60")
		rpcFail(w, http.StatusTooManyRequests, "too many failed authentications")
		return
	}
	agent, ok := s.tokens.authenticate(r.Header.Get("Authorization"))
	if !ok {
		s.authFails.fail(ip)
		s.metrics.MCPAuthFailures.Inc()
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+api.MCPRealm+`"`)
		rpcFail(w, http.StatusUnauthorized, "missing or unknown bearer token")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		rpcFail(w, http.StatusRequestEntityTooLarge, "request too large")
		return
	}
	out, batch, perr := s.mcp.handleBody(agent, body)
	switch {
	case perr != nil:
		writeJSON(w, http.StatusBadRequest, perr)
	case len(out) == 0: // notifications and responses only
		w.WriteHeader(http.StatusAccepted)
	case batch:
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusOK, out[0])
	}
}

// maxBatch bounds a JSON-RPC batch.
const maxBatch = 20

// handleBody answers a single message or a batch.
func (m *mcpServer) handleBody(agent string, body []byte) ([]rpcResponse, bool, *rpcResponse) {
	body = bytes.TrimSpace(body)
	batch := len(body) > 0 && body[0] == '['
	var msgs []json.RawMessage
	var err error
	if batch {
		err = json.Unmarshal(body, &msgs)
	} else {
		var one json.RawMessage
		err = json.Unmarshal(body, &one)
		msgs = []json.RawMessage{one}
	}
	if err != nil || len(msgs) == 0 || len(msgs) > maxBatch {
		return nil, batch, &rpcResponse{JSONRPC: "2.0", ID: null, Error: &rpcError{Code: api.RPCParseError, Message: "parse error"}}
	}
	var out []rpcResponse
	for _, msg := range msgs {
		if resp, ok := m.handle(agent, "", msg); ok {
			out = append(out, resp)
		}
	}
	return out, batch, nil
}
