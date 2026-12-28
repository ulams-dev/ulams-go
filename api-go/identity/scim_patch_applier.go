package identity

import (
	"regexp"
	"strconv"
	"strings"
)

// This file ports Ulams\Identity\Services\Scim\PatchApplier
// (api/packages/identity/src/Services/Scim/PatchApplier.php): it applies the
// operations of a SCIM PatchOp request (RFC 7644 3.5.2) to the SCIM
// representation of a resource and returns the changed representation. Nothing
// is written here: the caller validates the result like a PUT body and writes
// it in one transaction, so a failing operation leaves the resource as it was.
//
// Handled: `add`, `replace`, `remove` (the `op` in any letter case), with and
// without `path`, paths with a schema URN prefix (enterprise extension),
// sub-attributes (`name.givenName`), value paths
// (`members[value eq "x"]`, `emails[type eq "work"].value`) and the client
// quirks seen in practice: Entra ID sends `"False"` strings and `replace`
// without a path, and removes group members with `path: members` plus the list
// to remove as `value`; Okta sends `add` for members.
//
// The PHP document is an array passed by value, so a failing operation leaves
// the caller's array untouched; the Go port deep-copies the resource at the
// start of Apply for the same guarantee. PHP arrays carry list/map semantics
// that the Go types encode directly: a JSON array is a []any (a PHP list), a
// JSON object a map[string]any (a PHP non-list array).

// ScimPatchOpSchema is the PHP PatchApplier::SCHEMA constant.
const ScimPatchOpSchema = "urn:ietf:params:scim:api:messages:2.0:PatchOp"

// scimPatchReadOnly is the PHP PatchApplier::READ_ONLY: the attributes clients
// cannot change.
var scimPatchReadOnly = []string{"id", "meta", "schemas", "groups"}

// scimNamePattern is the PHP PatchApplier::name regex: a SCIM attribute name.
var scimNamePattern = regexp.MustCompile(`^[A-Za-z$][A-Za-z0-9$_\-]*$`)

// ScimPatchApplier applies SCIM PatchOp operations to a resource
// representation, the PHP PatchApplier. multiValued lists the lower-case names
// of the resource's multi-valued attributes, known the attribute names with
// their canonical spelling, and schemaUrns the URNs a path may start with
// (extension and core).
type ScimPatchApplier struct {
	multiValued []string
	known       []string
	schemaUrns  []string
}

// NewScimPatchApplier builds an applier, the PHP PatchApplier constructor.
func NewScimPatchApplier(multiValued, known, schemaUrns []string) *ScimPatchApplier {
	return &ScimPatchApplier{multiValued: multiValued, known: known, schemaUrns: schemaUrns}
}

// ScimUserPatchApplier is the Go port of ScimUsersController::patcher: the
// applier for a user resource.
func ScimUserPatchApplier() *ScimPatchApplier {
	return NewScimPatchApplier(
		[]string{"emails", "phonenumbers", "addresses", "groups"},
		[]string{"userName", "externalId", "name", "displayName", "title", "emails", "active", "givenName", "familyName", "formatted", "value", "type", "primary",
			"employeeNumber", "costCenter", "organization", "division", "department", "manager"},
		[]string{ScimEnterpriseUserSchema, ScimUserSchema},
	)
}

// ScimGroupPatchApplier is the Go port of ScimGroupsController::patcher: the
// applier for a group resource.
func ScimGroupPatchApplier() *ScimPatchApplier {
	return NewScimPatchApplier(
		[]string{"members"},
		[]string{"displayName", "externalId", "members", "value", "display", "type"},
		[]string{ScimGroupSchema},
	)
}

