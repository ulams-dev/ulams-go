package identity

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This file ports Ulams\Identity\Services\Scim\FilterParser
// (api/packages/identity/src/Services/Scim/FilterParser.php): the parser for
// the SCIM filter grammar of RFC 7644 3.4.2.2 — comparison operators
// eq ne co sw ew gt ge lt le, `pr`, `and`, `or`, `not ( ... )`, parentheses
// and value paths (`emails[type eq "work" and value co "@x.com"]`). `not`
// binds tighter than `and`, which binds tighter than `or`.
//
// It only builds a tree; nothing is evaluated or put in a query here. Every
// failure is a *ScimError of type invalidFilter, whatever the input, and
// length and nesting are capped. The PHP class carries instance state
// ($tokens, $pos) and is instantiated per parse; the Go port carries the same
// state in a parser struct created by ScimParseFilter.

// The parser caps, the PHP FilterParser constants.
const (
	// ScimFilterMaxLength is the PHP FilterParser::MAX_LENGTH.
	ScimFilterMaxLength = 1000
	// ScimFilterMaxDepth is the PHP FilterParser::MAX_DEPTH.
	ScimFilterMaxDepth = 16
)

// scimFilterOperators is the PHP FilterParser::OPERATORS list.
var scimFilterOperators = map[string]bool{
	"eq": true, "ne": true, "co": true, "sw": true, "ew": true,
	"gt": true, "ge": true, "lt": true, "le": true,
}

// scimFilterKeywords is the PHP keyword list the tokenizer lowercases into a
// `kw` token: and, or, not, pr, true, false, null plus the operators.
var scimFilterKeywords = map[string]bool{
	"and": true, "or": true, "not": true, "pr": true,
	"true": true, "false": true, "null": true,
	"eq": true, "ne": true, "co": true, "sw": true, "ew": true,
	"gt": true, "ge": true, "lt": true, "le": true,
}

// scimNumberPattern is the PHP number regex
// '/\G-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?/'; Go has no \G,
// so it is anchored with ^ and matched against the substring at the position.
var scimNumberPattern = regexp.MustCompile(`^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?`)

// scimWordPattern is the PHP attribute/keyword regex
// '/\G[A-Za-z$][A-Za-z0-9$_.:\-]*/'.
var scimWordPattern = regexp.MustCompile(`^[A-Za-z$][A-Za-z0-9$_.:\-]*`)

// ScimFilterNode is the Go port of a parsed SCIM filter node — the PHP array
// ['t' => ..., 'attr' => ..., ...]. Kind is one of "cmp", "pr", "and", "or",
// "not", "path". The fields carry the node's parts: Attr/Op/Value for a
// comparison, Attr for a presence test, L/R for and/or, N for not, Attr/Filter
// for a value path.
type ScimFilterNode struct {
	Kind   string
	Attr   string
	Op     string
	Value  any
	L      *ScimFilterNode
	R      *ScimFilterNode
	N      *ScimFilterNode
	Filter *ScimFilterNode
}

// scimToken is one token of the tokenized filter. Kind is "sym" (a bracket or
// parenthesis, Sym carries it), "str" (a decoded string), "num" (an int64 or
// float64), "kw" (a lowercased keyword) or "attr" (an attribute name). Text is
// the textual form used in error messages; Value is the decoded value for str
// and num.
type scimToken struct {
	Kind  string
	Sym   string
	Text  string
	Value any
}

// scimFilterParser holds the token stream and the read position, the PHP
// FilterParser's $tokens and $pos.
type scimFilterParser struct {
	tokens []scimToken
	pos    int
}

// ScimParseFilter is the Go port of FilterParser::parse: it parses one SCIM
// filter into a node tree. An empty, over-long or non-UTF-8 filter, a
// malformed token stream or a grammar error all answer the invalidFilter
// ScimError.
func ScimParseFilter(filter string) (*ScimFilterNode, error) {
	if strings.Trim(filter, " \t\n\r\x00\x0B") == "" {
		return nil, ScimInvalidFilter("The filter is empty.")
	}
	if len(filter) > ScimFilterMaxLength {
		return nil, ScimInvalidFilter("The filter is longer than " + strconv.Itoa(ScimFilterMaxLength) + " characters.")
	}
	if !utf8.ValidString(filter) {
		return nil, ScimInvalidFilter("The filter is not valid UTF-8.")
	}

	p := &scimFilterParser{}
	tokens, err := p.tokenize(filter)
	if err != nil {
		return nil, err
	}
	p.tokens = tokens
	p.pos = 0

	node, err := p.parseOr(0)
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.tokens) {
		return nil, ScimInvalidFilter("Unexpected \"" + p.describe(p.tokens[p.pos]) + "\" in the filter.")
	}

	return node, nil
}

