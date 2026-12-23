package integrations

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Template and JSONPath errors.
var (
	ErrHeaderInjection = errors.New("integrations: CR/LF/NUL rejected in header")
	ErrTemplateSyntax  = errors.New("integrations: invalid template syntax")
	ErrJSONPathSyntax  = errors.New("integrations: invalid JSONPath expression")
	ErrJSONPathMissing = errors.New("integrations: JSONPath target not found")
)

const maxTemplateLen = 8192

// validateHeaderValue rejects CR, LF, or NUL bytes in header names and values.
func validateHeaderValue(name, val string) error {
	if name == "" {
		return fmt.Errorf("%w: empty header name", ErrHeaderInjection)
	}
	if strings.ContainsAny(name, "\r\n\x00: ") {
		return fmt.Errorf("%w: invalid header name %q", ErrHeaderInjection, name)
	}
	if strings.ContainsAny(val, "\r\n\x00") {
		return fmt.Errorf("%w: control character in header %q", ErrHeaderInjection, name)
	}
	return nil
}

// lookupVar resolves a dotted path such as "input.customer_id" or "base_url".
func lookupVar(vars map[string]any, path string) (any, bool) {
	if path == "" || vars == nil {
		return nil, false
	}
	parts := strings.Split(path, ".")
	var cur any = vars
	for _, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		v, exists := m[p]
		if !exists {
			return nil, false
		}
		cur = v
	}
	return cur, true
}

func stringify(v any) string {
	switch tv := v.(type) {
	case nil:
		return ""
	case string:
		return tv
	case bool:
		return strconv.FormatBool(tv)
	case int:
		return strconv.Itoa(tv)
	case int64:
		return strconv.FormatInt(tv, 10)
	case float64:
		return strconv.FormatFloat(tv, 'f', -1, 64)
	default:
		b, err := json.Marshal(tv)
		if err != nil {
			return fmt.Sprint(tv)
		}
		return string(b)
	}
}

// replacePlaceholders scans tmpl and replaces {{path}} tokens using fn.
func replacePlaceholders(tmpl string, fn func(path string) (string, error)) (string, error) {
	if len(tmpl) > maxTemplateLen {
		return "", fmt.Errorf("%w: template exceeds max length", ErrTemplateSyntax)
	}
	var out strings.Builder
	out.Grow(len(tmpl))

	i := 0
	for i < len(tmpl) {
		start := strings.Index(tmpl[i:], "{{")
		if start < 0 {
			out.WriteString(tmpl[i:])
			break
		}
		out.WriteString(tmpl[i : i+start])
		endRel := strings.Index(tmpl[i+start+2:], "}}")
		if endRel < 0 {
			return "", fmt.Errorf("%w: unclosed '{{'", ErrTemplateSyntax)
		}
		path := strings.TrimSpace(tmpl[i+start+2 : i+start+2+endRel])
		if path == "" {
			return "", fmt.Errorf("%w: empty placeholder", ErrTemplateSyntax)
		}
		repl, err := fn(path)
		if err != nil {
			return "", err
		}
		out.WriteString(repl)
		i = i + start + 2 + endRel + 2
	}
	return out.String(), nil
}

// RenderURL renders a URL template with context-aware escaping:
//   - A leading {{base_url}} placeholder is substituted unencoded (must be a valid URL).
//   - Path segment placeholders are encoded with url.PathEscape.
//   - Query parameter placeholders are encoded with url.QueryEscape.
func RenderURL(tmpl string, vars map[string]any) (string, error) {
	t := strings.TrimSpace(tmpl)
	prefix := ""
	if strings.HasPrefix(t, "{{base_url}}") {
		v, ok := lookupVar(vars, "base_url")
		if !ok {
			return "", fmt.Errorf("%w: missing base_url", ErrTemplateSyntax)
		}
		base := strings.TrimSuffix(stringify(v), "/")
		if _, err := url.ParseRequestURI(base); err != nil {
			return "", fmt.Errorf("%w: invalid base_url: %w", ErrInvalidURL, err)
		}
		prefix = base
		t = t[len("{{base_url}}"):]
	}

	// Split query and path parts before substitution so escaping matches context.
	pathPart := t
	queryPart := ""
	if qIdx := strings.IndexByte(t, '?'); qIdx >= 0 {
		pathPart = t[:qIdx]
		queryPart = t[qIdx+1:]
	}

	renderedPath, err := replacePlaceholders(pathPart, func(path string) (string, error) {
		v, ok := lookupVar(vars, path)
		if !ok {
			return "", fmt.Errorf("%w: missing variable %q", ErrTemplateSyntax, path)
		}
		return url.PathEscape(stringify(v)), nil
	})
	if err != nil {
		return "", err
	}

	var renderedQuery string
	if queryPart != "" {
		renderedQuery, err = replacePlaceholders(queryPart, func(path string) (string, error) {
			v, ok := lookupVar(vars, path)
			if !ok {
				return "", fmt.Errorf("%w: missing variable %q", ErrTemplateSyntax, path)
			}
			return url.QueryEscape(stringify(v)), nil
		})
		if err != nil {
			return "", err
		}
	}

	full := prefix + renderedPath
	if renderedQuery != "" {
		full += "?" + renderedQuery
	}
	return full, nil
}

