// Command tokenscopesgen regenerates api-go/auth/token_scopes_data.go from
// the PHP route → scope area map api/packages/auth/resources/token-scopes.php.
//
// The PHP file is the reference data (ADR 0074): a list of
// `[pattern, area, options?]` entries. The generator parses that array
// literal and emits the Go table the auth package reads, so the scope data
// is never typed by hand. Run it from api-go/ after a change to the PHP
// file:
//
//	go run ./auth/tokenscopesgen
//
// The ulams:tokens:export-scopes command (task 101309) regenerates the CLI's
// JSON copy from the generated table, not from the PHP file.
package main

import (
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// source is the PHP data file, relative to the repository root.
const source = "api/packages/auth/resources/token-scopes.php"

// target is the generated Go file, relative to the repository root.
const target = "api-go/auth/token_scopes_data.go"

func main() {
	root, err := repositoryRoot()
	if err != nil {
		exit(err)
	}

	php, err := os.ReadFile(filepath.Join(root, source))
	if err != nil {
		exit(err)
	}

	entries, err := parseTokenScopes(string(php))
	if err != nil {
		exit(fmt.Errorf("%s: %w", source, err))
	}

	out, err := generate(entries)
	if err != nil {
		exit(err)
	}

	path := filepath.Join(root, target)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		exit(err)
	}

	fmt.Printf("wrote %s (%d entries)\n", target, len(entries))
}

func exit(err error) {
	fmt.Fprintln(os.Stderr, "tokenscopesgen:", err)
	os.Exit(1)
}

// repositoryRoot walks up from the working directory to the directory that
// holds api/ and api-go/.
func repositoryRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	for {
		if info, err := os.Stat(filepath.Join(dir, "api")); err == nil && info.IsDir() {
			if _, err := os.Stat(filepath.Join(dir, "api-go")); err == nil {
				return dir, nil
			}
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no repository root above %s", dir)
		}

		dir = parent
	}
}

// entry is one `[pattern, area, options?]` entry of the PHP map.
type entry struct {
	pattern  string
	area     string
	methods  []string
	level    string
	resource *resource
}

// resource is the `resource` option: the route parameter a resource-limited
// token names, with the optional prefix the id carries in the URL.
type resource struct {
	param    string
	prefix   string
	optional bool
}

// parseTokenScopes parses the PHP array literal of the data file. The file
// is a `return [ ... ];` of regular entries; the parser reads the tokens
// (single-quoted strings, true/false, =>, commas, brackets) and rebuilds
// the list.
func parseTokenScopes(src string) ([]entry, error) {
	lexer := newLexer(src)
	toks, err := lexer.tokens()
	if err != nil {
		return nil, err
	}

	p := &parser{toks: toks}
	if err := p.expect("return"); err != nil {
		return nil, err
	}

	list, err := p.array()
	if err != nil {
		return nil, err
	}

	var entries []entry
	for _, item := range list {
		fields, ok := item.([]any)
		if !ok || len(fields) < 2 {
			return nil, fmt.Errorf("entry %v is not [pattern, area, options?]", item)
		}

		pattern, ok1 := fields[0].(string)
		area, ok2 := fields[1].(string)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("entry %v does not start with two strings", item)
		}

		e := entry{pattern: pattern, area: area}
		if len(fields) > 2 {
			options, ok := fields[2].([]any)
			if !ok {
				return nil, fmt.Errorf("entry %q options are not a list", pattern)
			}

			for _, pair := range options {
				kv, ok := pair.([]any)
				if !ok || len(kv) != 2 {
					return nil, fmt.Errorf("entry %q option %v is not key => value", pattern, pair)
				}

				key, ok := kv[0].(string)
				if !ok {
					return nil, fmt.Errorf("entry %q option key %v is not a string", pattern, kv[0])
				}

				switch key {
				case "methods":
					methods, ok := kv[1].([]any)
					if !ok {
						return nil, fmt.Errorf("entry %q methods are not a list", pattern)
					}

					for _, m := range methods {
						s, ok := m.(string)
						if !ok {
							return nil, fmt.Errorf("entry %q method %v is not a string", pattern, m)
						}

						e.methods = append(e.methods, s)
					}
				case "level":
					level, ok := kv[1].(string)
					if !ok {
						return nil, fmt.Errorf("entry %q level %v is not a string", pattern, kv[1])
					}
					e.level = level
				case "resource":
					fields, ok := kv[1].([]any)
					if !ok {
						return nil, fmt.Errorf("entry %q resource is not a list", pattern)
					}

					r := resource{}
					for _, pair := range fields {
						kv, ok := pair.([]any)
						if !ok || len(kv) != 2 {
							return nil, fmt.Errorf("entry %q resource %v is not key => value", pattern, pair)
						}

						key, ok := kv[0].(string)
						if !ok {
							return nil, fmt.Errorf("entry %q resource key %v is not a string", pattern, kv[0])
						}

						switch key {
						case "param":
							s, ok := kv[1].(string)
							if !ok {
								return nil, fmt.Errorf("entry %q resource param %v is not a string", pattern, kv[1])
							}

							r.param = s
						case "prefix":
							s, ok := kv[1].(string)
							if !ok {
								return nil, fmt.Errorf("entry %q resource prefix %v is not a string", pattern, kv[1])
							}

							r.prefix = s
						case "optional":
							b, ok := kv[1].(bool)
							if !ok {
								return nil, fmt.Errorf("entry %q resource optional %v is not a boolean", pattern, kv[1])
							}

							r.optional = b
						default:
							return nil, fmt.Errorf("entry %q resource key %q is unknown", pattern, key)
						}
					}

					e.resource = &r
				default:
					return nil, fmt.Errorf("entry %q option %q is unknown", pattern, key)
				}
			}
		}

		entries = append(entries, e)
	}

	return entries, nil
}

