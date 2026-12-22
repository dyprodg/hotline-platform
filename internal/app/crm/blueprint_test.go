package crm

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

const blueprints = "../../../deploy/elevenlabs"

type mcpBlueprint struct {
	Config struct {
		Name                string `json:"name"`
		Description         string `json:"description"`
		URL                 string `json:"url"`
		Transport           string `json:"transport"`
		ApprovalPolicy      string `json:"approval_policy"`
		SecretToken         map[string]string
		RequestMeta         map[string]map[string]string `json:"request_meta"`
		ResponseTimeoutSecs int                          `json:"response_timeout_secs"`
		ToolCallSound       string                       `json:"tool_call_sound"`
		Overrides           []map[string]any             `json:"tool_config_overrides"`
	} `json:"config"`
}

func readBlueprint(t *testing.T, name string, v any) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(blueprints, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return b
}

// The blueprints match the server: required fields, the approval policy,
// override tool names the token can see, and no secret.
func TestBlueprintParity(t *testing.T) {
	for name, tools := range map[string][]string{"mcp-server-l1.json": api.L1Tools, "mcp-server-l2.json": api.L2Tools} {
		var bp mcpBlueprint
		raw := readBlueprint(t, name, &bp)
		var loose map[string]map[string]any
		_ = json.Unmarshal(raw, &loose)
		c := bp.Config
		if c.Transport != "STREAMABLE_HTTP" || c.ApprovalPolicy != "auto_approve_all" || c.Name == "" || c.Description == "" {
			t.Errorf("%s: transport %q approval %q", name, c.Transport, c.ApprovalPolicy)
		}
		if !strings.HasPrefix(c.URL, "https://") || !strings.HasSuffix(c.URL, "/mcp") {
			t.Errorf("%s: url %q must be https and end in /mcp", name, c.URL)
		}
		if tok, ok := loose["config"]["secret_token"].(map[string]any); !ok || tok["secret_id"] != "SET_BY_OWNER" || len(tok) != 1 {
			t.Errorf("%s: secret_token %v", name, loose["config"]["secret_token"])
		}
		if c.RequestMeta["conversation_id"]["variable_name"] != "system__conversation_id" {
			t.Errorf("%s: request_meta %v", name, c.RequestMeta)
		}
		if c.ResponseTimeoutSecs < 5 || c.ResponseTimeoutSecs > 30 || c.ToolCallSound != "typing" {
			t.Errorf("%s: timeout %d sound %q", name, c.ResponseTimeoutSecs, c.ToolCallSound)
		}
		if len(c.Overrides) == 0 {
			t.Errorf("%s: no tool overrides", name)
		}
		for _, o := range c.Overrides {
			tool, _ := o["tool_name"].(string)
			if !slices.Contains(tools, tool) || toolsByName[tool] == nil {
				t.Errorf("%s: override for %q, which this token cannot see", name, tool)
			}
			if o["tool_call_sound"] != "typing" {
				t.Errorf("%s: %s without the typing sound", name, tool)
			}
		}
	}

	type agent struct {
		Name               string `json:"name"`
		ConversationConfig struct {
			Agent struct {
				Language     string `json:"language"`
				FirstMessage string `json:"first_message"`
				Prompt       struct {
					Prompt       string                     `json:"prompt"`
					MCPServerIDs []string                   `json:"mcp_server_ids"`
					BuiltInTools map[string]json.RawMessage `json:"built_in_tools"`
				} `json:"prompt"`
			} `json:"agent"`
			TTS struct {
				VoiceID string `json:"voice_id"`
			} `json:"tts"`
		} `json:"conversation_config"`
	}
	var l1, l2 agent
	readBlueprint(t, "agent-l1-telco.json", &l1)
	readBlueprint(t, "agent-l2-specialist.json", &l2)
	for _, a := range []agent{l1, l2} {
		ag := a.ConversationConfig.Agent
		if a.Name == "" || ag.FirstMessage == "" || len(ag.Prompt.Prompt) < 200 || len(ag.Prompt.MCPServerIDs) != 1 {
			t.Errorf("agent %q incomplete", a.Name)
		}
		for _, tool := range []string{api.ToolVerifyCustomerIdentity} {
			if !strings.Contains(ag.Prompt.Prompt, tool) {
				t.Errorf("agent %q prompt does not mention %s", a.Name, tool)
			}
		}
	}
	if v1, v2 := l1.ConversationConfig.TTS.VoiceID, l2.ConversationConfig.TTS.VoiceID; v1 == "" || v1 == v2 {
		t.Errorf("the level-2 voice must differ: %q %q", v1, v2)
	}
	var transfer struct {
		Params struct {
			SystemToolType string `json:"system_tool_type"`
			Transfers      []struct {
				AgentID                   string `json:"agent_id"`
				Condition                 string `json:"condition"`
				EnableTransferredFirstMsg bool   `json:"enable_transferred_agent_first_message"`
				PreserveVoiceSettings     bool   `json:"preserve_voice_settings"`
				TransferMessage           string `json:"transfer_message"`
			} `json:"transfers"`
		} `json:"params"`
	}
	if err := json.Unmarshal(l1.ConversationConfig.Agent.Prompt.BuiltInTools["transfer_to_agent"], &transfer); err != nil ||
		transfer.Params.SystemToolType != "transfer_to_agent" || len(transfer.Params.Transfers) != 1 {
		t.Fatalf("transfer_to_agent: %+v %v", transfer, err)
	}
	tr := transfer.Params.Transfers[0]
	if tr.AgentID != "SET_BY_OWNER" || tr.Condition == "" || !tr.EnableTransferredFirstMsg || tr.PreserveVoiceSettings {
		t.Errorf("transfer: %+v", tr)
	}
	for _, tool := range []string{api.ToolListL2Queue, api.ToolDecideCase} {
		if strings.Contains(l1.ConversationConfig.Agent.Prompt.Prompt, tool) {
			t.Errorf("the level-1 prompt mentions %s, which its token cannot see", tool)
		}
	}
}

// No secret, token-like or high-entropy value in any blueprint.
func TestBlueprintsHoldNoSecrets(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(blueprints, "*"))
	if err != nil || len(files) < 5 {
		t.Fatalf("blueprints: %v %v", files, err)
	}
	word := regexp.MustCompile(`[A-Za-z0-9_+/=-]{20,}`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range word.FindAll(b, -1) {
			// Lower-case paths and names are not secrets; hex and base64 are.
			path := strings.ContainsAny(string(w), "/-") && regexp.MustCompile(`^[a-z0-9_./-]+$`).Match(w)
			if entropy(string(w)) > 3.5 && !path && !regexp.MustCompile(`^[a-z_]+$|^SET_BY_OWNER`).Match(w) {
				t.Errorf("%s: high-entropy value %q", filepath.Base(f), w)
			}
		}
		for _, bad := range []string{"sk_", "xi-api-key", "Bearer ey"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s contains %q", filepath.Base(f), bad)
			}
		}
	}
}

// entropy is the Shannon entropy per character.
func entropy(s string) float64 {
	n := map[rune]float64{}
	for _, r := range s {
		n[r]++
	}
	var h float64
	for _, c := range n {
		p := c / float64(len(s))
		h -= p * math.Log2(p)
	}
	return h
}