// Apply is the Go port of PatchApplier::apply: it validates the PatchOp body,
// applies every operation to a copy of the resource and returns the changed
// representation. The resource is deep-copied first, so a failing operation
// leaves the caller's map untouched, the PHP value semantics.
func (a *ScimPatchApplier) Apply(resource, body map[string]any) (map[string]any, error) {
	doc := scimDeepCopyMap(resource)

	if !a.bodyHasPatchSchema(body) {
		return nil, ScimInvalidSyntax("The request must list " + ScimPatchOpSchema + " in schemas.")
	}

	opsRaw := body["Operations"]
	if opsRaw == nil {
		opsRaw = body["operations"]
	}
	ops, isList := opsRaw.([]any)
	if !isList || len(ops) == 0 {
		return nil, ScimInvalidSyntax("Operations must be a non-empty list.")
	}
	if len(ops) > 100 {
		return nil, ScimTooMany("At most 100 operations per request.")
	}

	for _, opRaw := range ops {
		opMap, ok := opRaw.(map[string]any)
		if !ok {
			return nil, ScimInvalidSyntax("Every operation needs an op.")
		}
		opVal, hasOp := opMap["op"]
		opStr, opIsStr := opVal.(string)
		if !hasOp || !opIsStr {
			return nil, ScimInvalidSyntax("Every operation needs an op.")
		}
		op := strings.ToLower(opStr)
		if op != "add" && op != "replace" && op != "remove" {
			return nil, ScimInvalidSyntax("The op must be add, replace or remove.")
		}

		var path *string
		if pathVal, hasPath := opMap["path"]; hasPath && pathVal != nil {
			pathStr, pathIsStr := pathVal.(string)
			if !pathIsStr {
				return nil, ScimInvalidPath("The path is not valid.")
			}
			trimmed := strings.TrimSpace(pathStr)
			if trimmed == "" || len(pathStr) > 500 {
				return nil, ScimInvalidPath("The path is not valid.")
			}
			path = &trimmed
		}

		value, hasValue := opMap["value"]
		if err := a.operation(doc, op, path, value, hasValue); err != nil {
			return nil, err
		}
	}

	return doc, nil
}

// bodyHasPatchSchema is the PHP schemas check: the body must list the PatchOp
// schema URN among its (scalar) schemas.
func (a *ScimPatchApplier) bodyHasPatchSchema(body map[string]any) bool {
	schemasRaw, ok := body["schemas"]
	if !ok || !scimIsArrayLike(schemasRaw) {
		return false
	}
	for _, s := range scimArrayValues(schemasRaw) {
		if str, isScalar := scimScalarString(s); isScalar && str == ScimPatchOpSchema {
			return true
		}
	}

	return false
}

// operation is the Go port of PatchApplier::operation: one operation applied
// to the document. A nil path means the value is an object of attributes, each
// applied as its own operation.
func (a *ScimPatchApplier) operation(doc map[string]any, op string, path *string, value any, hasValue bool) error {
	if path == nil {
		if op == "remove" {
			return ScimNoTarget("A remove operation needs a path.")
		}
		valueMap, ok := value.(map[string]any)
		if !ok {
			return ScimInvalidValue("Without a path the value must be an object of attributes.")
		}
		for key, v := range valueMap {
			if scimIsReadOnly(key) {
				// Clients echo these back; they are not an error without a path.
				continue
			}
			if urn, isExtension := a.isExtensionUrn(key); isExtension {
				if subMap, ok := v.(map[string]any); ok {
					for subKey, subValue := range subMap {
						if err := a.operation(doc, op, scimStringPtr(urn+":"+subKey), subValue, true); err != nil {
							return err
						}
					}
					continue
				}
			}
			if err := a.operation(doc, op, scimStringPtr(key), v, true); err != nil {
				return err
			}
		}

		return nil
	}

	extension, rest := a.splitUrn(*path)
	if extension != "" && rest == "" {
		// The whole extension object.
		if op == "remove" {
			delete(doc, extension)
			return nil
		}
		valueMap, ok := value.(map[string]any)
		if !ok {
			return ScimInvalidValue("The extension value must be an object.")
		}
		if op == "replace" {
			doc[extension] = valueMap
		} else {
			existing, _ := doc[extension].(map[string]any)
			if existing == nil {
				existing = map[string]any{}
			}
			doc[extension] = scimArrayReplace(existing, valueMap)
		}

		return nil
	}

	attr, filter, sub, err := a.parseAttributePath(rest)
	if err != nil {
		return err
	}

	if scimIsReadOnly(attr) && extension == "" {
		return ScimMutability("\"" + attr + "\" is read-only.")
	}

	var container map[string]any
	if extension != "" {
		if m, ok := doc[extension].(map[string]any); ok {
			container = m
		} else {
			container = map[string]any{}
			doc[extension] = container
		}
	} else {
		container = doc
	}
	attr = a.canonical(attr, container)
	if err := a.applyAttribute(container, op, attr, filter, sub, value, hasValue); err != nil {
		return err
	}
	if extension != "" && len(container) == 0 {
		delete(doc, extension)
	}

	return nil
}

