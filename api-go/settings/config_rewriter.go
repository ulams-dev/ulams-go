package settings

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The config-file rewriter: the Go port of the vendored
// daftspunk/laravel-config-writer logic the settings package carries at
// api/packages/settings/src/ConfigRewriter/ (ConfigRepositoryExtension,
// ConfigRewriter and FileRewriter). It rewrites a value inside a published
// PHP config file with a regex replacement that leaves the file's comments
// and everything else intact, the way PHP's eval-based Config::write does.
//
// The Go framework has no config files and no writable config repository
// (config.Config is a typed struct, read-only once built), so this is a
// package helper the administrable config service calls from its
// saveConfigToFiles branch, not a config-repository extension. See
// port/packages/settings/deviations.md.

// FileRewriter is the Go port of the vendored daftspunk/laravel-config-writer
// FileRewriter: it rewrites array values inside a basic configuration file
// that returns a single array definition (a Laravel config file) while
// maintaining the integrity of the file, leaving comments and advanced
// settings intact. The supported value types are the PHP ones: strings,
// integers, booleans, nulls and single-dimension arrays.
type FileRewriter struct{}

// ToContent is the PHP FileRewriter::toContent: it rewrites each key's value
// in the config file contents and answers the rewritten contents. It verifies
// the rewrite the way PHP verifies it — by reading the rewritten file back —
// and answers an error when a key is missing or its value did not change.
//
// PHP verifies by evaluating the file (eval); the Go port reads the file with
// the PHP array parser below, which handles the literal subset the rewriter
// writes and marks values it cannot read (env() calls, class constants) as
// present-but-unverifiable.
func (r *FileRewriter) ToContent(contents string, newValues map[string]any) (string, error) {
	rewritten := r.parseContent(contents, newValues)

	parsed, err := parsePHPArray(rewritten)
	if err != nil {
		return "", err
	}

	// Sort the keys so the error comes out deterministically when more than
	// one key fails.
	keys := make([]string, 0, len(newValues))
	for key := range newValues {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		expected := newValues[key]

		actual, found := walkPath(parsed, strings.Split(key, "."))
		if !found {
			return "", fmt.Errorf("Unable to rewrite key %q in config, does it exist?", key)
		}

		if _, unverifiable := actual.(unparsedValue); unverifiable {
			// The value is an env() call or a class constant the parser
			// cannot read; PHP evaluates it to its current value, the Go
			// port cannot, so it skips the comparison.
			continue
		}

		if !looseEqual(actual, expected) {
			return "", fmt.Errorf(
				"Unable to rewrite key %q in config, rewrite failed. Expected value = %s; actual value = %s",
				key, jsonValue(expected), jsonValue(actual))
		}
	}

	return rewritten, nil
}