// tokenize is the Go port of FilterParser::tokenize. It walks the filter byte
// by byte, exactly as the PHP code does (the escape and quote scanning is
// byte-based, which is safe for UTF-8 because no multi-byte sequence contains
// a byte below 0x80).
func (p *scimFilterParser) tokenize(s string) ([]scimToken, error) {
	var tokens []scimToken
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '(' || c == ')' || c == '[' || c == ']':
			tokens = append(tokens, scimToken{Kind: "sym", Sym: string(c), Text: string(c)})
			i++
		case c == '"':
			start := i
			i++
			closed := false
			for i < len(s) {
				if s[i] == '\\' {
					i += 2
					continue
				}
				if s[i] == '"' {
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, ScimInvalidFilter("A string in the filter is not closed.")
			}
			var decoded string
			if err := json.Unmarshal([]byte(s[start:i+1]), &decoded); err != nil {
				return nil, ScimInvalidFilter("A string in the filter is not valid.")
			}
			tokens = append(tokens, scimToken{Kind: "str", Text: decoded, Value: decoded})
			i++
		case isASCIIDigit(c) || (c == '-' && i+1 < len(s) && isASCIIDigit(s[i+1])):
			m := scimNumberPattern.FindStringSubmatch(s[i:])
			if m == nil {
				return nil, ScimInvalidFilter("A number in the filter is not valid.")
			}
			matched := m[0]
			var num any
			if strings.ContainsAny(matched, ".eE") {
				f, _ := strconv.ParseFloat(matched, 64)
				num = f
			} else {
				n, err := strconv.ParseInt(matched, 10, 64)
				if err != nil {
					// The PHP (int) cast saturates on overflow.
					if strings.HasPrefix(matched, "-") {
						n = math.MinInt64
					} else {
						n = math.MaxInt64
					}
				}
				num = n
			}
			tokens = append(tokens, scimToken{Kind: "num", Text: matched, Value: num})
			i += len(matched)
		default:
			m := scimWordPattern.FindStringSubmatch(s[i:])
			if m == nil {
				return nil, ScimInvalidFilter("Unexpected character in the filter.")
			}
			word := m[0]
			lower := strings.ToLower(word)
			if scimFilterKeywords[lower] {
				tokens = append(tokens, scimToken{Kind: "kw", Text: lower, Value: lower})
			} else {
				tokens = append(tokens, scimToken{Kind: "attr", Text: word, Value: word})
			}
			i += len(word)
		}
		if len(tokens) > 200 {
			return nil, ScimInvalidFilter("The filter is too complex.")
		}
	}

	return tokens, nil
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }

// parseOr is the Go port of FilterParser::parseOr: a chain of `and` groups
// joined by `or`, left-associative.
func (p *scimFilterParser) parseOr(depth int) (*ScimFilterNode, error) {
	node, err := p.parseAnd(depth)
	if err != nil {
		return nil, err
	}
	for p.isKeyword("or") {
		p.pos++
		right, err := p.parseAnd(depth)
		if err != nil {
			return nil, err
		}
		node = &ScimFilterNode{Kind: "or", L: node, R: right}
	}

	return node, nil
}

// parseAnd is the Go port of FilterParser::parseAnd: a chain of unary groups
// joined by `and`, left-associative, binding tighter than `or`.
func (p *scimFilterParser) parseAnd(depth int) (*ScimFilterNode, error) {
	node, err := p.parseUnary(depth)
	if err != nil {
		return nil, err
	}
	for p.isKeyword("and") {
		p.pos++
		right, err := p.parseUnary(depth)
		if err != nil {
			return nil, err
		}
		node = &ScimFilterNode{Kind: "and", L: node, R: right}
	}

	return node, nil
}

