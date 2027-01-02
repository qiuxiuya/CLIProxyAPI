// Package balance queries a provider's (usually custom OpenAI-compatible
// upstream or relay) billing endpoint for what is left on the account or key.
//
// The package mirrors the balance probe behavior of the reference magpie
// implementation: a provider names a Balance URL and a Balance Path, or the
// balance query is discovered automatically for relays speaking the new-api
// protocol. Paths support arithmetic expressions such as
// "data.total_available / 500000", currency and percent prefixes/suffixes,
// and several labeled parts separated by ";".
package balance

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/json"
)

// Part is one amount of a balance path, its label apart from its figure so
// the UI can render several amounts on their own lines.
type Part struct {
	Label   string   `json:"label,omitempty"`
	Text    string   `json:"text"`
	Percent *float64 `json:"percent,omitempty"`
	// Total is the full allowance the part is counted against, when the source
	// tells one (e.g. a meter's limit). Text stays the remaining amount.
	Total string `json:"total,omitempty"`
	// Error explains why this part could not be read, its Text then "—".
	Error string `json:"error,omitempty"`
}

const (
	currencySymbols = "$¥€£"
	noBalancePath   = "no balance path: where in the reply the amount is, e.g. data.balance"
)

// ReadPath reads every labeled amount of path out of a JSON reply. Several
// amounts are separated by ";" and may carry a "label:" prefix.
func ReadPath(body []byte, path string) ([]Part, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New(noBalancePath)
	}
	if !strings.ContainsAny(path, ";:") {
		part, err := readOne(body, path)
		if err != nil {
			return nil, err
		}
		return []Part{part}, nil
	}

	var out []Part
	var firstErr error
	read := false
	for chunk := range strings.SplitSeq(path, ";") {
		if strings.TrimSpace(chunk) == "" {
			continue
		}
		label, expr, hasLabel := strings.Cut(chunk, ":")
		if !hasLabel {
			label, expr = "", chunk
		}
		label = strings.TrimSpace(label)
		part, err := readOne(body, expr)
		if err != nil {
			// One amount the reply lacks (an index past the list's end, a
			// window whose cap is 0) is "—" while the others still show.
			if label != "" {
				err = fmt.Errorf("%s: %w", label, err)
			}
			if firstErr == nil {
				firstErr = err
			}
			out = append(out, Part{Label: label, Text: "—", Error: err.Error()})
			continue
		}
		part.Label = label
		read = true
		out = append(out, part)
	}
	if len(out) == 0 {
		return nil, errors.New(noBalancePath)
	}
	if !read {
		return nil, firstErr
	}
	return out, nil
}

// JoinParts renders parts on one line, as "5h 0% · week 3.4% · $70.00".
func JoinParts(parts []Part) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p.Label != "" {
			out = append(out, p.Label+" "+p.Text)
		} else {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, " · ")
}

// readOne reads a single amount path, returning its text and share in
// percent when the path was asked as one ("%" suffix).
func readOne(body []byte, path string) (Part, error) {
	path = strings.TrimSpace(path)

	sign := ""
	for _, s := range []string{"$", "¥", "€", "£"} {
		if rest, ok := strings.CutPrefix(path, s); ok {
			sign, path = s, strings.TrimSpace(rest)
			break
		}
	}
	percent := false
	if rest, ok := strings.CutSuffix(path, "%"); ok {
		percent, path = true, strings.TrimSpace(rest)
	}
	if path == "" {
		return Part{}, errors.New(noBalancePath)
	}

	var reply any
	if err := json.Unmarshal(body, &reply); err != nil {
		return Part{}, errors.New("the reply is not JSON")
	}

	expr, errParse := parseExpr(path)
	if errParse != nil {
		return Part{}, errParse
	}

	// A lone path: its value, a number or not.
	if ref, ok := expr.lonePath(); ok {
		value, errValue := lookup(reply, ref)
		if errValue != nil {
			return Part{}, errValue
		}
		if n, ok := asNumber(value); ok {
			return amountPart(sign, n, percent), nil
		}
		if s, ok := value.(string); ok && s != "" && !percent {
			return Part{Text: sign + s}, nil
		}
		return Part{}, fmt.Errorf("%q in the reply is not an amount", path)
	}

	n, errEval := expr.eval(reply)
	if errEval != nil {
		return Part{}, errEval
	}
	if math.IsInf(n, 0) || math.IsNaN(n) {
		return Part{}, errors.New("the balance path divides by nothing")
	}
	if sign == "" && expr.hasDollar {
		sign = "$"
	}
	return amountPart(sign, n, percent), nil
}