// parseContent is the PHP FileRewriter::parseContent: it rewrites each
// key-value pair in the contents.
func (r *FileRewriter) parseContent(contents string, newValues map[string]any) string {
	result := contents

	keys := make([]string, 0, len(newValues))
	for key := range newValues {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, path := range keys {
		result = r.parseContentValue(result, path, newValues[path])
	}

	return result
}

// parseContentValue is the PHP FileRewriter::parseContentValue: it replaces
// the value of one key with the regex replacement, trying the string,
// constant and array patterns in the PHP order and stopping at the first that
// matches.
func (r *FileRewriter) parseContentValue(contents, path string, value any) string {
	items := strings.Split(path, ".")
	key := items[len(items)-1]
	items = items[:len(items)-1]

	replaceValue := r.writeValueToPhp(value)
	template := "${1}${2}" + escapeDollarSigns(replaceValue)

	patterns := []string{
		r.buildStringExpression(key, items, '\''),
		r.buildStringExpression(key, items, '"'),
		r.buildConstantExpression(key, items),
		r.buildArrayExpression(key, items),
	}

	for _, pattern := range patterns {
		expression := regexp.MustCompile(pattern)

		// FindStringSubmatchIndex answers the whole match and every group's
		// indices; ExpandString needs the full slice to expand $1 and $2.
		location := expression.FindStringSubmatchIndex(contents)
		if location == nil {
			continue
		}

		expanded := expression.ExpandString(nil, template, contents, location)

		return contents[:location[0]] + string(expanded) + contents[location[1]:]
	}

	return contents
}

// writeValueToPhp is the PHP FileRewriter::writeValueToPhp: it renders a
// value as the PHP literal the file should hold.
func (r *FileRewriter) writeValueToPhp(value any) string {
	var replaceValue string

	switch typed := value.(type) {
	case nil:
		replaceValue = "null"
	case bool:
		if typed {
			replaceValue = "true"
		} else {
			replaceValue = "false"
		}
	case string:
		switch {
		case !strings.Contains(typed, "'"):
			replaceValue = "'" + typed + "'"
		case !strings.Contains(typed, "\""):
			replaceValue = "\"" + typed + "\""
		default:
			// A string holding both quote types: PHP falls through to the
			// raw value and the file breaks, the way the vendored library
			// does.
			replaceValue = typed
		}
	case float64:
		replaceValue = formatPHPNumber(typed)
	case int:
		replaceValue = strconv.Itoa(typed)
	case int64:
		replaceValue = strconv.FormatInt(typed, 10)
	case []any, map[string]any:
		if hasNestedArray(typed) {
			// PHP casts a multi-dimension array to the string "Array".
			replaceValue = "Array"
		} else {
			replaceValue = r.writeArrayToPhp(typed)
		}
	default:
		replaceValue = fmt.Sprintf("%v", typed)
	}

	return replaceValue
}

// writeArrayToPhp is the PHP FileRewriter::writeArrayToPhp: it renders a
// single-dimension array as a PHP array literal, skipping nested arrays the
// way the PHP code does.
func (r *FileRewriter) writeArrayToPhp(array any) string {
	var parts []string

	switch typed := array.(type) {
	case []any:
		for _, value := range typed {
			if !isArrayValue(value) {
				parts = append(parts, r.writeValueToPhp(value))
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		for _, key := range keys {
			if value := typed[key]; !isArrayValue(value) {
				parts = append(parts, r.writeValueToPhp(value))
			}
		}
	}

	return "[" + strings.Join(parts, ", ") + "]"
}

// buildStringExpression is the PHP FileRewriter::buildStringExpression: the
// pattern matching a quoted string value.
func (r *FileRewriter) buildStringExpression(targetKey string, arrayItems []string, quoteChar byte) string {
	var expression strings.Builder

	expression.WriteString(r.buildArrayOpeningExpression(arrayItems))
	expression.WriteString(`(['"|]` + regexp.QuoteMeta(targetKey) + `['"|]\s*=>\s*)`)
	expression.WriteString("[" + string(quoteChar) + "]")
	expression.WriteString(`([^` + string(quoteChar) + `]*)`)
	expression.WriteString("[" + string(quoteChar) + "]")

	return expression.String()
}

// buildConstantExpression is the PHP
// FileRewriter::buildConstantExpression: the pattern matching a common
// constant (true, false, null, integers).
func (r *FileRewriter) buildConstantExpression(targetKey string, arrayItems []string) string {
	var expression strings.Builder

	expression.WriteString(r.buildArrayOpeningExpression(arrayItems))
	expression.WriteString(`(['"|]` + regexp.QuoteMeta(targetKey) + `['"|]\s*=>\s*)`)
	expression.WriteString(`([tT][rR][uU][eE]|[fF][aA][lL][sS][eE]|[nN][uU][lL]{2}|[\d]+)`)

	return expression.String()
}

// buildArrayExpression is the PHP FileRewriter::buildArrayExpression: the
// pattern matching a single-level array value.
func (r *FileRewriter) buildArrayExpression(targetKey string, arrayItems []string) string {
	var expression strings.Builder

	expression.WriteString(r.buildArrayOpeningExpression(arrayItems))
	expression.WriteString(`(['"|]` + regexp.QuoteMeta(targetKey) + `['"|]\s*=>\s*)`)
	expression.WriteString(`(?:[aA][rR]{2}[aA][yY]\(|[\[])([^\]|)]*)[\]|)]`)

	return expression.String()
}

// buildArrayOpeningExpression is the PHP
// FileRewriter::buildArrayOpeningExpression: the capture group holding the
// array openings leading to the target key, or an empty group for a top-level
// key.
func (r *FileRewriter) buildArrayOpeningExpression(arrayItems []string) string {
	if len(arrayItems) == 0 {
		// Gotta capture something for $1.
		return "()"
	}

	var openings []string
	for _, item := range arrayItems {
		openings = append(openings, `['"|]`+regexp.QuoteMeta(item)+`['"|]\s*=>\s*(?:[aA][rR]{2}[aA][yY]\(|[\[])`)
	}

	return "(" + strings.Join(openings, `[\s\S]*?`) + `[\s\S]*?)`
}

// ConfigRewriter is the Go port of the PHP ConfigRewriter
// (api/packages/settings/src/ConfigRewriter/ConfigRewriter.php): it locates
// and rewrites one key in one published config file.
type ConfigRewriter struct {
	defaultPath string
	rewriter    *FileRewriter
}

// NewConfigRewriter builds the rewriter for the config directory defaultPath,
// the PHP ConfigRewriter's defaultPath (the application's config path).
func NewConfigRewriter(defaultPath string) *ConfigRewriter {
	return &ConfigRewriter{defaultPath: defaultPath, rewriter: &FileRewriter{}}
}

// Write is the PHP ConfigRewriter::write: it rewrites the item's value in the
// config file the filename names. It answers the error the PHP code throws
// when the file does not exist or does not hold the key.
func (w *ConfigRewriter) Write(item string, value any, filename string) error {
	path := filepath.Join(w.defaultPath, filename+".php")

	contents, err := os.ReadFile(path)
	if err != nil {
		return missingKeyError(filename, item)
	}

	hasKey, err := hasKeyInPHP(string(contents), item)
	if err != nil {
		return missingKeyError(filename, item)
	}
	if !hasKey {
		return missingKeyError(filename, item)
	}

	rewritten, err := w.rewriter.ToContent(string(contents), map[string]any{item: value})
	if err != nil {
		return err
	}

	return os.WriteFile(path, []byte(rewritten), 0o644)
}

// ConfigRepositoryExtension is the Go counterpart of the PHP
// ConfigRepositoryExtension
// (api/packages/settings/src/ConfigRewriter/ConfigRepositoryExtension.php).
// The PHP class extends Laravel's config repository and overrides write() to
// persist a value to its file and update the runtime repository. The Go
// framework has no config repository, so the runtime half is the
// administrable config service's values map, which SetConfig already updated;
// the file half is what this type does.
type ConfigRepositoryExtension struct {
	writer *ConfigRewriter
}

// NewConfigRepositoryExtension builds the extension over the config
// directory defaultPath.
func NewConfigRepositoryExtension(defaultPath string) *ConfigRepositoryExtension {
	return &ConfigRepositoryExtension{writer: NewConfigRewriter(defaultPath)}
}

// Write is the PHP Config::write: it splits the key at the first dot into the
// config file name and the item, rewrites the item in the file and answers
// the error when the file is missing or does not hold the item.
func (e *ConfigRepositoryExtension) Write(key string, value any) error {
	filename, item, _ := strings.Cut(key, ".")

	return e.writer.Write(item, value, filename)
}

// missingKeyError is the exception the PHP ConfigRewriter::getPath throws for
// a file that does not exist or does not hold the key.
func missingKeyError(filename, item string) error {
	return fmt.Errorf("Config file '%s' does not exist or doesn't have key '%s'", filename, item)
}

// hasKeyInPHP is the PHP ConfigRewriter::hasKey: it answers whether the
// config file contents hold the (possibly dotted) key. PHP evaluates the
// file; the Go port reads it with the PHP array parser below.
func hasKeyInPHP(contents, key string) (bool, error) {
	parsed, err := parsePHPArray(contents)
	if err != nil {
		return false, err
	}

	_, found := walkPath(parsed, strings.Split(key, "."))

	return found, nil
}

// unparsedValue marks a config value the PHP array parser cannot read (an
// env() call, a class constant, a concatenation). The key still counts as
// present; its value cannot be verified.
type unparsedValue struct{}

// walkPath navigates a parsed config array by the key parts and answers the
// value at the path, the PHP Arr::has / Arr::get walk.
func walkPath(value any, parts []string) (any, bool) {
	current := value

	for _, part := range parts {
		asMap, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}

		next, ok := asMap[part]
		if !ok {
			return nil, false
		}

		current = next
	}

	return current, true
}

// looseEqual is the PHP loose comparison (!=) the FileRewriter verification
// uses: numbers compare numerically, a numeric string compares with its
// number, null compares with the falsy scalars, and everything else compares
// by type and value.
func looseEqual(actual, expected any) bool {
	if actual == nil || expected == nil {
		if actual == nil && expected == nil {
			return true
		}

		// PHP: null == false, null == 0 and null == "" are true.
		return isPHPFalsy(actual) || isPHPFalsy(expected)
	}

	if actualBool, ok := actual.(bool); ok {
		expectedBool, ok := expected.(bool)
		return ok && actualBool == expectedBool
	}
	if expectedBool, ok := expected.(bool); ok {
		actualBool, ok := actual.(bool)
		return ok && actualBool == expectedBool
	}

	actualNumber, actualIsNumber := toFloat(actual)
	expectedNumber, expectedIsNumber := toFloat(expected)

	if actualIsNumber && expectedIsNumber {
		return actualNumber == expectedNumber
	}
	if actualIsNumber {
		return compareNumberWithPHPString(actualNumber, expected)
	}
	if expectedIsNumber {
		return compareNumberWithPHPString(expectedNumber, actual)
	}

	if actualSlice, ok := actual.([]any); ok {
		expectedSlice, ok := expected.([]any)
		if !ok || len(actualSlice) != len(expectedSlice) {
			return false
		}
		for i := range actualSlice {
			if !looseEqual(actualSlice[i], expectedSlice[i]) {
				return false
			}
		}

		return true
	}

	if actualString, ok := actual.(string); ok {
		expectedString, ok := expected.(string)

		return ok && actualString == expectedString
	}

	return false
}

// isPHPFalsy reports the values PHP compares equal to null.
func isPHPFalsy(value any) bool {
	switch typed := value.(type) {
	case bool:
		return !typed
	case string:
		return typed == ""
	case float64:
		return typed == 0
	case int:
		return typed == 0
	case int64:
		return typed == 0
	}

	return false
}

// compareNumberWithPHPString is the PHP comparison of a number with a string:
// the string must be numeric and equal to the number.
func compareNumberWithPHPString(number float64, value any) bool {
	asString, ok := value.(string)
	if !ok {
		return false
	}

	parsed, err := strconv.ParseFloat(strings.TrimSpace(asString), 64)
	if err != nil {
		return false
	}

	return parsed == number
}

// toFloat answers the numeric value of a scalar, the Go port's PHP numbers
// (JSON decodes them as float64).
func toFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	}

	return 0, false
}

