package compat

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// This file converts the PHP language files into the JSON files compat.T
// reads: the lang:convert command calls ConvertLang with the PHP root and
// the output directory. The parser covers the simple array syntax the
// language files use — comments, use statements, single and double quoted
// strings, nested arrays, and Enum::CONST keys resolved through the
// constants the packages' enum classes declare. A file that reaches for
// anything else fails to parse, and ConvertLang lists it.

// ParseLangPHP parses one PHP language file: an optional <?php tag, use
// statements and comments around a return statement holding a (possibly
// nested) array of 'key' => 'string' entries. Keys and values named
// Enum::CONST resolve through enums, the map ScanEnums builds. It returns
// the parsed array; the caller flattens it.
func ParseLangPHP(src []byte, enums map[string]string) (map[string]any, error) {
	p := &phpParser{src: string(src), enums: enums}

	p.skipSpace()
	if strings.HasPrefix(p.src[p.pos:], "<?php") {
		p.pos += len("<?php")
	} else if strings.HasPrefix(p.src[p.pos:], "<?") {
		p.pos += len("<?")
	}

	for {
		p.skipSpace()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("no return statement")
		}

		word, err := p.peekWord()
		if err != nil {
			return nil, err
		}

		switch word {
		case "use":
			// A use statement names an enum class; skip to its semicolon.
			if err := p.skipStatement(); err != nil {
				return nil, err
			}
		case "return":
			p.pos += len(word)
			value, err := p.parseValue()
			if err != nil {
				return nil, err
			}

			lines, ok := value.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("the return statement holds %T, not an array", value)
			}

			p.skipSpace()
			if p.pos < len(p.src) && p.src[p.pos] == ';' {
				p.pos++
			}

			return lines, nil
		default:
			return nil, fmt.Errorf("unexpected %q before the return statement", word)
		}
	}
}

// phpParser walks a language file one token at a time.
type phpParser struct {
	src   string
	pos   int
	enums map[string]string
}

// skipSpace steps over whitespace and comments.
func (p *phpParser) skipSpace() {
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			p.pos++
		case c == '/' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '*':
			end := strings.Index(p.src[p.pos+2:], "*/")
			if end < 0 {
				p.pos = len(p.src)

				return
			}
			p.pos += 2 + end + 2
		case c == '/' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '/':
			p.skipLine()
		case c == '#':
			p.skipLine()
		default:
			return
		}
	}
}

// skipLine steps over a // or # comment.
func (p *phpParser) skipLine() {
	p.pos++

	for p.pos < len(p.src) && p.src[p.pos] != '\n' {
		p.pos++
	}
}

// skipStatement steps over the statement at p.pos up to and including its
// semicolon.
func (p *phpParser) skipStatement() error {
	for p.pos < len(p.src) {
		if p.src[p.pos] == ';' {
			p.pos++

			return nil
		}
		p.pos++
	}

	return fmt.Errorf("unterminated statement")
}

// peekWord returns the identifier at p.pos without consuming it.
func (p *phpParser) peekWord() (string, error) {
	start := p.pos
	for p.pos < len(p.src) && isIdentRune(p.src[p.pos]) {
		p.pos++
	}
	if p.pos == start {
		return "", fmt.Errorf("expected a word at offset %d", p.pos)
	}

	word := p.src[start:p.pos]
	p.pos = start

	return word, nil
}

// parseValue parses the value at p.pos: an array, a string, a number, or
// a word (true, false, null, array(...) or Enum::CONST).
func (p *phpParser) parseValue() (any, error) {
	p.skipSpace()
	if p.pos >= len(p.src) {
		return nil, fmt.Errorf("expected a value")
	}

	switch c := p.src[p.pos]; {
	case c == '[' || c == '(':
		return p.parseArray(c)
	case c == '\'' || c == '"':
		return p.parseString()
	case c == '-' || c == '+' || isDigit(c):
		return p.parseNumber()
	default:
		return p.parseWord()
	}
}

// parseArray parses a bracket or paren array literal; p.pos sits on the
// opening bracket.
func (p *phpParser) parseArray(open byte) (map[string]any, error) {
	closer := byte(']')
	if open == '(' {
		closer = ')'
	}
	p.pos++

	out := map[string]any{}
	for {
		p.skipSpace()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated array")
		}
		if p.src[p.pos] == closer {
			p.pos++

			return out, nil
		}

		key, err := p.parseKey()
		if err != nil {
			return nil, err
		}

		p.skipSpace()
		if !strings.HasPrefix(p.src[p.pos:], "=>") {
			return nil, fmt.Errorf("expected => after the key %q", key)
		}
		p.pos += 2

		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		out[key] = value // a repeated key keeps the last value, as PHP does

		p.skipSpace()
		if p.pos < len(p.src) && p.src[p.pos] == ',' {
			p.pos++
		}
	}
}