// generate renders the Go table.
func generate(entries []entry) ([]byte, error) {
	var b strings.Builder

	b.WriteString(`// Code generated by api-go/auth/tokenscopesgen from
// api/packages/auth/resources/token-scopes.php. DO NOT EDIT.
//
// Regenerate with "go run ./auth/tokenscopesgen" from api-go/ after a change
// to the PHP file. The table is the route → scope area map of scoped personal
// access tokens (ADR 0074): the entries are matched against the route URI
// with the auth package's Str::is counterpart, the first match wins, and a
// route no entry matches is denied for a scoped token (fail closed).
`)

	b.WriteString("\npackage auth\n\n")
	b.WriteString("// tokenScopeMap is the generated route → scope area map, the Go copy of\n")
	b.WriteString("// api/packages/auth/resources/token-scopes.php. Methods nil matches every\n")
	b.WriteString("// HTTP method; Level is \"\", \"read\" or \"write\"; Resource names the route\n")
	b.WriteString("// parameter a resource-limited token may call.\n")
	b.WriteString("var tokenScopeMap = []ScopeEntry{\n")

	for _, e := range entries {
		b.WriteString("\t{Pattern: " + strconv.Quote(e.pattern) + ", Area: " + strconv.Quote(e.area))

		if len(e.methods) > 0 {
			quoted := make([]string, len(e.methods))
			for i, m := range e.methods {
				quoted[i] = strconv.Quote(m)
			}

			b.WriteString(", Methods: []string{" + strings.Join(quoted, ", ") + "}")
		}

		if e.level != "" {
			b.WriteString(", Level: " + strconv.Quote(e.level))
		}

		if e.resource != nil {
			b.WriteString(", Resource: &ScopeResource{Param: " + strconv.Quote(e.resource.param))
			if e.resource.prefix != "" {
				b.WriteString(", Prefix: " + strconv.Quote(e.resource.prefix))
			}
			if e.resource.optional {
				b.WriteString(", Optional: true")
			}
			b.WriteString("}")
		}

		b.WriteString("},\n")
	}

	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return nil, fmt.Errorf("formatting the generated file: %w", err)
	}

	return formatted, nil
}

// ---------------------------------------------------------------------------
// the PHP array literal lexer and parser
// ---------------------------------------------------------------------------

type token struct {
	kind  string // "string", "bool", "=>", ",", "[", "]", "word", "return", "eof"
	text  string
	value any
	line  int
}

type lexer struct {
	src  string
	pos  int
	line int
}

func newLexer(src string) *lexer {
	return &lexer{src: src, line: 1}
}

func (l *lexer) tokens() ([]token, error) {
	var toks []token

	for {
		t, err := l.next()
		if err != nil {
			return nil, err
		}

		toks = append(toks, t)
		if t.kind == "eof" {
			return toks, nil
		}
	}
}

// skipSpaceAndComments advances past whitespace, `;`, the `<?php` and `?>`
// tags and the file's `//` and `/* */` comments.
func (l *lexer) skipSpaceAndComments() {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case strings.HasPrefix(l.src[l.pos:], "<?php"):
			l.pos += 5
		case c == '?' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '>':
			l.pos += 2
		case c == '\n':
			l.line++
			l.pos++
		case c == ' ' || c == '\t' || c == '\r' || c == ';':
			l.pos++
		case c == '/' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '/':
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.pos++
			}
		case c == '/' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '*':
			l.pos += 2
			for l.pos+1 < len(l.src) && !(l.src[l.pos] == '*' && l.src[l.pos+1] == '/') {
				if l.src[l.pos] == '\n' {
					l.line++
				}
				l.pos++
			}
			if l.pos+1 < len(l.src) {
				l.pos += 2
			}
		default:
			return
		}
	}
}