// isArrayValue reports whether the value is a PHP array.
func isArrayValue(value any) bool {
	switch value.(type) {
	case []any, map[string]any:
		return true
	}

	return false
}

// hasNestedArray reports whether the array holds an array at any depth, the
// PHP count($value) === count($value, COUNT_RECURSIVE) check inverted.
func hasNestedArray(value any) bool {
	switch typed := value.(type) {
	case []any:
		for _, element := range typed {
			if hasNestedArray(element) {
				return true
			}
		}
	case map[string]any:
		for _, element := range typed {
			if hasNestedArray(element) {
				return true
			}
		}
	}

	return false
}

// formatPHPNumber renders a number the way PHP renders an int or a float:
// whole numbers without a decimal part, the JSON float64 the port carries
// included.
func formatPHPNumber(number float64) string {
	if number == math.Trunc(number) && math.Abs(number) < 1e15 {
		return strconv.FormatInt(int64(number), 10)
	}

	return strconv.FormatFloat(number, 'g', -1, 64)
}

// escapeDollarSigns escapes the dollar signs of a replacement value the way
// Go's regexp expansion needs ($$ is a literal $); the PHP code escapes them
// with a backslash for preg_replace.
func escapeDollarSigns(value string) string {
	return strings.ReplaceAll(value, "$", "$$")
}