// parseKey parses an array key: a quoted string, a number, or an
// Enum::CONST reference resolved through the enum constants.
func (p *phpParser) parseKey() (string, error) {
	p.skipSpace()
	if p.pos >= len(p.src) {
		return "", fmt.Errorf("expected a key")
	}

	switch c := p.src[p.pos]; {
	case c == '\'' || c == '"':
		return p.parseString()
	case c == '-' || c == '+' || isDigit(c):
		number, err := p.parseNumber()
		if err != nil {
			return "", err
		}

		return formatPHPScalar(number), nil
	default:
		word, err := p.peekWord()
		if err != nil {
			return "", err
		}

		p.pos += len(word)
		p.skipSpace()
		if strings.HasPrefix(p.src[p.pos:], "::") {
			p.pos += 2
			constant, err := p.parseIdent()
			if err != nil {
				return "", err
			}

			ref := word + "::" + constant
			value, ok := p.enums[ref]
			if !ok {
				return "", fmt.Errorf("unknown constant %s", ref)
			}

			return value, nil
		}

		// A bare word key: PHP casts an undefined constant to its name.
		return word, nil
	}
}

// parseString parses a single or double quoted string with PHP's escapes.
func (p *phpParser) parseString() (string, error) {
	quote := p.src[p.pos]
	p.pos++

	var b strings.Builder
	for p.pos < len(p.src) {
		c := p.src[p.pos]

		if c == '\\' && p.pos+1 < len(p.src) {
			next := p.src[p.pos+1]

			if quote == '\'' {
				// Single quotes escape only \' and \\; every other
				// backslash is literal.
				if next == '\'' || next == '\\' {
					b.WriteByte(next)
					p.pos += 2

					continue
				}
				b.WriteByte('\\')
				p.pos++

				continue
			}

			switch next {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'v':
				b.WriteByte('\v')
			case 'e':
				b.WriteByte(27)
			case 'f':
				b.WriteByte('\f')
			case '\\', '$', '"', '\'':
				b.WriteByte(next)
			case 'x':
				if p.pos+3 >= len(p.src) || !isHexDigit(p.src[p.pos+2]) || !isHexDigit(p.src[p.pos+3]) {
					return "", fmt.Errorf("bad \\x escape at offset %d", p.pos)
				}
				value, err := strconv.ParseUint(p.src[p.pos+2:p.pos+4], 16, 8)
				if err != nil {
					return "", err
				}
				b.WriteByte(byte(value))
				p.pos += 2
			case 'u':
				if p.pos+3 >= len(p.src) || p.src[p.pos+2] != '{' {
					return "", fmt.Errorf("bad \\u escape at offset %d", p.pos)
				}
				end := strings.IndexByte(p.src[p.pos+3:], '}')
				if end < 0 {
					return "", fmt.Errorf("unterminated \\u escape at offset %d", p.pos)
				}
				code, err := strconv.ParseUint(p.src[p.pos+3:p.pos+3+end], 16, 32)
				if err != nil {
					return "", err
				}
				b.WriteRune(rune(code))
				p.pos += 2 + end
			case '0', '1', '2', '3', '4', '5', '6', '7':
				// An octal escape: up to three digits after the backslash.
				end := p.pos + 1
				for end < len(p.src) && end < p.pos+4 && p.src[end] >= '0' && p.src[end] <= '7' {
					end++
				}
				value, err := strconv.ParseUint(p.src[p.pos+1:end], 8, 8)
				if err != nil {
					return "", err
				}
				b.WriteByte(byte(value))
				p.pos = end

				continue
			default:
				b.WriteByte('\\')
				b.WriteByte(next)
			}
			p.pos += 2

			continue
		}

		if c == quote {
			p.pos++

			return b.String(), nil
		}

		b.WriteByte(c)
		p.pos++
	}

	return "", fmt.Errorf("unterminated string")
}

// parseNumber parses an integer or float literal.
func (p *phpParser) parseNumber() (any, error) {
	start := p.pos
	if p.src[p.pos] == '-' || p.src[p.pos] == '+' {
		p.pos++
	}

	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if isDigit(c) || c == '.' || c == '_' ||
			c == 'e' || c == 'E' ||
			((c == '+' || c == '-') && p.pos > start && (p.src[p.pos-1] == 'e' || p.src[p.pos-1] == 'E')) {
			p.pos++

			continue
		}
		break
	}

	text := strings.ReplaceAll(p.src[start:p.pos], "_", "")
	if text == "" || text == "-" || text == "+" {
		return nil, fmt.Errorf("bad number at offset %d", start)
	}

	if !strings.ContainsAny(text, ".eE") {
		if number, err := strconv.ParseInt(text, 10, 64); err == nil {
			return number, nil
		}
	}

	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil, fmt.Errorf("bad number %q", text)
	}

	return number, nil
}

