package flowengine

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Safety bounds for the hand-written expression parser and template interpolator.
const (
	MaxExprLength = 1024
	MaxExprDepth  = 16
	MaxExprTokens = 128
	MaxTemplateLen = 4096
)

var (
	// ErrExprTooLong is returned when an expression exceeds MaxExprLength bytes.
	ErrExprTooLong = errors.New("expression exceeds maximum length")
	// ErrExprTooDeep is returned when expression nesting exceeds MaxExprDepth.
	ErrExprTooDeep = errors.New("expression exceeds maximum recursion depth")
	// ErrExprTooManyTokens is returned when token count exceeds MaxExprTokens.
	ErrExprTooManyTokens = errors.New("expression exceeds maximum token count")
	// ErrTemplateTooLong is returned when a template exceeds MaxTemplateLen bytes.
	ErrTemplateTooLong = errors.New("template exceeds maximum length")
)

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokIdent
	tokString
	tokNumber
	tokBool
	tokNull
	tokLParen
	tokRParen
	tokLBracket
	tokRBracket
	tokComma
	tokEq
	tokNeq
	tokLt
	tokGt
	tokIn
	tokStartsWith
	tokAnd
	tokOr
)

type token struct {
	kind tokenKind
	val  string
	num  float64
	b    bool
	pos  int
}

func tokenize(input string) ([]token, error) {
	if len(input) > MaxExprLength {
		return nil, fmt.Errorf("%w (%d > %d)", ErrExprTooLong, len(input), MaxExprLength)
	}
	var tokens []token
	i := 0
	n := len(input)

	push := func(t token) error {
		if len(tokens) >= MaxExprTokens {
			return fmt.Errorf("%w (%d)", ErrExprTooManyTokens, MaxExprTokens)
		}
		tokens = append(tokens, t)
		return nil
	}

	for i < n {
		ch := input[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			i++
			continue
		}
		switch ch {
		case '(':
			if err := push(token{kind: tokLParen, val: "(", pos: i}); err != nil {
				return nil, err
			}
			i++
		case ')':
			if err := push(token{kind: tokRParen, val: ")", pos: i}); err != nil {
				return nil, err
			}
			i++
		case '[':
			if err := push(token{kind: tokLBracket, val: "[", pos: i}); err != nil {
				return nil, err
			}
			i++
		case ']':
			if err := push(token{kind: tokRBracket, val: "]", pos: i}); err != nil {
				return nil, err
			}
			i++
		case ',':
			if err := push(token{kind: tokComma, val: ",", pos: i}); err != nil {
				return nil, err
			}
			i++
		case '=':
			if i+1 < n && input[i+1] == '=' {
				if err := push(token{kind: tokEq, val: "==", pos: i}); err != nil {
					return nil, err
				}
				i += 2
			} else {
				return nil, fmt.Errorf("unexpected '=' at position %d (use '==')", i)
			}
		case '!':
			if i+1 < n && input[i+1] == '=' {
				if err := push(token{kind: tokNeq, val: "!=", pos: i}); err != nil {
					return nil, err
				}
				i += 2
			} else {
				return nil, fmt.Errorf("unexpected '!' at position %d", i)
			}
		case '<':
			if err := push(token{kind: tokLt, val: "<", pos: i}); err != nil {
				return nil, err
			}
			i++
		case '>':
			if err := push(token{kind: tokGt, val: ">", pos: i}); err != nil {
				return nil, err
			}
			i++
		case '\'', '"':
			quote := ch
			start := i
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				c := input[i]
				if c == '\\' && i+1 < n {
					next := input[i+1]
					switch next {
					case '\\', '\'', '"':
						sb.WriteByte(next)
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					default:
						sb.WriteByte(next)
					}
					i += 2
					continue
				}
				if c == quote {
					closed = true
					i++
					break
				}
				sb.WriteByte(c)
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string literal at position %d", start)
			}
			if err := push(token{kind: tokString, val: sb.String(), pos: start}); err != nil {
				return nil, err
			}
		default:
			if ch == '-' && i+1 < n && isASCIIDigit(input[i+1]) || isASCIIDigit(ch) {
				start := i
				if ch == '-' {
					i++
				}
				seenDot := false
				for i < n {
					c := input[i]
					if isASCIIDigit(c) {
						i++
					} else if c == '.' && !seenDot {
						seenDot = true
						i++
					} else {
						break
					}
				}
				raw := input[start:i]
				num, err := strconv.ParseFloat(raw, 64)
				if err != nil {
					return nil, fmt.Errorf("invalid number %q at position %d: %w", raw, start, err)
				}
				if err := push(token{kind: tokNumber, val: raw, num: num, pos: start}); err != nil {
					return nil, err
				}
				continue
			}
			if isIdentStart(ch) {
				start := i
				i++
				for i < n && isIdentPart(input[i]) {
					i++
				}
				word := input[start:i]
				switch word {
				case "and":
					if err := push(token{kind: tokAnd, val: word, pos: start}); err != nil {
						return nil, err
					}
				case "or":
					if err := push(token{kind: tokOr, val: word, pos: start}); err != nil {
						return nil, err
					}
				case "in":
					if err := push(token{kind: tokIn, val: word, pos: start}); err != nil {
						return nil, err
					}
				case "starts_with":
					if err := push(token{kind: tokStartsWith, val: word, pos: start}); err != nil {
						return nil, err
					}
				case "true":
					if err := push(token{kind: tokBool, val: word, b: true, pos: start}); err != nil {
						return nil, err
					}
				case "false":
					if err := push(token{kind: tokBool, val: word, b: false, pos: start}); err != nil {
						return nil, err
					}
				case "null", "nil":
					if err := push(token{kind: tokNull, val: word, pos: start}); err != nil {
						return nil, err
					}
				default:
					if strings.HasSuffix(word, ".") || strings.Contains(word, "..") {
						return nil, fmt.Errorf("invalid identifier %q at position %d", word, start)
					}
					if err := push(token{kind: tokIdent, val: word, pos: start}); err != nil {
						return nil, err
					}
				}
				continue
			}
			return nil, fmt.Errorf("unexpected character %q at position %d", ch, i)
		}
	}
	tokens = append(tokens, token{kind: tokEOF, pos: n})
	return tokens, nil
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || isASCIIDigit(c) || c == '.' || c == '-'
}