// applyAttribute is the Go port of PatchApplier::applyAttribute: one attribute
// operation on a container, dispatching on the value path, the sub-attribute
// and the multi-valued-ness.
func (a *ScimPatchApplier) applyAttribute(c map[string]any, op, attr string, filter *ScimFilterNode, sub string, value any, hasValue bool) error {
	multi := a.isMultiValued(attr)

	if filter != nil {
		if !multi {
			return ScimInvalidPath("\"" + attr + "\" is not multi-valued, so it cannot take a filter.")
		}
		list := scimAttrList(c, attr)
		var hits []int
		for i, element := range list {
			elementMap, ok := element.(map[string]any)
			if !ok {
				continue
			}
			matched, err := a.matches(filter, elementMap)
			if err != nil {
				return err
			}
			if matched {
				hits = append(hits, i)
			}
		}
		if op == "remove" {
			newList := make([]any, 0, len(list))
			for i, element := range list {
				if !scimContainsInt(hits, i) {
					newList = append(newList, element)
					continue
				}
				if sub != "" {
					if elementMap, ok := element.(map[string]any); ok {
						delete(elementMap, a.canonical(sub, elementMap))
						newList = append(newList, elementMap)
					}
				}
				// Without a sub-attribute the whole element is dropped.
			}
			c[attr] = newList

			return nil
		}
		if len(hits) == 0 {
			return ScimNoTarget("No value of \"" + attr + "\" matches the filter.")
		}
		for _, i := range hits {
			elementMap, _ := list[i].(map[string]any)
			if sub != "" {
				elementMap[a.canonical(sub, elementMap)] = value
				continue
			}
			valueMap, ok := value.(map[string]any)
			if !ok {
				return ScimInvalidValue("The value must be an object.")
			}
			if op == "replace" {
				list[i] = valueMap
			} else {
				list[i] = scimArrayReplace(elementMap, valueMap)
			}
		}
		c[attr] = list

		return nil
	}

	if sub != "" {
		if multi {
			list := scimAttrList(c, attr)
			switch {
			case op == "remove":
				for i := range list {
					if elementMap, ok := list[i].(map[string]any); ok {
						delete(elementMap, a.canonical(sub, elementMap))
					}
				}
			case len(list) == 0:
				list = []any{map[string]any{sub: value}}
			default:
				for i := range list {
					if elementMap, ok := list[i].(map[string]any); ok {
						elementMap[a.canonical(sub, elementMap)] = value
					}
				}
			}
			c[attr] = list

			return nil
		}
		if op == "remove" {
			if attrVal, ok := c[attr]; ok && attrVal != nil {
				if attrMap, ok := attrVal.(map[string]any); ok {
					delete(attrMap, a.canonical(sub, attrMap))
				}
			}

			return nil
		}
		if attrVal, ok := c[attr]; ok && attrVal != nil {
			if _, isMap := attrVal.(map[string]any); !isMap {
				return ScimInvalidPath("\"" + attr + "\" has no sub-attributes.")
			}
		}
		attrMap, _ := c[attr].(map[string]any)
		if attrMap == nil {
			attrMap = map[string]any{}
			c[attr] = attrMap
		}
		attrMap[a.canonical(sub, attrMap)] = value

		return nil
	}

	if op == "remove" {
		if multi && hasValue && scimIsArrayLike(value) {
			// Entra ID: remove the listed members/values from the attribute.
			drop := map[string]bool{}
			for _, v := range scimArrayValues(value) {
				if m, ok := v.(map[string]any); ok {
					drop[strings.ToLower(scimScalarText(m["value"]))] = true
				} else if scimIsScalar(v) {
					drop[strings.ToLower(scimScalarText(v))] = true
				}
			}
			existing := scimAttrList(c, attr)
			newList := make([]any, 0, len(existing))
			for _, e := range existing {
				key := scimElementValueKey(e)
				if !drop[key] {
					newList = append(newList, e)
				}
			}
			c[attr] = newList

			return nil
		}
		delete(c, attr)

		return nil
	}

	if multi {
		incoming, err := a.asList(value, attr)
		if err != nil {
			return err
		}
		if op == "replace" {
			c[attr] = incoming

			return nil
		}
		existing := scimAttrList(c, attr)
		for _, element := range incoming {
			elementMap, _ := element.(map[string]any)
			key := strings.ToLower(scimScalarText(elementMap["value"]))
			kept := make([]any, 0, len(existing))
			for _, e := range existing {
				if key == "" || scimElementValueKey(e) != key {
					kept = append(kept, e)
				}
			}
			existing = kept
			if primary, ok := elementMap["primary"].(bool); ok && primary {
				for _, e := range existing {
					if m, ok := e.(map[string]any); ok {
						m["primary"] = false
					}
				}
			}
			existing = append(existing, element)
		}
		c[attr] = existing

		return nil
	}

	if op == "add" {
		if valueMap, ok := value.(map[string]any); ok {
			if attrVal, ok := c[attr]; ok && attrVal != nil {
				if attrMap, ok := attrVal.(map[string]any); ok {
					c[attr] = scimArrayReplace(attrMap, valueMap)

					return nil
				}
			}
		}
	}
	c[attr] = value

	return nil
}