// parseWord parses a word value: true, false, null, array(...) or an
// Enum::CONST reference.
func (p *phpParser) parseWord() (any, error) {
	word, err := p.peekWord()
	if err != nil {
		return nil, err
	}
	p.pos += len(word)

	switch word {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	case "array":
		p.skipSpace()
		if p.pos < len(p.src) && p.src[p.pos] == '(' {
			return p.parseArray('(')
		}

		return nil, fmt.Errorf("array without parentheses")
	}

	p.skipSpace()
	if strings.HasPrefix(p.src[p.pos:], "::") {
		p.pos += 2
		constant, err := p.parseIdent()
		if err != nil {
			return nil, err
		}

		ref := word + "::" + constant
		value, ok := p.enums[ref]
		if !ok {
			return nil, fmt.Errorf("unknown constant %s", ref)
		}

		return value, nil
	}

	return nil, fmt.Errorf("unexpected %q", word)
}

// parseIdent parses an identifier.
func (p *phpParser) parseIdent() (string, error) {
	start := p.pos
	for p.pos < len(p.src) && isIdentRune(p.src[p.pos]) {
		p.pos++
	}
	if p.pos == start {
		return "", fmt.Errorf("expected an identifier at offset %d", p.pos)
	}

	return p.src[start:p.pos], nil
}

func isIdentRune(c byte) bool {
	return c == '_' || isDigit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isHexDigit(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// formatPHPScalar renders a parsed number the way PHP casts it to a string
// for an array key.
func formatPHPScalar(value any) string {
	switch v := value.(type) {
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	default:
		return fmt.Sprint(value)
	}
}

// constPattern matches the constant declarations the enum classes hold:
// const NAME = 'value';, const NAME = "value"; and const NAME = 1;.
var constPattern = regexp.MustCompile(`(?m)\bconst\s+([A-Za-z_]\w*)\s*=\s*(?:'([^']*)'|"((?:[^"\\]|\\.)*)"|(-?\d+))`)

// ScanEnums reads the constants the language files' keys reference: every
// *Enum*.php file under the PHP root's packages and app directories
// declares const NAME = 'value'; lines. It returns the map from
// "ClassName::CONST" to the constant's value.
func ScanEnums(apiRoot string) (map[string]string, error) {
	enums := map[string]string{}

	var roots []string
	for _, root := range []string{
		filepath.Join(apiRoot, "packages"),
		filepath.Join(apiRoot, "app"),
	} {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			roots = append(roots, root)
		}
	}

	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.Contains(d.Name(), "Enum") || !strings.HasSuffix(d.Name(), ".php") {
				return nil
			}

			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}

			className := strings.TrimSuffix(d.Name(), ".php")
			for _, match := range constPattern.FindAllSubmatch(src, -1) {
				name := string(match[1])
				switch {
				case match[2] != nil:
					enums[className+"::"+name] = string(match[2])
				case match[3] != nil:
					enums[className+"::"+name] = string(match[3])
				case match[4] != nil:
					enums[className+"::"+name] = string(match[4])
				}
			}

			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	return enums, nil
}

