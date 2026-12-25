package edu

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

// Default bounds of strings, in characters.
const (
	maxStringLen  = 200
	maxTextLen    = 2000
	minKeywordLen = 3
)

// patterns are the string patterns an edu tag can name.
var patterns = map[string]*regexp.Regexp{
	"id":       regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`),
	"version":  regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`),
	"currency": regexp.MustCompile(`^[A-Z]{3}$`),
}

var (
	textType     = reflect.TypeFor[Text]()
	keywordsType = reflect.TypeFor[Keywords]()
	enumType     = reflect.TypeFor[enum]()
)

// fieldRule is what the tags of a pack field say about it.
type fieldRule struct {
	name     string // JSON name
	desc     string
	optional bool
	pattern  string
	constant string
	min, max *int
}

func ruleOf(f reflect.StructField) fieldRule {
	name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
	r := fieldRule{name: name, desc: f.Tag.Get("desc"), optional: strings.Contains(opts, "omit")}
	tag := f.Tag.Get("edu")
	if tag == "" {
		return r
	}
	for opt := range strings.SplitSeq(tag, ",") {
		key, value, _ := strings.Cut(opt, "=")
		switch key {
		case "pattern":
			r.pattern = value
		case "const":
			r.constant = value
		case "min":
			r.min = tagInt(value)
		case "max":
			r.max = tagInt(value)
		}
	}
	return r
}

func tagInt(s string) *int {
	n, err := strconv.Atoi(s)
	if err != nil {
		panic("edu: bad struct tag: " + err.Error()) // a typo in types.go; every test hits it
	}
	return &n
}

// JSONSchema returns the JSON Schema (draft 2020-12) of an edu-pack.v1
// document. It is built from the Go types, so it always matches what
// ImportJSON accepts. References between ids and the languages a text needs
// are beyond JSON Schema; ValidatePack checks those.
//
// The caller owns the returned map.
func JSONSchema() map[string]any {
	defs := map[string]any{}
	root := structSchema(reflect.TypeFor[Pack](), defs)
	root["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	root["$id"] = "urn:hotline-platform:" + SchemaVersion
	root["title"] = SchemaVersion
	root["description"] = "Training pack of the edu suite: products, rules, callers, practice calls, modules and quests of one client."
	root["$defs"] = defs
	return root
}

// structSchema describes a struct and adds the types it uses to defs.
func structSchema(t reflect.Type, defs map[string]any) map[string]any {
	props := map[string]any{}
	required := []any{}
	for f := range t.Fields() {
		r := ruleOf(f)
		s := typeSchema(f.Type, r, defs)
		if r.desc != "" {
			s["description"] = r.desc
		}
		props[r.name] = s
		if !r.optional {
			required = append(required, r.name)
		}
	}
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func typeSchema(t reflect.Type, r fieldRule, defs map[string]any) map[string]any {
	switch {
	case t == textType:
		defs[t.Name()] = languageSchema("Copy per language. Fill every language of the pack.",
			map[string]any{"type": "string", "minLength": 1, "maxLength": maxTextLen})
		return ref(t)
	case t == keywordsType:
		defs[t.Name()] = languageSchema("Lower-case word stems per language. Fill every language of the pack.",
			map[string]any{"type": "array", "minItems": 1,
				"items": map[string]any{"type": "string", "minLength": minKeywordLen, "maxLength": maxStringLen}})
		return ref(t)
	case t.Implements(enumType):
		values := []any{}
		for _, v := range reflect.Zero(t).Interface().(enum).values() {
			values = append(values, v)
		}
		return map[string]any{"type": "string", "enum": values}
	}
	//exhaustive:ignore
	switch t.Kind() {
	case reflect.Struct:
		if _, done := defs[t.Name()]; !done {
			defs[t.Name()] = structSchema(t, defs)
		}
		return ref(t)
	case reflect.Slice:
		// The bounds belong to the list, the pattern to its items.
		s := map[string]any{"type": "array", "items": typeSchema(t.Elem(), fieldRule{pattern: r.pattern}, defs)}
		bounds(s, r, "minItems", "maxItems")
		return s
	case reflect.Int:
		s := map[string]any{"type": "integer"}
		bounds(s, r, "minimum", "maximum")
		return s
	case reflect.Bool:
		s := map[string]any{"type": "boolean"}
		if r.constant != "" {
			s["const"] = r.constant == "true"
		}
		return s
	case reflect.String:
		s := map[string]any{"type": "string"}
		switch {
		case r.constant != "":
			s["const"] = r.constant
		case r.pattern != "":
			s["pattern"] = patterns[r.pattern].String()
		default:
			s["minLength"], s["maxLength"] = 1, maxStringLen
		}
		return s
	}
	panic("edu: no JSON Schema for " + t.String()) // a new field type in types.go
}

func bounds(s map[string]any, r fieldRule, minKey, maxKey string) {
	if r.min != nil {
		s[minKey] = *r.min
	}
	if r.max != nil {
		s[maxKey] = *r.max
	}
}

func ref(t reflect.Type) map[string]any { return map[string]any{"$ref": "#/$defs/" + t.Name()} }

func languageSchema(desc string, value map[string]any) map[string]any {
	props := map[string]any{}
	for _, l := range LangDE.values() {
		props[l] = value
	}
	return map[string]any{"type": "object", "description": desc, "properties": props,
		"additionalProperties": false, "minProperties": 1}
}
