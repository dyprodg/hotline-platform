package genesys

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed schemas/genesys-eventbridge.json
var schemaFS embed.FS

const schemaURL = "https://github.com/dyprodg/hotline-platform/schemas/genesys-eventbridge.json"

// SchemaJSON returns the raw contract, e.g. to publish it with the docs.
func SchemaJSON() []byte {
	b, err := schemaFS.ReadFile("schemas/genesys-eventbridge.json")
	if err != nil {
		panic(err) // embedded at build time; cannot fail
	}
	return b
}

// Validator checks envelopes against the JSON Schema of their topic.
type Validator struct {
	byPattern map[string]*jsonschema.Schema
}

// DefName returns the schema definition name for a topic pattern, e.g.
// "conversation.acd.end" for "v2.detail.events.conversation.{id}.acd.end".
func DefName(pattern string) string {
	pattern = strings.TrimPrefix(pattern, "v2.detail.events.")
	pattern = strings.TrimPrefix(pattern, "v2.")
	return strings.Replace(pattern, ".{id}", "", 1)
}

// NewValidator compiles the embedded schemas.
func NewValidator() (*Validator, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(SchemaJSON()))
	if err != nil {
		return nil, fmt.Errorf("parse schema: %w", err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(schemaURL, doc); err != nil {
		return nil, err
	}
	v := &Validator{byPattern: map[string]*jsonschema.Schema{}}
	for _, p := range Topics() {
		s, err := c.Compile(schemaURL + "#/$defs/" + DefName(p))
		if err != nil {
			return nil, fmt.Errorf("compile schema for %s: %w", p, err)
		}
		v.byPattern[p] = s
	}
	return v, nil
}

// Validate checks one serialised envelope.
func (v *Validator) Validate(raw []byte) error {
	var head struct {
		DetailType string `json:"detail-type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return fmt.Errorf("not JSON: %w", err)
	}
	pattern, ok := PatternOf(head.DetailType)
	if !ok {
		return fmt.Errorf("unknown topic %q", head.DetailType)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	if err := v.byPattern[pattern].Validate(doc); err != nil {
		return fmt.Errorf("%s: %w", DefName(pattern), err)
	}
	return nil
}