// ConvertLang writes <outDir>/<locale>.json for every locale under apiRoot
// and returns the locales it wrote plus the files it could not parse. The
// PHP reference is the translation loader: the app's resources/lang and
// every package's resources/lang merge into one set of lines per locale,
// later paths replacing earlier ones (array_replace_recursive), and the
// locale's JSON file wins over the group files because Translator::get
// checks it first.
//
// The merge order here is the app's group files (PHP and JSON), then the
// packages' group files in package-name order, then the locale's top-level
// JSON file.
func ConvertLang(apiRoot, outDir string) (written, unparseable []string, err error) {
	enums, err := ScanEnums(apiRoot)
	if err != nil {
		return nil, nil, err
	}

	// Discover the locales: a directory or a JSON file under any lang
	// directory names one.
	locales := map[string]bool{}
	langDirs, err := findLangDirs(apiRoot)
	if err != nil {
		return nil, nil, err
	}
	for _, dir := range langDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			switch {
			case entry.IsDir():
				locales[name] = true
			case strings.HasSuffix(name, ".json"):
				locales[strings.TrimSuffix(name, ".json")] = true
			}
		}
	}

	names := make([]string, 0, len(locales))
	for locale := range locales {
		names = append(names, locale)
	}
	sort.Strings(names)

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, nil, err
	}

	for _, locale := range names {
		lines := map[string]string{}

		// The app's group files first, then the packages' in package-name
		// order; a later file replaces the lines an earlier one holds.
		for _, dir := range langDirs {
			err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					return nil
				}

				isPHP := strings.HasSuffix(d.Name(), ".php")
				isJSON := strings.HasSuffix(d.Name(), ".json")
				if !isPHP && !isJSON {
					return nil
				}
				if !strings.HasPrefix(path, dir+string(filepath.Separator)+locale+string(filepath.Separator)) {
					return nil
				}

				group := strings.TrimSuffix(d.Name(), ".php")
				group = strings.TrimSuffix(group, ".json")

				if isJSON {
					// A JSON group file: lang/<locale>/<group>.json holds the
					// group's lines with their keys as written. Laravel loads
					// it as the group next to the group's PHP file, so its
					// lines carry the group prefix here too.
					data, err := os.ReadFile(path)
					if err != nil {
						return err
					}

					var flat map[string]string
					if err := json.Unmarshal(data, &flat); err != nil {
						unparseable = append(unparseable, rel(apiRoot, path))
						return nil
					}
					for key, line := range flat {
						lines[group+"."+key] = line
					}

					return nil
				}

				src, err := os.ReadFile(path)
				if err != nil {
					return err
				}

				parsed, err := ParseLangPHP(src, enums)
				if err != nil {
					unparseable = append(unparseable, rel(apiRoot, path))
					return nil
				}

				flat := map[string]string{}
				if err := flattenLang(group, parsed, flat); err != nil {
					unparseable = append(unparseable, rel(apiRoot, path)+": "+err.Error())
					return nil
				}
				for key, line := range flat {
					lines[key] = line
				}

				return nil
			})
			if err != nil {
				return written, unparseable, err
			}
		}

		// The locale's JSON file last: Translator::get checks it first, so
		// it wins over the group files.
		for _, dir := range langDirs {
			data, err := os.ReadFile(filepath.Join(dir, locale+".json"))
			if err != nil {
				continue
			}

			var flat map[string]string
			if err := json.Unmarshal(data, &flat); err != nil {
				unparseable = append(unparseable, rel(apiRoot, filepath.Join(dir, locale+".json")))
				continue
			}
			for key, line := range flat {
				lines[key] = line
			}
		}

		out, err := json.MarshalIndent(lines, "", "  ")
		if err != nil {
			return written, unparseable, err
		}
		out = append(out, '\n')

		if err := os.WriteFile(filepath.Join(outDir, locale+".json"), out, 0o644); err != nil {
			return written, unparseable, err
		}
		written = append(written, locale)
	}

	return written, unparseable, nil
}

// findLangDirs returns the language directories under the PHP root: the
// app's resources/lang and every package's resources/lang, app first and
// then packages in name order.
func findLangDirs(apiRoot string) ([]string, error) {
	var dirs []string

	appLang := filepath.Join(apiRoot, "resources", "lang")
	if info, err := os.Stat(appLang); err == nil && info.IsDir() {
		dirs = append(dirs, appLang)
	}

	packages := filepath.Join(apiRoot, "packages")
	entries, err := os.ReadDir(packages)
	if err != nil {
		return dirs, nil
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		lang := filepath.Join(packages, entry.Name(), "resources", "lang")
		if info, err := os.Stat(lang); err == nil && info.IsDir() {
			dirs = append(dirs, lang)
		}
	}

	return dirs, nil
}

// flattenLang walks a parsed language file and records its lines keyed by
// their dotted path: the group name plus every nested key.
func flattenLang(prefix string, lines map[string]any, out map[string]string) error {
	for key, value := range lines {
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}

		switch v := value.(type) {
		case string:
			out[path] = v
		case map[string]any:
			if err := flattenLang(path, v, out); err != nil {
				return err
			}
		case int64:
			out[path] = strconv.FormatInt(v, 10)
		case float64:
			out[path] = strconv.FormatFloat(v, 'g', -1, 64)
		case bool:
			// PHP casts a boolean line to "1" or "" when it prints it.
			if v {
				out[path] = "1"
			} else {
				out[path] = ""
			}
		case nil:
			out[path] = ""
		default:
			return fmt.Errorf("unsupported value %T for %s", value, path)
		}
	}

	return nil
}

// rel renders path relative to root for the blocked list.
func rel(root, path string) string {
	if r, err := filepath.Rel(root, path); err == nil {
		return r
	}

	return path
}