func (l *lexer) next() (token, error) {
	l.skipSpaceAndComments()
	if l.pos >= len(l.src) {
		return token{kind: "eof", line: l.line}, nil
	}

	c := l.src[l.pos]

	switch {
	case c == '\'':
		return l.quoted()
	case c == '[':
		l.pos++

		return token{kind: "[", line: l.line}, nil
	case c == ']':
		l.pos++

		return token{kind: "]", line: l.line}, nil
	case c == ',':
		l.pos++

		return token{kind: ",", line: l.line}, nil
	case c == '=' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '>':
		l.pos += 2

		return token{kind: "=>", line: l.line}, nil
	case isWordChar(c):
		start := l.pos
		for l.pos < len(l.src) && isWordChar(l.src[l.pos]) {
			l.pos++
		}

		word := l.src[start:l.pos]
		switch word {
		case "true":
			return token{kind: "bool", text: word, value: true, line: l.line}, nil
		case "false":
			return token{kind: "bool", text: word, value: false, line: l.line}, nil
		case "return":
			return token{kind: "return", text: word, line: l.line}, nil
		default:
			return token{kind: "word", text: word, line: l.line}, nil
		}
	default:
		return token{}, fmt.Errorf("line %d: unexpected character %q", l.line, string(c))
	}
}

// quoted reads a single-quoted PHP string; PHP escapes only \\ and \'.
func (l *lexer) quoted() (token, error) {
	start := l.line
	l.pos++ // the opening quote

	var b strings.Builder
	for {
		if l.pos >= len(l.src) {
			return token{}, fmt.Errorf("line %d: unterminated string", start)
		}

		c := l.src[l.pos]
		switch c {
		case '\\':
			if l.pos+1 >= len(l.src) {
				return token{}, fmt.Errorf("line %d: unterminated string", start)
			}

			next := l.src[l.pos+1]
			if next != '\\' && next != '\'' {
				// a backslash before anything else stays literal
				b.WriteByte('\\')
				b.WriteByte(next)
			} else {
				b.WriteByte(next)
			}

			l.pos += 2
		case '\'':
			l.pos++

			return token{kind: "string", text: b.String(), value: b.String(), line: start}, nil
		case '\n':
			l.line++
			b.WriteByte(c)
			l.pos++
		default:
			b.WriteByte(c)
			l.pos++
		}
	}
}

func isWordChar(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// parser reads the token list into nested []any values.
type parser struct {
	toks []token
	pos  int
}

func (p *parser) peek() (*token, error) {
	if p.pos >= len(p.toks) {
		return nil, fmt.Errorf("unexpected end of file")
	}

	return &p.toks[p.pos], nil
}

func (p *parser) expect(kind string) error {
	t, err := p.peek()
	if err != nil {
		return err
	}

	if t.kind != kind {
		return fmt.Errorf("line %d: expected %q, found %q", t.line, kind, t.kind)
	}

	p.pos++

	return nil
}

// array reads a `[ ... ]` list of values; each element is a nested list when
// it is itself bracketed, and a scalar otherwise. Key => value pairs inside a
// list become [key, value] pairs so the caller can tell them apart.
func (p *parser) array() ([]any, error) {
	if err := p.expect("["); err != nil {
		return nil, err
	}

	var out []any

	for {
		t, err := p.peek()
		if err != nil {
			return nil, err
		}

		switch t.kind {
		case "]":
			p.pos++

			return out, nil
		case ",":
			p.pos++
		case "[":
			nested, err := p.array()
			if err != nil {
				return nil, err
			}

			out = append(out, nested)
		case "string", "bool":
			p.pos++

			// a key => value pair becomes [key, value]
			if next, err := p.peek(); err == nil && next.kind == "=>" {
				p.pos++
				value, err := p.scalar()
				if err != nil {
					return nil, err
				}

				out = append(out, []any{t.value, value})
			} else {
				out = append(out, t.value)
			}
		default:
			return nil, fmt.Errorf("line %d: unexpected %q in a list", t.line, t.text)
		}
	}
}

// scalar reads one value: a string, a boolean or a nested list.
func (p *parser) scalar() (any, error) {
	t, err := p.peek()
	if err != nil {
		return nil, err
	}

	switch t.kind {
	case "string", "bool":
		p.pos++

		return t.value, nil
	case "[":
		return p.array()
	default:
		return nil, fmt.Errorf("line %d: unexpected %q where a value belongs", t.line, t.text)
	}
}