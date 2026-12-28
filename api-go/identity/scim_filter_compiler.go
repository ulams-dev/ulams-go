package identity

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/model"
)

// This file ports Ulams\Identity\Services\Scim\FilterCompiler
// (api/packages/identity/src/Services/Scim/FilterCompiler.php): it turns a
// parsed filter (ScimParseFilter) into query constraints. Attributes are
// looked up in a fixed map of the resource, so a column name never comes from
// the client; every client value is a bound parameter (the only literals in
// SQL are IS TRUE / IS NOT TRUE / 1 = 1 / 1 = 0). Unsupported attributes or
// operators are an invalidFilter error.
//
// The PHP compiler returns a closure per node that adds `whereRaw` / `where`
// / `orWhere` / `whereNot` clauses to a nested Eloquent where builder. The Go
// framework's builder is immutable and has no NOT-group, so the port compiles
// every node into a raw SQL fragment (the SQL text plus its ordered bindings —
// exactly the SQL the PHP closures assemble) and applies the whole filter with
// a single WhereRaw. The generated SQL is the same; see
// port/packages/identity/deviations.md.

// scimSchemaPrefixes is the PHP FilterCompiler::SCHEMA_PREFIXES: the URN
// prefixes stripped from an attribute name before the map lookup.
var scimSchemaPrefixes = []string{
	"urn:ietf:params:scim:schemas:extension:enterprise:2.0:user:",
	"urn:ietf:params:scim:schemas:core:2.0:user:",
	"urn:ietf:params:scim:schemas:core:2.0:group:",
}