// jsonValue renders a value the way PHP's json_encode does, for the rewrite
// failed error message.
func jsonValue(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}

	return string(encoded)
}

// parsePHPArray is the Go counterpart of PHP's eval('?>' . $contents) for a
// config file: it reads the top-level array a Laravel config file returns. It
// handles the literal subset the rewriter writes and the config files carry —
// single- and double-quoted string keys and values, integers, floats,
// true/false/null in any case, arrays in [..] and array(..) syntax, and
// comments — and marks the values it cannot read (env() calls, class
// constants, concatenations) as unparsedValue so the key still counts as
// present. See port/packages/settings/deviations.md.
func parsePHPArray(contents string) (map[string]any, error) {
	parser := &phpParser{src: contents}

	parser.skipSpace()
	parser.skipPHPOpen()
	parser.skipSpace()
	parser.skipReturn()
	parser.skipSpace()

	value, err := parser.parseValue()
	if err != nil {
		return nil, err
	}

	array, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("config file does not return an array")
	}

	return array, nil
}

// phpParser walks a PHP config file's bytes.
type phpParser struct {
	src string
	pos int
}

func (p *phpParser) atEnd() bool  { return p.pos >= len(p.src) }
func (p *phpParser) peekByte() byte {
	if p.atEnd() {
		return 0
	}

	return p.src[p.pos]
}