// RenderBody renders a JSON body template with context-aware JSON escaping.
// Values placed inside double quotes (e.g. "name": "{{input.name}}") have their
// JSON string escaping applied without adding duplicate quotes. Values placed
// outside quotes (e.g. "count": {{input.count}}) are JSON-marshaled as literals.
func RenderBody(tmpl string, vars map[string]any) (string, error) {
	if tmpl == "" {
		return "", nil
	}
	if len(tmpl) > maxTemplateLen {
		return "", fmt.Errorf("%w: template exceeds max length", ErrTemplateSyntax)
	}

	var out strings.Builder
	out.Grow(len(tmpl))

	inString := false
	escaped := false
	i := 0
	for i < len(tmpl) {
		if i+1 < len(tmpl) && tmpl[i] == '{' && tmpl[i+1] == '{' {
			endRel := strings.Index(tmpl[i+2:], "}}")
			if endRel < 0 {
				return "", fmt.Errorf("%w: unclosed '{{'", ErrTemplateSyntax)
			}
			path := strings.TrimSpace(tmpl[i+2 : i+2+endRel])
			if path == "" {
				return "", fmt.Errorf("%w: empty placeholder", ErrTemplateSyntax)
			}
			v, ok := lookupVar(vars, path)
			if !ok {
				return "", fmt.Errorf("%w: missing variable %q", ErrTemplateSyntax, path)
			}
			if inString {
				b, err := json.Marshal(stringify(v))
				if err != nil {
					return "", err
				}
				// Strip the surrounding quotes added by json.Marshal.
				out.Write(b[1 : len(b)-1])
			} else {
				b, err := json.Marshal(v)
				if err != nil {
					return "", err
				}
				out.Write(b)
			}
			i = i + 2 + endRel + 2
			continue
		}

		ch := tmpl[i]
		out.WriteByte(ch)
		switch {
		case escaped:
			escaped = false
		case ch == '\\' && inString:
			escaped = true
		case ch == '"':
			inString = !inString
		}
		i++
	}
	return out.String(), nil
}

// RenderHeaders expands header templates and rejects any CR, LF, or NUL bytes.
func RenderHeaders(headers map[string]string, vars map[string]any) (http.Header, error) {
	out := make(http.Header, len(headers))
	for k, v := range headers {
		rendered, err := replacePlaceholders(v, func(path string) (string, error) {
			val, ok := lookupVar(vars, path)
			if !ok {
				return "", fmt.Errorf("%w: missing variable %q", ErrTemplateSyntax, path)
			}
			return stringify(val), nil
		})
		if err != nil {
			return nil, err
		}
		if err := validateHeaderValue(k, rendered); err != nil {
			return nil, err
		}
		out.Set(k, rendered)
	}
	return out, nil
}

// EvalJSONPath evaluates the small JSONPath subset supported by v4 Data Actions:
//   - root: $
//   - field access: $.a.b
//   - array index: $.items[0] or [0]
//   - wildcard projection: $.items[*] or $.items[*].name
//   - length helper: $.cases.length() or $.length()
func EvalJSONPath(doc any, expr string) (any, error) {
	e := strings.TrimSpace(expr)
	if e == "" || !strings.HasPrefix(e, "$") {
		return nil, fmt.Errorf("%w: %q must start with '$'", ErrJSONPathSyntax, expr)
	}
	return evalJSONPathTokens(doc, e[1:])
}

func evalJSONPathTokens(cur any, rest string) (any, error) {
	if rest == "" {
		return cur, nil
	}

	if strings.HasPrefix(rest, ".") {
		rest = rest[1:]
		if strings.HasPrefix(rest, "length()") {
			length, err := jsonLength(cur)
			if err != nil {
				return nil, err
			}
			return evalJSONPathTokens(length, rest[len("length()"):])
		}
		end := strings.IndexAny(rest, ".[")
		var key, next string
		if end < 0 {
			key = rest
			next = ""
		} else {
			key = rest[:end]
			next = rest[end:]
		}
		if key == "" {
			return nil, fmt.Errorf("%w: empty field name", ErrJSONPathSyntax)
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: cannot access field %q on %T", ErrJSONPathMissing, key, cur)
		}
		val, exists := m[key]
		if !exists {
			return nil, fmt.Errorf("%w: field %q not found", ErrJSONPathMissing, key)
		}
		return evalJSONPathTokens(val, next)
	}

	if strings.HasPrefix(rest, "[") {
		closeIdx := strings.IndexByte(rest, ']')
		if closeIdx < 0 {
			return nil, fmt.Errorf("%w: unclosed '['", ErrJSONPathSyntax)
		}
		inside := strings.TrimSpace(rest[1:closeIdx])
		next := rest[closeIdx+1:]

		arr, ok := cur.([]any)
		if !ok {
			return nil, fmt.Errorf("%w: cannot index %T", ErrJSONPathMissing, cur)
		}
		if inside == "*" {
			if next == "" {
				cp := make([]any, len(arr))
				copy(cp, arr)
				return cp, nil
			}
			// If .length() directly follows [*], return the array length.
			if next == ".length()" {
				return len(arr), nil
			}
			projected := make([]any, 0, len(arr))
			for _, item := range arr {
				v, err := evalJSONPathTokens(item, next)
				if err != nil {
					return nil, err
				}
				projected = append(projected, v)
			}
			return projected, nil
		}

		idx, err := strconv.Atoi(inside)
		if err != nil || idx < 0 {
			return nil, fmt.Errorf("%w: invalid array index %q", ErrJSONPathSyntax, inside)
		}
		if idx >= len(arr) {
			return nil, fmt.Errorf("%w: index %d out of range (len %d)", ErrJSONPathMissing, idx, len(arr))
		}
		return evalJSONPathTokens(arr[idx], next)
	}

	return nil, fmt.Errorf("%w: unexpected token %q", ErrJSONPathSyntax, rest)
}

func jsonLength(v any) (int, error) {
	switch tv := v.(type) {
	case []any:
		return len(tv), nil
	case map[string]any:
		return len(tv), nil
	case string:
		return len(tv), nil
	case nil:
		return 0, nil
	default:
		return 0, fmt.Errorf("%w: length() unsupported on %T", ErrJSONPathMissing, v)
	}
}