// scimDateTimePattern is the PHP ISO 8601 validation regex the datetime case
// carries: a date, with an optional time of day and zone.
var scimDateTimePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(?:[Tt ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:[Zz]|[+-]\d{2}:?\d{2})?)?$`)

// scimDateTimeLayouts are the layouts scimParseDateTime tries, in order: the
// zone-carrying forms first, then the bare forms (parsed in UTC, the PHP
// application's timezone).
var scimDateTimeLayouts = []string{
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02T15:04Z07:00",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02",
}

// ScimFilterScope is the PHP attribute-map `scope` entry (member only): extra
// SQL and bindings that limit which users count as members, so a client cannot
// probe users it does not manage.
type ScimFilterScope struct {
	// SQL is the extra SQL appended inside the EXISTS subquery.
	SQL string
	// Bindings are the values the extra SQL binds.
	Bindings []any
}

// ScimFilterAttr is one entry of the PHP attribute map: `col` (the SQL
// expression), `type` (string | int | bool | datetime | const | member),
// `value` (const only), `exact` (case-exact strings) and `scope` (member only).
// A `string` attribute compares case-insensitively, as SCIM's default
// (caseExact false); set Exact for case-exact attributes.
type ScimFilterAttr struct {
	Col   string
	Type  string
	Value any
	Exact bool
	Scope *ScimFilterScope
}

// ScimUserFilterAttributes is the Go port of ScimUsersController::FILTERABLE,
// ported verbatim: the attributes a SCIM client may filter users on.
func ScimUserFilterAttributes() map[string]ScimFilterAttr {
	return map[string]ScimFilterAttr{
		"id":                {Col: "users.id", Type: "int"},
		"username":          {Col: "x.user_name_key", Type: "string"},
		"externalid":        {Col: "x.external_id", Type: "string", Exact: true},
		"emails.value":      {Col: "users.email", Type: "string"},
		"emails.type":       {Type: "const", Value: "work"},
		"emails.primary":    {Type: "const", Value: true},
		"active":            {Col: "users.is_active", Type: "bool"},
		"name.givenname":    {Col: "users.first_name", Type: "string"},
		"name.familyname":   {Col: "users.last_name", Type: "string"},
		"meta.lastmodified": {Col: "users.updated_at", Type: "datetime"},
		"meta.created":      {Col: "users.created_at", Type: "datetime"},
	}
}

// ScimGroupFilterAttributes is the Go port of ScimGroupsController::filterable,
// ported verbatim: the attributes a SCIM client may filter groups on. The
// members.value scope limits the members to the ones this provider
// provisioned, so a filter cannot probe other accounts; its binding is the
// provider id.
func ScimGroupFilterAttributes(provider *IdentityProvider) map[string]ScimFilterAttr {
	return map[string]ScimFilterAttr{
		"id":                {Col: "groups.id", Type: "int"},
		"displayname":       {Col: "groups.name", Type: "string"},
		"externalid":        {Col: "x.external_id", Type: "string", Exact: true},
		"members.value": {Type: "member", Scope: &ScimFilterScope{
			SQL:      " AND gu.user_id IN (SELECT local_id FROM identity_external_ids WHERE provider_id = ? AND resource_type = 'user' AND deleted_at IS NULL)",
			Bindings: []any{provider.ID},
		}},
		"meta.lastmodified": {Col: "groups.updated_at", Type: "datetime"},
		"meta.created":      {Col: "groups.created_at", Type: "datetime"},
	}
}

// scimSQLFragment is one compiled filter node: the raw SQL text and the values
// its `?` placeholders bind, in order.
type scimSQLFragment struct {
	sql      string
	bindings []any
}

// ScimFilterCompiler compiles parsed SCIM filter nodes into query constraints
// against a fixed attribute map, the PHP FilterCompiler. The type parameter is
// the resource the query is over; the attribute map is the compiler's state.
type ScimFilterCompiler[T any] struct {
	attributes map[string]ScimFilterAttr
}

// NewScimFilterCompiler builds a compiler over the given attribute map, the
// PHP FilterCompiler constructor.
func NewScimFilterCompiler[T any](attributes map[string]ScimFilterAttr) *ScimFilterCompiler[T] {
	return &ScimFilterCompiler[T]{attributes: attributes}
}

// Apply is the Go port of FilterCompiler::apply: it compiles the node and adds
// the resulting constraint to the query. The PHP `where(closure)` wraps the
// compiled node in a group, so the fragment is wrapped in parentheses here.
func (c *ScimFilterCompiler[T]) Apply(q *model.Builder[T], node *ScimFilterNode) (*model.Builder[T], error) {
	fragment, err := c.compile(node, "")
	if err != nil {
		return nil, err
	}

	return q.WhereRaw("("+fragment.sql+")", fragment.bindings...), nil
}

// compile is the Go port of FilterCompiler::compile: it turns one node into a
// SQL fragment. The scope is the value-path prefix (`emails.`) that attribute
// names are looked up under.
func (c *ScimFilterCompiler[T]) compile(node *ScimFilterNode, scope string) (scimSQLFragment, error) {
	switch node.Kind {
	case "and":
		left, err := c.compile(node.L, scope)
		if err != nil {
			return scimSQLFragment{}, err
		}
		right, err := c.compile(node.R, scope)
		if err != nil {
			return scimSQLFragment{}, err
		}

		return scimSQLFragment{
			sql:      "(" + left.sql + ") AND (" + right.sql + ")",
			bindings: scimConcatBindings(left.bindings, right.bindings),
		}, nil
	case "or":
		left, err := c.compile(node.L, scope)
		if err != nil {
			return scimSQLFragment{}, err
		}
		right, err := c.compile(node.R, scope)
		if err != nil {
			return scimSQLFragment{}, err
		}

		return scimSQLFragment{
			sql:      "(" + left.sql + ") OR (" + right.sql + ")",
			bindings: scimConcatBindings(left.bindings, right.bindings),
		}, nil
	case "not":
		inner, err := c.compile(node.N, scope)
		if err != nil {
			return scimSQLFragment{}, err
		}

		return scimSQLFragment{sql: "NOT (" + inner.sql + ")", bindings: inner.bindings}, nil
	case "path":
		if scope != "" {
			return scimSQLFragment{}, ScimInvalidFilter("Value path filters cannot be nested.")
		}
		prefix := scimNormaliseAttribute(node.Attr)
		if !c.hasChildren(prefix) {
			return scimSQLFragment{}, ScimInvalidFilter("Filtering on \"" + scimClip(node.Attr) + "\" with a value path is not supported.")
		}

		return c.compile(node.Filter, prefix+".")
	case "pr":
		spec, err := c.spec(scope+scimNormaliseAttribute(node.Attr), node.Attr)
		if err != nil {
			return scimSQLFragment{}, err
		}

		return c.present(spec)
	default: // cmp
		spec, err := c.spec(scope+scimNormaliseAttribute(node.Attr), node.Attr)
		if err != nil {
			return scimSQLFragment{}, err
		}

		return c.compare(spec, node.Op, node.Value, node.Attr)
	}
}

// scimNormaliseAttribute is the Go port of FilterCompiler::normalise: the
// lower-cased attribute name with any schema URN prefix stripped.
func scimNormaliseAttribute(attr string) string {
	lower := strings.ToLower(attr)
	for _, prefix := range scimSchemaPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return lower[len(prefix):]
		}
	}

	return lower
}

// hasChildren is the Go port of FilterCompiler::hasChildren: whether any
// attribute key starts with the value-path prefix.
func (c *ScimFilterCompiler[T]) hasChildren(prefix string) bool {
	for key := range c.attributes {
		if strings.HasPrefix(key, prefix+".") {
			return true
		}
	}

	return false
}

// spec is the Go port of FilterCompiler::spec: the attribute-map entry for a
// path, or an invalidFilter error when the attribute is not filterable.
func (c *ScimFilterCompiler[T]) spec(path, original string) (ScimFilterAttr, error) {
	attr, ok := c.attributes[path]
	if !ok {
		return ScimFilterAttr{}, ScimInvalidFilter("Filtering on \"" + scimClip(original) + "\" is not supported.")
	}

	return attr, nil
}

// present is the Go port of FilterCompiler::present: the `pr` (presence) test
// for an attribute.
func (c *ScimFilterCompiler[T]) present(spec ScimFilterAttr) (scimSQLFragment, error) {
	switch spec.Type {
	case "string":
		return scimSQLFragment{sql: "(" + spec.Col + " IS NOT NULL AND " + spec.Col + " <> '')"}, nil
	case "member":
		sql := "EXISTS (SELECT 1 FROM group_user gu WHERE gu.group_id = groups.id"
		var bindings []any
		if spec.Scope != nil {
			sql += spec.Scope.SQL
			bindings = spec.Scope.Bindings
		}
		sql += ")"

		return scimSQLFragment{sql: sql, bindings: bindings}, nil
	case "const":
		// The PHP `$spec['value'] !== null && $spec['value'] !== ''`.
		result := spec.Value != nil && spec.Value != ""

		return scimSQLFragment{sql: scimBoolLiteral(result)}, nil
	default:
		return scimSQLFragment{sql: spec.Col + " IS NOT NULL"}, nil
	}
}

// compare is the Go port of FilterCompiler::compare: one comparison against an
// attribute, dispatched on the attribute's type.
func (c *ScimFilterCompiler[T]) compare(spec ScimFilterAttr, op string, value any, original string) (scimSQLFragment, error) {
	col := spec.Col
	switch spec.Type {
	case "const":
		result, err := c.evaluateConst(spec.Value, op, value, original)
		if err != nil {
			return scimSQLFragment{}, err
		}

		return scimSQLFragment{sql: scimBoolLiteral(result)}, nil
	case "bool":
		valueBool, isBool := value.(bool)
		if !isBool || (op != "eq" && op != "ne") {
			return scimSQLFragment{}, ScimInvalidFilter("\"" + scimClip(original) + "\" is a boolean: use eq or ne with true or false.")
		}
		isTrue := (op == "eq") == valueBool

		return scimSQLFragment{sql: col + scimIsTrueSQL(isTrue)}, nil
	case "member":
		if op != "eq" && op != "ne" {
			return scimSQLFragment{}, ScimInvalidFilter("Members can be filtered with eq and ne only.")
		}
		id := scimIntValue(value)
		if id == nil {
			return scimSQLFragment{sql: scimBoolLiteral(op == "ne")}, nil
		}
		not := ""
		if op == "ne" {
			not = "NOT "
		}
		scopeSQL := ""
		var scopeBindings []any
		if spec.Scope != nil {
			scopeSQL = spec.Scope.SQL
			scopeBindings = spec.Scope.Bindings
		}
		sql := not + "EXISTS (SELECT 1 FROM group_user gu WHERE gu.group_id = groups.id AND gu.user_id = ?" + scopeSQL + ")"

		return scimSQLFragment{sql: sql, bindings: scimConcatBindings([]any{*id}, scopeBindings)}, nil
	case "int":
		if value == nil && (op == "eq" || op == "ne") {
			return scimSQLFragment{sql: col + scimIsNullSQL(op == "eq")}, nil
		}
		intValue := scimIntValue(value)
		if op == "co" || op == "sw" || op == "ew" {
			return scimSQLFragment{}, ScimInvalidFilter("\"" + scimClip(original) + "\" is a number: co, sw and ew do not apply.")
		}
		if intValue == nil {
			return scimSQLFragment{sql: scimBoolLiteral(op == "ne")}, nil
		}

		return scimBinary(col, op, *intValue)
	case "datetime":
		if op == "co" || op == "sw" || op == "ew" {
			return scimSQLFragment{}, ScimInvalidFilter("\"" + scimClip(original) + "\" is a date: co, sw and ew do not apply.")
		}
		raw, isString := value.(string)
		if !isString || !scimDateTimePattern.MatchString(raw) {
			return scimSQLFragment{}, ScimInvalidFilter("\"" + scimClip(original) + "\" needs an ISO 8601 date-time in quotes.")
		}
		at, err := scimParseDateTime(raw)
		if err != nil {
			return scimSQLFragment{}, ScimInvalidFilter("\"" + scimClip(original) + "\" needs an ISO 8601 date-time.")
		}

		return scimBinary(col, op, at)
	default: // string
		if value == nil && (op == "eq" || op == "ne") {
			return scimSQLFragment{sql: col + scimIsNullSQL(op == "eq")}, nil
		}
		raw, isString := value.(string)
		if !isString {
			return scimSQLFragment{}, ScimInvalidFilter("\"" + scimClip(original) + "\" is a string: put the value in quotes.")
		}
		lhs := col
		needle := raw
		if !spec.Exact {
			lhs = "LOWER(" + col + ")"
			needle = strings.ToLower(raw)
		}
		switch op {
		case "eq":
			return scimSQLFragment{sql: lhs + " = ?", bindings: []any{needle}}, nil
		case "ne":
			return scimSQLFragment{sql: "(" + lhs + " <> ? OR " + col + " IS NULL)", bindings: []any{needle}}, nil
		case "co":
			return scimSQLFragment{sql: lhs + " LIKE ? ESCAPE '!'", bindings: []any{"%" + scimLike(needle) + "%"}}, nil
		case "sw":
			return scimSQLFragment{sql: lhs + " LIKE ? ESCAPE '!'", bindings: []any{scimLike(needle) + "%"}}, nil
		case "ew":
			return scimSQLFragment{sql: lhs + " LIKE ? ESCAPE '!'", bindings: []any{"%" + scimLike(needle)}}, nil
		default:
			return scimBinary(lhs, op, needle)
		}
	}
}

func scimIsTrueSQL(isTrue bool) string {
	if isTrue {
		return " IS TRUE"
	}

	return " IS NOT TRUE"
}

func scimIsNullSQL(isEq bool) string {
	if isEq {
		return " IS NULL"
	}

	return " IS NOT NULL"
}

// scimBinary is the Go port of FilterCompiler::binary: a comparison operator
// against a left-hand side.
func scimBinary(lhs, op string, value any) (scimSQLFragment, error) {
	var sqlOp string
	switch op {
	case "eq":
		sqlOp = "="
	case "ne":
		sqlOp = "<>"
	case "gt":
		sqlOp = ">"
	case "ge":
		sqlOp = ">="
	case "lt":
		sqlOp = "<"
	case "le":
		sqlOp = "<="
	default:
		return scimSQLFragment{}, ScimInvalidFilter("This operator does not apply to the attribute.")
	}
	if op == "ne" {
		return scimSQLFragment{sql: "(" + lhs + " <> ? OR " + lhs + " IS NULL)", bindings: []any{value}}, nil
	}

	return scimSQLFragment{sql: lhs + " " + sqlOp + " ?", bindings: []any{value}}, nil
}

// evaluateConst is the Go port of FilterCompiler::evaluate: a comparison
// against an attribute that has one fixed value (an e-mail's `type` is always
// "work").
func (c *ScimFilterCompiler[T]) evaluateConst(actual any, op string, value any, original string) (bool, error) {
	if actualBool, isBool := actual.(bool); isBool {
		valueBool, ok := value.(bool)
		if !ok || (op != "eq" && op != "ne") {
			return false, ScimInvalidFilter("\"" + scimClip(original) + "\" is a boolean: use eq or ne with true or false.")
		}
		if op == "eq" {
			return actualBool == valueBool, nil
		}

		return actualBool != valueBool, nil
	}
	valueStr, isString := value.(string)
	if !isString {
		return false, ScimInvalidFilter("\"" + scimClip(original) + "\" is a string: put the value in quotes.")
	}
	a := strings.ToLower(scimScalarText(actual))
	v := strings.ToLower(valueStr)
	switch op {
	case "eq":
		return a == v, nil
	case "ne":
		return a != v, nil
	case "co":
		return strings.Contains(a, v), nil
	case "sw":
		return strings.HasPrefix(a, v), nil
	case "ew":
		return strings.HasSuffix(a, v), nil
	case "gt":
		return a > v, nil
	case "ge":
		return a >= v, nil
	case "lt":
		return a < v, nil
	case "le":
		return a <= v, nil
	default:
		return false, nil
	}
}

// scimIntValue is the Go port of FilterCompiler::intValue: an int from an int
// value or a one-to-eighteen-digit string, nil otherwise.
func scimIntValue(value any) *int64 {
	switch n := value.(type) {
	case int64:
		return &n
	case int:
		v := int64(n)

		return &v
	case string:
		if scimIDPattern.MatchString(n) {
			if v, err := strconv.ParseInt(n, 10, 64); err == nil {
				return &v
			}
		}
	}

	return nil
}

// scimLike is the Go port of FilterCompiler::like: the LIKE wildcards escaped
// with the `!` escape character.
func scimLike(needle string) string {
	needle = strings.ReplaceAll(needle, "!", "!!")
	needle = strings.ReplaceAll(needle, "%", "!%")
	needle = strings.ReplaceAll(needle, "_", "!_")

	return needle
}

// scimClip is the Go port of FilterCompiler::clip: the first 60 runes, for an
// error message.
func scimClip(s string) string {
	return scimTruncate(s, 60)
}

// scimBoolLiteral is the Go port of FilterCompiler::constant.
func scimBoolLiteral(result bool) string {
	if result {
		return "1 = 1"
	}

	return "1 = 0"
}

// scimConcatBindings joins two binding lists in order.
func scimConcatBindings(a, b []any) []any {
	out := make([]any, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)

	return out
}

// scimScalarText renders a scalar the way the PHP (string) cast does, for the
// const evaluation.
func scimScalarText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "1"
		}

		return ""
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", t)
	}
}

// scimParseDateTime parses an ISO 8601 date-time the way Carbon::parse does
// for the formats the validation regex allows: a value with a zone keeps it, a
// bare value is read in UTC (the PHP application's timezone), and the result is
// converted to UTC.
func scimParseDateTime(value string) (time.Time, error) {
	normalized := value
	if len(normalized) >= 11 && (normalized[10] == 't' || normalized[10] == ' ') {
		normalized = normalized[:10] + "T" + normalized[11:]
	}
	for _, layout := range scimDateTimeLayouts {
		if t, err := time.ParseInLocation(layout, normalized, time.UTC); err == nil {
			return t.UTC(), nil
		}
	}

	return time.Time{}, fmt.Errorf("identity: %q is not an ISO 8601 date-time", value)
}