// asList is the Go port of PatchApplier::asList: the value as a list of
// objects, for a multi-valued attribute.
func (a *ScimPatchApplier) asList(value any, attr string) ([]any, error) {
	if list, ok := value.([]any); ok {
		out := make([]any, 0, len(list))
		for _, element := range list {
			if m, ok := element.(map[string]any); ok {
				out = append(out, m)
			} else {
				return nil, ScimInvalidValue("Every value of \"" + attr + "\" must be an object.")
			}
		}

		return out, nil
	}
	if m, ok := value.(map[string]any); ok {
		return []any{m}, nil
	}

	return nil, ScimInvalidValue("\"" + attr + "\" takes an object or a list of objects.")
}

// splitUrn is the Go port of PatchApplier::splitUrn: the schema URN (as listed,
// empty for a core URN) and the rest of the path.
func (a *ScimPatchApplier) splitUrn(path string) (string, string) {
	for _, urn := range a.schemaUrns {
		if strings.EqualFold(path, urn) {
			if a.isCore(urn) {
				return "", ""
			}

			return urn, ""
		}
		prefix := urn + ":"
		if len(path) >= len(prefix) && strings.EqualFold(path[:len(prefix)], prefix) {
			if a.isCore(urn) {
				return "", path[len(prefix):]
			}

			return urn, path[len(prefix):]
		}
	}

	return "", path
}

// isCore is the Go port of PatchApplier::isCore.
func (a *ScimPatchApplier) isCore(urn string) bool {
	return strings.Contains(urn, ":schemas:core:")
}

// isExtensionUrn is the Go port of PatchApplier::isExtensionUrn: the URN when
// the key names a non-core schema, and whether it does.
func (a *ScimPatchApplier) isExtensionUrn(key string) (string, bool) {
	for _, urn := range a.schemaUrns {
		if !a.isCore(urn) && strings.EqualFold(urn, key) {
			return urn, true
		}
	}

	return "", false
}