// parseUnary is the Go port of FilterParser::parseUnary: `not ( ... )`, a
// parenthesised group, or a term. The depth cap is checked here.
func (p *scimFilterParser) parseUnary(depth int) (*ScimFilterNode, error) {
	if depth > ScimFilterMaxDepth {
		return nil, ScimInvalidFilter("The filter is nested too deeply.")
	}
	if p.isKeyword("not") {
		p.pos++
		if err := p.expect("("); err != nil {
			return nil, err
		}
		inner, err := p.parseOr(depth + 1)
		if err != nil {
			return nil, err
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}

		return &ScimFilterNode{Kind: "not", N: inner}, nil
	}
	if p.peek() == "(" {
		p.pos++
		inner, err := p.parseOr(depth + 1)
		if err != nil {
			return nil, err
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}

		return inner, nil
	}

	return p.parseTerm(depth)
}

// parseTerm is the Go port of FilterParser::parseTerm: an attribute followed
// by a value path (`[...]`), a presence test (`pr`) or a comparison
// (`op value`).
func (p *scimFilterParser) parseTerm(depth int) (*ScimFilterNode, error) {
	var token *scimToken
	if p.pos < len(p.tokens) {
		token = &p.tokens[p.pos]
	}
	if token == nil || token.Kind != "attr" {
		if token == nil {
			return nil, ScimInvalidFilter("The filter ends where an attribute was expected.")
		}

		return nil, ScimInvalidFilter("Expected an attribute name, found \"" + p.describe(*token) + "\".")
	}
	attr := token.Text
	p.pos++

	if p.peek() == "[" {
		p.pos++
		inner, err := p.parseOr(depth + 1)
		if err != nil {
			return nil, err
		}
		if err := p.expect("]"); err != nil {
			return nil, err
		}

		return &ScimFilterNode{Kind: "path", Attr: attr, Filter: inner}, nil
	}
	if p.isKeyword("pr") {
		p.pos++

		return &ScimFilterNode{Kind: "pr", Attr: attr}, nil
	}

	var op *scimToken
	if p.pos < len(p.tokens) {
		op = &p.tokens[p.pos]
	}
	if op == nil || op.Kind != "kw" || !scimFilterOperators[op.Text] {
		return nil, ScimInvalidFilter("Expected a comparison operator after the attribute.")
	}
	p.pos++

	var value *scimToken
	if p.pos < len(p.tokens) {
		value = &p.tokens[p.pos]
	}
	if value == nil {
		return nil, ScimInvalidFilter("The filter ends where a value was expected.")
	}
	p.pos++

	var v any
	switch value.Kind {
	case "str", "num":
		v = value.Value
	case "kw":
		switch value.Text {
		case "true":
			v = true
		case "false":
			v = false
		case "null":
			v = nil
		default:
			return nil, ScimInvalidFilter("Expected a value after the operator, found \"" + p.describe(*value) + "\".")
		}
	default:
		return nil, ScimInvalidFilter("Expected a value after the operator, found \"" + p.describe(*value) + "\".")
	}

	return &ScimFilterNode{Kind: "cmp", Attr: attr, Op: op.Text, Value: v}, nil
}

// peek is the Go port of FilterParser::peek: the symbol of the current token
// when it is a bracket or parenthesis, the empty string otherwise.
func (p *scimFilterParser) peek() string {
	if p.pos < len(p.tokens) && p.tokens[p.pos].Kind == "sym" {
		return p.tokens[p.pos].Sym
	}

	return ""
}

// isKeyword is the Go port of FilterParser::isKeyword.
func (p *scimFilterParser) isKeyword(word string) bool {
	return p.pos < len(p.tokens) && p.tokens[p.pos].Kind == "kw" && p.tokens[p.pos].Text == word
}

// expect is the Go port of FilterParser::expect.
func (p *scimFilterParser) expect(symbol string) error {
	if p.peek() != symbol {
		return ScimInvalidFilter("Expected \"" + symbol + "\" in the filter.")
	}
	p.pos++

	return nil
}

// describe is the Go port of FilterParser::describe: the token's textual form,
// clipped to 40 runes, for an error message.
func (p *scimFilterParser) describe(t scimToken) string {
	return scimTruncate(t.Text, 40)
}