// amountPart formats a numeric amount, with its currency sign in front and
// its share in percent when asked as one.
// amountPart formats a numeric amount the way magpie does: two decimals for
// money ("$5.00", "2500000.00"), and a percent with one decimal and no
// trailing ".0" ("25%", "3.4%").
func amountPart(sign string, v float64, percent bool) Part {
	part := Part{}
	if percent {
		share := math.Max(0, math.Min(100, v*100))
		part.Percent = &share
		part.Text = sign + strings.TrimSuffix(strconv.FormatFloat(v*100, 'f', 1, 64), ".0") + "%"
		return part
	}
	part.Text = sign + strconv.FormatFloat(v, 'f', 2, 64)
	return part
}

// asNumber reads a JSON value as a float, accepting numeric strings.
func asNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	return 0, false
}

// expr is a parsed balance expression: a sum of terms over paths and numbers.
type expr struct {
	tokens     []token
	hasDollar  bool
	loneRef    string
	loneIsOnly bool
}

// lonePath reports the path when the expression is nothing but a path.
func (e *expr) lonePath() (string, bool) {
	if e.loneIsOnly {
		return e.loneRef, true
	}
	return "", false
}

// eval computes the expression against a decoded JSON reply.
func (e *expr) eval(reply any) (float64, error) {
	p := &exprParser{tokens: e.tokens, reply: reply}
	v, err := p.parseSum()
	if err != nil {
		return 0, err
	}
	if p.pos < len(p.tokens) {
		return 0, fmt.Errorf("unexpected %q in the balance path", p.tokens[p.pos].text)
	}
	return v, nil
}

type tokenKind int

const (
	tokNumber tokenKind = iota
	tokPath
	tokPlus
	tokMinus
	tokMul
	tokDiv
	tokLParen
	tokRParen
)

type token struct {
	kind tokenKind
	text string
	num  float64
}

// parseExpr tokenizes a balance expression. A path is one token; numbers,
// arithmetic operators and parentheses form the rest.
func parseExpr(src string) (*expr, error) {
	tokens, errToken := tokenize(src)
	if errToken != nil {
		return nil, errToken
	}
	if len(tokens) == 0 {
		return nil, errors.New(noBalancePath)
	}
	out := &expr{tokens: tokens}
	if len(tokens) == 1 && tokens[0].kind == tokPath {
		out.loneRef = tokens[0].text
		out.loneIsOnly = true
	}
	for _, tok := range tokens {
		if tok.kind == tokPath && strings.Contains(strings.TrimSpace(tok.text), "$") {
			out.hasDollar = true
		}
	}
	return out, nil
}

func tokenize(src string) ([]token, error) {
	var out []token
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '+':
			out = append(out, token{kind: tokPlus, text: "+"})
			i++
		case c == '-':
			out = append(out, token{kind: tokMinus, text: "-"})
			i++
		case c == '*':
			out = append(out, token{kind: tokMul, text: "*"})
			i++
		case c == '/':
			out = append(out, token{kind: tokDiv, text: "/"})
			i++
		case c == '(':
			out = append(out, token{kind: tokLParen, text: "("})
			i++
		case c == ')':
			out = append(out, token{kind: tokRParen, text: ")"})
			i++
		case c >= '0' && c <= '9':
			j := i
			for j < len(src) && ((src[j] >= '0' && src[j] <= '9') || src[j] == '.') {
				j++
			}
			n, err := strconv.ParseFloat(src[i:j], 64)
			if err != nil {
				return nil, fmt.Errorf("%q is not a number in the balance path", src[i:j])
			}
			out = append(out, token{kind: tokNumber, text: src[i:j], num: n})
			i = j
		default:
			// A path: letters, digits, underscore, dot, brackets and "$".
			j := i
			depth := 0
			for j < len(src) {
				ch := src[j]
				if ch == '[' {
					depth++
				} else if ch == ']' {
					if depth > 0 {
						depth--
					}
				} else if depth == 0 && !isPathChar(ch) {
					break
				}
				j++
			}
			if j == i {
				return nil, fmt.Errorf("unexpected %q in the balance path", string(src[i]))
			}
			out = append(out, token{kind: tokPath, text: src[i:j]})
			i = j
		}
	}
	return out, nil
}

func isPathChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') || c == '.' || c == '_' || c == '$' || c == '@'
}

// exprParser is a recursive descent evaluator over tokenized expressions.
type exprParser struct {
	tokens []token
	reply  any
	pos    int
}

func (p *exprParser) peek() (token, bool) {
	if p.pos >= len(p.tokens) {
		return token{}, false
	}
	return p.tokens[p.pos], true
}

func (p *exprParser) parseSum() (float64, error) {
	left, err := p.parseTerm()
	if err != nil {
		return 0, err
	}
	for {
		tok, ok := p.peek()
		if !ok || (tok.kind != tokPlus && tok.kind != tokMinus) {
			return left, nil
		}
		p.pos++
		right, err := p.parseTerm()
		if err != nil {
			return 0, err
		}
		if tok.kind == tokPlus {
			left += right
		} else {
			left -= right
		}
	}
}

func (p *exprParser) parseTerm() (float64, error) {
	left, err := p.parseFactor()
	if err != nil {
		return 0, err
	}
	for {
		tok, ok := p.peek()
		if !ok || (tok.kind != tokMul && tok.kind != tokDiv) {
			return left, nil
		}
		p.pos++
		right, err := p.parseFactor()
		if err != nil {
			return 0, err
		}
		if tok.kind == tokMul {
			left *= right
		} else {
			left /= right
		}
	}
}

func (p *exprParser) parseFactor() (float64, error) {
	tok, ok := p.peek()
	if !ok {
		return 0, errors.New("incomplete balance path")
	}
	p.pos++
	switch tok.kind {
	case tokMinus:
		v, err := p.parseFactor()
		return -v, err
	case tokPlus:
		return p.parseFactor()
	case tokNumber:
		return tok.num, nil
	case tokLParen:
		v, err := p.parseSum()
		if err != nil {
			return 0, err
		}
		if next, ok := p.peek(); !ok || next.kind != tokRParen {
			return 0, errors.New("missing closing parenthesis in the balance path")
		}
		p.pos++
		return v, nil
	case tokPath:
		value, err := lookup(p.reply, tok.text)
		if err != nil {
			return 0, err
		}
		n, ok := asNumber(value)
		if !ok {
			return 0, fmt.Errorf("%q in the reply is not an amount", tok.text)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("unexpected %q in the balance path", tok.text)
	}
}

// lookup resolves a dotted path, array indices by number or by bracket:
// "data.total_available", "balance_infos.0.total_balance", "items[0].used".
func lookup(reply any, path string) (any, error) {
	segments, errSeg := splitPath(path)
	if errSeg != nil {
		return nil, errSeg
	}
	current := reply
	for _, seg := range segments {
		if seg == "" {
			continue
		}
		switch typed := current.(type) {
		case map[string]any:
			value, ok := typed[seg]
			if !ok {
				return nil, fmt.Errorf("%q is not in the reply", path)
			}
			current = value
		case []any:
			index, errIndex := strconv.Atoi(seg)
			if errIndex != nil || index < 0 || index >= len(typed) {
				return nil, fmt.Errorf("%q is not in the reply", path)
			}
			current = typed[index]
		default:
			return nil, fmt.Errorf("%q is not in the reply", path)
		}
	}
	return current, nil
}

// splitPath breaks a path into its segments, honoring "[n]" array indices.
func splitPath(path string) ([]string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New(noBalancePath)
	}
	var out []string
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			out = append(out, current.String())
			current.Reset()
		}
	}
	for i := 0; i < len(path); i++ {
		switch path[i] {
		case '.':
			flush()
		case '[':
			flush()
			end := strings.IndexByte(path[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("unclosed bracket in %q", path)
			}
			out = append(out, strings.TrimSpace(path[i+1:i+end]))
			i += end
		default:
			current.WriteByte(path[i])
		}
	}
	flush()
	return out, nil
}