func (p *phpParser) advance(n int) { p.pos += n }

// skipSpace skips whitespace and the //, # and block comments.
func (p *phpParser) skipSpace() {
	for !p.atEnd() {
		c := p.src[p.pos]

		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f':
			p.pos++
		case c == '/' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '/':
			p.skipLine()
		case c == '#':
			p.skipLine()
		case c == '/' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '*':
			p.pos += 2
			for p.pos+1 < len(p.src) && !(p.src[p.pos] == '*' && p.src[p.pos+1] == '/') {
				p.pos++
			}
			p.pos += 2
		default:
			return
		}
	}
}

func (p *phpParser) skipLine() {
	p.pos++
	for !p.atEnd() && p.src[p.pos] != '\n' {
		p.pos++
	}
}

// skipPHPOpen skips the opening <?php tag (and a leading BOM).
func (p *phpParser) skipPHPOpen() {
	if strings.HasPrefix(p.src[p.pos:], "\xef\xbb\xbf") {
		p.advance(3)
	}

	if strings.HasPrefix(p.src[p.pos:], "<?php") {
		p.advance(5)
	}
}

// skipReturn consumes the optional return keyword.
func (p *phpParser) skipReturn() {
	if !strings.HasPrefix(p.src[p.pos:], "return") {
		return
	}

	after := p.pos + 6
	if after < len(p.src) {
		c := p.src[after]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			return
		}
	}

	p.advance(6)
}

// parseValue reads one value: a quoted string, a number, true/false/null, an
// array, or anything else as an unparsed value.
func (p *phpParser) parseValue() (any, error) {
	p.skipSpace()
	if p.atEnd() {
		return nil, fmt.Errorf("unexpected end of config file")
	}

	c := p.peekByte()

	switch {
	case c == '\'' || c == '"':
		return p.parseQuotedString()
	case c == '[':
		p.advance(1)

		return p.parseArrayBody()
	case isPHPSpace(c) || isDigit(c) || c == '-' || c == '+' || c == '.':
		if isPHPSpace(c) {
			p.skipSpace()
			c = p.peekByte()
		}
		if isDigit(c) || c == '-' || c == '+' || c == '.' {
			return p.parseNumber()
		}

		return p.parseUnparsed()
	case isPHPIdentStart(c):
		word := p.scanWord()
		switch strings.ToLower(word) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null":
			return nil, nil
		case "array":
			p.skipSpace()
			if p.peekByte() == '(' {
				p.advance(1)

				return p.parseArrayBody()
			}

			return p.parseUnparsed()
		}

		return p.parseUnparsed()
	default:
		return p.parseUnparsed()
	}
}

// parseArrayBody reads the key-value pairs of an array whose opening bracket
// is already consumed, up to and including the closing bracket. A list (the
// keys 0..n-1 in order) answers a []any, everything else a map[string]any.
func (p *phpParser) parseArrayBody() (any, error) {
	type pair struct {
		key   any
		value any
	}

	var pairs []pair

	for {
		p.skipSpace()
		if p.atEnd() {
			return nil, fmt.Errorf("unterminated array in config file")
		}

		if c := p.peekByte(); c == ']' || c == ')' {
			p.advance(1)

			break
		}

		key, err := p.parseKey()
		if err != nil {
			return nil, err
		}

		p.skipSpace()
		if !strings.HasPrefix(p.src[p.pos:], "=>") {
			return nil, fmt.Errorf("expected => in config file")
		}
		p.advance(2)

		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}

		pairs = append(pairs, pair{key: key, value: value})

		p.skipSpace()
		if p.peekByte() == ',' {
			p.advance(1)

			continue
		}
	}

	if len(pairs) == 0 {
		return []any{}, nil
	}

	isList := true
	for i, pr := range pairs {
		key, ok := pr.key.(int)
		if !ok || key != i {
			isList = false

			break
		}
	}

	if isList {
		result := make([]any, len(pairs))
		for i, pr := range pairs {
			result[i] = pr.value
		}

		return result, nil
	}

	result := map[string]any{}
	for _, pr := range pairs {
		result[parsedKeyString(pr.key)] = pr.value
	}

	return result, nil
}