// Expr is a parsed, immutable expression AST.
type Expr interface {
	eval(vars map[string]any) (any, error)
	collectVars(out *[]string)
}

type literalExpr struct {
	val any
}

func (l literalExpr) eval(_ map[string]any) (any, error) { return l.val, nil }
func (l literalExpr) collectVars(_ *[]string)          {}

type listExpr struct {
	items []Expr
}

func (l listExpr) eval(vars map[string]any) (any, error) {
	out := make([]any, len(l.items))
	for i, item := range l.items {
		v, err := item.eval(vars)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (l listExpr) collectVars(out *[]string) {
	for _, item := range l.items {
		item.collectVars(out)
	}
}

type pathExpr struct {
	path string
}

func (p pathExpr) eval(vars map[string]any) (any, error) {
	v, _ := LookupVar(vars, p.path)
	return v, nil
}

func (p pathExpr) collectVars(out *[]string) {
	*out = append(*out, p.path)
}

type binaryExpr struct {
	op    tokenKind
	left  Expr
	right Expr
}

func (b binaryExpr) collectVars(out *[]string) {
	b.left.collectVars(out)
	b.right.collectVars(out)
}

func (b binaryExpr) eval(vars map[string]any) (any, error) {
	switch b.op {
	case tokAnd:
		lv, err := b.left.eval(vars)
		if err != nil {
			return nil, err
		}
		if !toBool(lv) {
			return false, nil
		}
		rv, err := b.right.eval(vars)
		if err != nil {
			return nil, err
		}
		return toBool(rv), nil
	case tokOr:
		lv, err := b.left.eval(vars)
		if err != nil {
			return nil, err
		}
		if toBool(lv) {
			return true, nil
		}
		rv, err := b.right.eval(vars)
		if err != nil {
			return nil, err
		}
		return toBool(rv), nil
	}

	lv, err := b.left.eval(vars)
	if err != nil {
		return nil, err
	}
	rv, err := b.right.eval(vars)
	if err != nil {
		return nil, err
	}

	switch b.op {
	case tokEq:
		return valuesEqual(lv, rv), nil
	case tokNeq:
		return !valuesEqual(lv, rv), nil
	case tokLt:
		cmp, ok := compareValues(lv, rv)
		return ok && cmp < 0, nil
	case tokGt:
		cmp, ok := compareValues(lv, rv)
		return ok && cmp > 0, nil
	case tokStartsWith:
		ls, lok := lv.(string)
		rs, rok := rv.(string)
		if !lok || !rok {
			return false, nil
		}
		return strings.HasPrefix(ls, rs), nil
	case tokIn:
		return valueIn(lv, rv), nil
	default:
		return nil, fmt.Errorf("unsupported binary operator %d", b.op)
	}
}

type parser struct {
	tokens []token
	pos    int
	depth  int
}

func (p *parser) peek() token {
	if p.pos >= len(p.tokens) {
		return token{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *parser) next() token {
	t := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return t
}

func (p *parser) enter() error {
	p.depth++
	if p.depth > MaxExprDepth {
		return fmt.Errorf("%w (%d)", ErrExprTooDeep, MaxExprDepth)
	}
	return nil
}

func (p *parser) leave() {
	p.depth--
}

// ParseExpr parses a safe boolean/comparison expression into an Expr AST.
func ParseExpr(input string) (Expr, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return nil, errors.New("empty expression")
	}
	tokens, err := tokenize(trimmed)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens}
	expr, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if tok := p.peek(); tok.kind != tokEOF {
		return nil, fmt.Errorf("unexpected token %q at position %d", tok.val, tok.pos)
	}
	return expr, nil
}

func (p *parser) parseOr() (Expr, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()

	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		op := p.next().kind
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = binaryExpr{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *parser) parseAnd() (Expr, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()

	left, err := p.parseComparison()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		op := p.next().kind
		right, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		left = binaryExpr{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *parser) parseComparison() (Expr, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()

	left, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	switch p.peek().kind {
	case tokEq, tokNeq, tokLt, tokGt, tokIn, tokStartsWith:
		op := p.next().kind
		right, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		return binaryExpr{op: op, left: left, right: right}, nil
	default:
		return left, nil
	}
}

func (p *parser) parsePrimary() (Expr, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()

	tok := p.next()
	switch tok.kind {
	case tokIdent:
		return pathExpr{path: tok.val}, nil
	case tokString:
		return literalExpr{val: tok.val}, nil
	case tokNumber:
		return literalExpr{val: tok.num}, nil
	case tokBool:
		return literalExpr{val: tok.b}, nil
	case tokNull:
		return literalExpr{val: nil}, nil
	case tokLParen:
		inner, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, fmt.Errorf("expected ')' at position %d", p.peek().pos)
		}
		p.next()
		return inner, nil
	case tokLBracket:
		var items []Expr
		if p.peek().kind == tokRBracket {
			p.next()
			return listExpr{items: items}, nil
		}
		for {
			item, err := p.parsePrimary()
			if err != nil {
				return nil, err
			}
			items = append(items, item)
			if p.peek().kind == tokComma {
				p.next()
				continue
			}
			if p.peek().kind == tokRBracket {
				p.next()
				break
			}
			return nil, fmt.Errorf("expected ',' or ']' at position %d", p.peek().pos)
		}
		return listExpr{items: items}, nil
	default:
		return nil, fmt.Errorf("unexpected token %q at position %d", tok.val, tok.pos)
	}
}

// EvalExpr parses and evaluates input against vars, returning a boolean result.
func EvalExpr(input string, vars map[string]any) (bool, error) {
	expr, err := ParseExpr(input)
	if err != nil {
		return false, err
	}
	val, err := expr.eval(vars)
	if err != nil {
		return false, err
	}
	return toBool(val), nil
}

// EvalExprValue parses and evaluates input against vars, returning its raw value.
func EvalExprValue(input string, vars map[string]any) (any, error) {
	expr, err := ParseExpr(input)
	if err != nil {
		return nil, err
	}
	return expr.eval(vars)
}

// ExtractExprVars returns every variable path referenced inside input.
func ExtractExprVars(input string) ([]string, error) {
	expr, err := ParseExpr(input)
	if err != nil {
		return nil, err
	}
	var vars []string
	expr.collectVars(&vars)
	return vars, nil
}

// Interpolate replaces {{path}} placeholders in tmpl using LookupVar(vars, path).
// Unresolved placeholders evaluate to an empty string.
func Interpolate(tmpl string, vars map[string]any) (string, error) {
	if len(tmpl) > MaxTemplateLen {
		return "", fmt.Errorf("%w (%d > %d)", ErrTemplateTooLong, len(tmpl), MaxTemplateLen)
	}
	var sb strings.Builder
	i := 0
	for i < len(tmpl) {
		openIdx := strings.Index(tmpl[i:], "{{")
		if openIdx < 0 {
			sb.WriteString(tmpl[i:])
			break
		}
		sb.WriteString(tmpl[i : i+openIdx])
		start := i + openIdx + 2
		closeIdx := strings.Index(tmpl[start:], "}}")
		if closeIdx < 0 {
			return "", fmt.Errorf("unterminated template placeholder at position %d", i+openIdx)
		}
		path := strings.TrimSpace(tmpl[start : start+closeIdx])
		if path == "" || !isValidTemplatePath(path) {
			return "", fmt.Errorf("invalid template path %q at position %d", path, start)
		}
		if v, ok := LookupVar(vars, path); ok && v != nil {
			sb.WriteString(formatValue(v))
		}
		i = start + closeIdx + 2
	}
	return sb.String(), nil
}

// ExtractTemplateVars returns every {{path}} variable path found in tmpl.
func ExtractTemplateVars(tmpl string) ([]string, error) {
	if len(tmpl) > MaxTemplateLen {
		return nil, fmt.Errorf("%w (%d > %d)", ErrTemplateTooLong, len(tmpl), MaxTemplateLen)
	}
	var paths []string
	i := 0
	for i < len(tmpl) {
		openIdx := strings.Index(tmpl[i:], "{{")
		if openIdx < 0 {
			break
		}
		start := i + openIdx + 2
		closeIdx := strings.Index(tmpl[start:], "}}")
		if closeIdx < 0 {
			return nil, fmt.Errorf("unterminated template placeholder at position %d", i+openIdx)
		}
		path := strings.TrimSpace(tmpl[start : start+closeIdx])
		if path == "" || !isValidTemplatePath(path) {
			return nil, fmt.Errorf("invalid template path %q at position %d", path, start)
		}
		paths = append(paths, path)
		i = start + closeIdx + 2
	}
	return paths, nil
}

func isValidTemplatePath(path string) bool {
	if len(path) == 0 || !isIdentStart(path[0]) {
		return false
	}
	if strings.HasSuffix(path, ".") || strings.Contains(path, "..") {
		return false
	}
	for i := 1; i < len(path); i++ {
		if !isIdentPart(path[i]) && !unicode.IsLetter(rune(path[i])) {
			return false
		}
	}
	return true
}

// LookupVar looks up a variable by exact key first, then walks dotted nested maps.
func LookupVar(vars map[string]any, path string) (any, bool) {
	if vars == nil {
		return nil, false
	}
	if v, ok := vars[path]; ok {
		return v, true
	}
	parts := strings.Split(path, ".")
	var cur any = vars
	for _, part := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			if ms, ok := cur.(map[string]string); ok {
				sv, exists := ms[part]
				if !exists {
					return nil, false
				}
				return sv, true
			}
			return nil, false
		}
		next, exists := m[part]
		if !exists {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func formatValue(v any) string {
	switch tv := v.(type) {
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
		return fmt.Sprint(tv)
	}
}

func toBool(v any) bool {
	if v == nil {
		return false
	}
	switch tv := v.(type) {
	case bool:
		return tv
	case string:
		return tv != ""
	case int:
		return tv != 0
	case int64:
		return tv != 0
	case float64:
		return tv != 0
	default:
		return true
	}
}

func toFloat(v any) (float64, bool) {
	switch tv := v.(type) {
	case int:
		return float64(tv), true
	case int64:
		return float64(tv), true
	case float64:
		return tv, true
	default:
		return 0, false
	}
}

func valuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if af, aok := toFloat(a); aok {
		if bf, bok := toFloat(b); bok {
			return af == bf
		}
		return false
	}
	switch ta := a.(type) {
	case string:
		tb, ok := b.(string)
		return ok && ta == tb
	case bool:
		tb, ok := b.(bool)
		return ok && ta == tb
	default:
		return fmt.Sprint(a) == fmt.Sprint(b)
	}
}

func compareValues(a, b any) (int, bool) {
	if af, aok := toFloat(a); aok {
		bf, bok := toFloat(b)
		if !bok {
			return 0, false
		}
		switch {
		case af < bf:
			return -1, true
		case af > bf:
			return 1, true
		default:
			return 0, true
		}
	}
	as, aok := a.(string)
	bs, bok := b.(string)
	if aok && bok {
		return strings.Compare(as, bs), true
	}
	return 0, false
}

func valueIn(needle, haystack any) bool {
	switch h := haystack.(type) {
	case []any:
		for _, elem := range h {
			if valuesEqual(needle, elem) {
				return true
			}
		}
		return false
	case []string:
		for _, elem := range h {
			if valuesEqual(needle, elem) {
				return true
			}
		}
		return false
	case string:
		ns, ok := needle.(string)
		return ok && strings.Contains(h, ns)
	default:
		return false
	}
}