// parseAttributePath is the Go port of PatchApplier::parseAttributePath: the
// attribute, the value-path filter and the sub-attribute of a path. The sub is
// the empty string when there is none (a valid sub-attribute name is never
// empty).
func (a *ScimPatchApplier) parseAttributePath(rest string) (string, *ScimFilterNode, string, error) {
	open := strings.IndexByte(rest, '[')
	if open < 0 {
		parts := strings.Split(rest, ".")
		if len(parts) > 2 || !scimName(parts[0]) || (len(parts) > 1 && !scimName(parts[1])) {
			return "", nil, "", ScimInvalidPath("The path \"" + scimTruncate(rest, 80) + "\" is not valid.")
		}
		sub := ""
		if len(parts) > 1 {
			sub = parts[1]
		}

		return parts[0], nil, sub, nil
	}

	attr := rest[:open]
	if !scimName(attr) {
		return "", nil, "", ScimInvalidPath("The path is not valid.")
	}
	inString := false
	closeIdx := -1
	for i := open + 1; i < len(rest); i++ {
		ch := rest[i]
		if inString {
			if ch == '\\' {
				i++
			} else if ch == '"' {
				inString = false
			}
		} else if ch == '"' {
			inString = true
		} else if ch == ']' {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return "", nil, "", ScimInvalidPath("The value path is not closed.")
	}
	filter, err := ScimParseFilter(rest[open+1 : closeIdx])
	if err != nil {
		return "", nil, "", err
	}
	tail := rest[closeIdx+1:]
	sub := ""
	if tail != "" {
		if tail[0] != '.' || !scimName(tail[1:]) {
			return "", nil, "", ScimInvalidPath("The path continues after the value path in a way that is not valid.")
		}
		sub = tail[1:]
	}

	return attr, filter, sub, nil
}

// scimName is the Go port of PatchApplier::name: whether the string is a valid
// SCIM attribute name.
func scimName(s string) bool {
	return scimNamePattern.MatchString(s)
}

// canonical is the Go port of PatchApplier::canonical: the container's or the
// known list's spelling of an attribute name, matching case-insensitively.
func (a *ScimPatchApplier) canonical(name string, container map[string]any) string {
	for key := range container {
		if strings.EqualFold(key, name) {
			return key
		}
	}
	for _, known := range a.known {
		if strings.EqualFold(known, name) {
			return known
		}
	}

	return name
}

// isMultiValued is the PHP `in_array(strtolower($attr), $this->multiValued)`.
func (a *ScimPatchApplier) isMultiValued(attr string) bool {
	lower := strings.ToLower(attr)
	for _, mv := range a.multiValued {
		if strings.ToLower(mv) == lower {
			return true
		}
	}

	return false
}

// matches is the Go port of PatchApplier::matches: whether a value-path filter
// matches one element of a multi-valued attribute.
func (a *ScimPatchApplier) matches(node *ScimFilterNode, element map[string]any) (bool, error) {
	switch node.Kind {
	case "and":
		left, err := a.matches(node.L, element)
		if err != nil {
			return false, err
		}
		right, err := a.matches(node.R, element)
		if err != nil {
			return false, err
		}

		return left && right, nil
	case "or":
		left, err := a.matches(node.L, element)
		if err != nil {
			return false, err
		}
		if left {
			return true, nil
		}

		return a.matches(node.R, element)
	case "not":
		inner, err := a.matches(node.N, element)
		if err != nil {
			return false, err
		}

		return !inner, nil
	case "pr":
		v := scimElementValue(element, node.Attr)
		if v == nil {
			return false, nil
		}
		if s, ok := v.(string); ok && s == "" {
			return false, nil
		}

		return true, nil
	case "cmp":
		return a.compare(scimElementValue(element, node.Attr), node.Op, node.Value), nil
	default:
		return false, ScimInvalidPath("Nested value paths are not supported.")
	}
}

// compare is the Go port of PatchApplier::compare: a value-path comparison.
func (a *ScimPatchApplier) compare(actual any, op string, expected any) bool {
	if scimIsScalarBool(actual) || scimIsScalarBool(expected) {
		var av any
		if s, ok := actual.(string); ok {
			av = strings.ToLower(s) == "true"
		} else {
			av = actual
		}
		if op == "ne" {
			return av != expected
		}

		return av == expected
	}
	if actual == nil {
		return op == "ne" && expected != nil
	}

	actualStr, actualIsStr := actual.(string)
	expectedStr, expectedIsStr := expected.(string)
	if actualIsStr && expectedIsStr {
		// SCIM value paths compare strings case-insensitively.
		aLower := strings.ToLower(actualStr)
		eLower := strings.ToLower(expectedStr)
		switch op {
		case "eq":
			return aLower == eLower
		case "ne":
			return aLower != eLower
		case "co":
			return strings.Contains(aLower, eLower)
		case "sw":
			return strings.HasPrefix(aLower, eLower)
		case "ew":
			return strings.HasSuffix(aLower, eLower)
		case "gt":
			return aLower > eLower
		case "ge":
			return aLower >= eLower
		case "lt":
			return aLower < eLower
		case "le":
			return aLower <= eLower
		default:
			return false
		}
	}

	// Mixed types: the PHP loose comparison.
	switch op {
	case "eq":
		return scimLooseEqual(actual, expected)
	case "ne":
		return !scimLooseEqual(actual, expected)
	case "co", "sw", "ew":
		return false
	default:
		result, comparable := scimLooseCompare(actual, expected)
		if !comparable {
			return false
		}
		switch op {
		case "gt":
			return result > 0
		case "ge":
			return result >= 0
		case "lt":
			return result < 0
		case "le":
			return result <= 0
		default:
			return false
		}
	}
}

// scimElementValue is the Go port of PatchApplier::element: the element's value
// for an attribute, matching the key case-insensitively, nil when absent.
func scimElementValue(element map[string]any, attr string) any {
	for key, value := range element {
		if strings.EqualFold(key, attr) {
			return value
		}
	}

	return nil
}

// scimElementValueKey is the lower-cased string form of an element's `value`
// (or of the element itself when it is a scalar), the key the Entra ID member
// removal and the add-deduplication compare.
func scimElementValueKey(element any) string {
	if m, ok := element.(map[string]any); ok {
		return strings.ToLower(scimScalarText(m["value"]))
	}

	return strings.ToLower(scimScalarText(element))
}

// scimLooseEqual mimics the PHP `==` for the value types SCIM carries.
func scimLooseEqual(a, b any) bool {
	result, comparable := scimLooseCompare(a, b)

	return comparable && result == 0
}

// scimLooseCompare mimics the PHP spaceship operator for the value types SCIM
// carries: numbers compare numerically, strings as strings, and a number with a
// numeric string compares numerically. The second result is false when the
// values are not comparable.
func scimLooseCompare(a, b any) (int, bool) {
	af, aok := scimNumericValue(a)
	bf, bok := scimNumericValue(b)
	if aok && bok {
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

// scimNumericValue converts a number or a numeric string to a float.
func scimNumericValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return f, true
		}
	}

	return 0, false
}