// parseKey reads an array key: a quoted string, an integer, or a bareword
// (a class constant or an unquoted string) up to the =>.
func (p *phpParser) parseKey() (any, error) {
	p.skipSpace()
	if p.atEnd() {
		return nil, fmt.Errorf("unexpected end of config file")
	}

	if c := p.peekByte(); c == '\'' || c == '"' {
		return p.parseQuotedString()
	}

	start := p.pos
	depth := 0

	for !p.atEnd() {
		c := p.src[p.pos]

		if c == '(' || c == '[' {
			depth++
		} else if c == ')' || c == ']' {
			depth--
		} else if depth == 0 && c == '=' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '>' {
			break
		}

		p.pos++
	}

	token := strings.TrimSpace(p.src[start:p.pos])
	if number, err := strconv.Atoi(token); err == nil {
		return number, nil
	}

	return token, nil
}

// parseQuotedString reads a single- or double-quoted string with its escapes.
func (p *phpParser) parseQuotedString() (string, error) {
	quote := p.src[p.pos]
	p.advance(1)

	var result strings.Builder

	for !p.atEnd() {
		c := p.src[p.pos]

		if c == '\\' && p.pos+1 < len(p.src) {
			next := p.src[p.pos+1]

			switch {
			case quote == '\'' && (next == '\\' || next == '\''):
				// Single-quoted strings escape only \\ and \'.
				result.WriteByte(next)
				p.advance(2)
			case next == '\\':
				result.WriteByte('\\')
				p.advance(2)
			case next == '"':
				result.WriteByte('"')
				p.advance(2)
			case next == '\'':
				result.WriteByte('\'')
				p.advance(2)
			case next == 'n':
				result.WriteByte('\n')
				p.advance(2)
			case next == 't':
				result.WriteByte('\t')
				p.advance(2)
			case next == 'r':
				result.WriteByte('\r')
				p.advance(2)
			default:
				// An escape the port does not interpret: keep it as written.
				result.WriteByte('\\')
				result.WriteByte(next)
				p.advance(2)
			}

			continue
		}

		if c == quote {
			p.advance(1)

			return result.String(), nil
		}

		result.WriteByte(c)
		p.advance(1)
	}

	return "", fmt.Errorf("unterminated string in config file")
}

// parseNumber reads an integer or float literal.
func (p *phpParser) parseNumber() (any, error) {
	start := p.pos

	for !p.atEnd() {
		c := p.src[p.pos]

		if isDigit(c) || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-' ||
			(c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == 'x' || c == 'X' {
			p.pos++

			continue
		}

		break
	}

	token := p.src[start:p.pos]

	if number, err := strconv.ParseInt(token, 0, 64); err == nil {
		return float64(number), nil
	}
	if number, err := strconv.ParseFloat(token, 64); err == nil {
		return number, nil
	}

	return unparsedValue{}, nil
}

// parseUnparsed skips a value the parser cannot read (an env() call, a class
// constant, a concatenation) up to the next comma or the closing bracket at
// the array's depth, without consuming it.
func (p *phpParser) parseUnparsed() (any, error) {
	depth := 0

	for !p.atEnd() {
		c := p.src[p.pos]

		switch c {
		case '\'', '"':
			p.skipQuotedRaw()

			continue
		case '(', '[':
			depth++
		case ')', ']':
			if depth == 0 {
				return unparsedValue{}, nil
			}
			depth--
		case ',':
			if depth == 0 {
				return unparsedValue{}, nil
			}
		}

		p.pos++
	}

	return unparsedValue{}, nil
}

// skipQuotedRaw skips a quoted string without interpreting it.
func (p *phpParser) skipQuotedRaw() {
	quote := p.src[p.pos]
	p.advance(1)

	for !p.atEnd() {
		c := p.src[p.pos]

		if c == '\\' {
			p.advance(2)

			continue
		}
		if c == quote {
			p.advance(1)

			return
		}

		p.advance(1)
	}
}

func (p *phpParser) scanWord() string {
	start := p.pos
	for !p.atEnd() && isPHPIdentPart(p.src[p.pos]) {
		p.pos++
	}

	return p.src[start:p.pos]
}

func isPHPSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isPHPIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c >= 0x80
}

func isPHPIdentPart(c byte) bool { return isPHPIdentStart(c) || isDigit(c) }

// parsedKeyString renders a parsed array key as the string key of the result
// map.
func parsedKeyString(key any) string {
	switch typed := key.(type) {
	case string:
		return typed
	case int:
		return strconv.Itoa(typed)
	}

	return fmt.Sprintf("%v", key)
}