func scimIsScalarBool(v any) bool {
	_, ok := v.(bool)

	return ok
}

func scimIsScalar(v any) bool {
	switch v.(type) {
	case string, bool, float64, int, int64:
		return true
	}

	return false
}

func scimScalarString(v any) (string, bool) {
	if scimIsScalar(v) {
		return scimScalarText(v), true
	}

	return "", false
}

func scimIsArrayLike(v any) bool {
	switch v.(type) {
	case []any, map[string]any:
		return true
	}

	return false
}

// scimArrayValues returns the values of a list or a map, the PHP array_values.
func scimArrayValues(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case map[string]any:
		out := make([]any, 0, len(t))
		for _, value := range t {
			out = append(out, value)
		}

		return out
	}

	return nil
}

// scimAttrList returns the current list of a multi-valued attribute, the PHP
// `array_values((array) ($c[$attr] ?? []))`.
func scimAttrList(c map[string]any, attr string) []any {
	v, ok := c[attr]
	if !ok || v == nil {
		return []any{}
	}
	if list, ok := v.([]any); ok {
		return list
	}
	// The mappers build the typed list shapes (the PHP arrays carry no
	// type); the applier reads them like the untyped ones.
	if list, ok := v.([]map[string]any); ok {
		out := make([]any, 0, len(list))
		for _, element := range list {
			out = append(out, element)
		}

		return out
	}
	if m, ok := v.(map[string]any); ok {
		out := make([]any, 0, len(m))
		for _, value := range m {
			out = append(out, value)
		}

		return out
	}

	return []any{v}
}

// scimArrayReplace is the PHP array_replace: the replacement's values win.
func scimArrayReplace(existing, replacement map[string]any) map[string]any {
	out := make(map[string]any, len(existing)+len(replacement))
	for key, value := range existing {
		out[key] = value
	}
	for key, value := range replacement {
		out[key] = value
	}

	return out
}

func scimIsReadOnly(key string) bool {
	lower := strings.ToLower(key)
	for _, readOnly := range scimPatchReadOnly {
		if lower == readOnly {
			return true
		}
	}

	return false
}

func scimContainsInt(list []int, value int) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}

	return false
}

func scimStringPtr(s string) *string { return &s }

// scimDeepCopyMap deep-copies a SCIM document, so the applier's mutations do
// not reach the caller's map, the PHP array value semantics.
func scimDeepCopyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for key, value := range m {
		out[key] = scimDeepCopyValue(value)
	}

	return out
}

func scimDeepCopyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for key, value := range t {
			out[key] = scimDeepCopyValue(value)
		}

		return out
	case []any:
		out := make([]any, len(t))
		for i, value := range t {
			out[i] = scimDeepCopyValue(value)
		}

		return out
	case []map[string]any:
		// The mappers build the typed list shapes; the copy keeps the
		// shape and copies every element, so the applier's mutations do
		// not reach the caller's map.
		out := make([]map[string]any, len(t))
		for i, value := range t {
			copied := make(map[string]any, len(value))
			for key, element := range value {
				copied[key] = scimDeepCopyValue(element)
			}
			out[i] = copied
		}

		return out
	default:
		return v
	}
}