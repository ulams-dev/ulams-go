package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"

	"app/auth"
)

// This file ports Ulams\Identity\Services\Scim\UserMapper
// (api/packages/identity/src/Services/Scim/UserMapper.php): the mapping
// between a SCIM User document (RFC 7643 4.1, enterprise extension 4.3) and
// the local user. Unsupported attributes are ignored on input and never
// returned. Every string is length-capped and stripped of control characters.
// The PHP class carries static methods; the Go port carries package-level
// functions named after them.

// ScimEnterpriseAttributes are the enterprise attributes kept for
// round-tripping (and mirrored into a model field of the same purpose when
// the academy has one): the PHP UserMapper::ENTERPRISE_ATTRIBUTES constant.
var ScimEnterpriseAttributes = []string{"employeeNumber", "department", "organization", "division", "costCenter"}

// ScimUserFieldMap maps a SCIM attribute to the model field it mirrors: the
// PHP UserMapper::FIELD_MAP constant. The UserProvisioner's enterprise-
// attribute mirroring (task 101409) reads it through contracts.ModelFields.
var ScimUserFieldMap = map[string]string{
	"employeeNumber": "employee_id",
	"department":     "department",
	"organization":   "organization",
	"division":       "division",
	"costCenter":     "cost_center",
	"title":          "job_title",
}

// ScimMaxMembers is the PHP GroupMapper::MAX_MEMBERS constant: the most
// members one request may name; larger groups are sent in several PATCH
// requests.
const ScimMaxMembers = 10000

// ScimMemberRef is one [id, name] pair the PHP mappers and the presenter pass
// around: the id and the display name of a group (in a user's groups) or of a
// user (in a group's members).
type ScimMemberRef struct {
	ID   int64
	Name string
}

// UserParse is the Go counterpart of the UserMapper::parse return array: the
// values a SCIM User document carries, ready for the provisioner to write.
type UserParse struct {
	UserName     string
	ExternalID   *string
	Given        string
	Family       string
	DisplayName  *string
	Title        *string
	Email        string
	Active       *bool
	Enterprise   map[string]*string
	Manager      *string
	ManagerGiven bool
	Provided     []string
}

// ScimParseUser is the Go port of UserMapper::parse: the values a SCIM User
// document carries. doc is the decoded request body; requireSchema answers
// the PHP $requireSchema flag, which demands the document list the User
// schema URN. The errors are the ScimError the PHP throws.
func ScimParseUser(doc map[string]any, requireSchema bool) (*UserParse, error) {
	if requireSchema && !scimListsSchema(doc["schemas"], ScimUserSchema) {
		return nil, ScimInvalidSyntax("schemas must list " + ScimUserSchema + ".")
	}

	userName, err := ScimString(doc["userName"], "userName", 255, true)
	if err != nil {
		return nil, err
	}
	if userName == nil {
		return nil, ScimInvalidValue("userName is required.")
	}

	name, err := scimObject(doc["name"], "name")
	if err != nil {
		return nil, err
	}

	givenName, err := ScimString(name["givenName"], "name.givenName", 120, false)
	if err != nil {
		return nil, err
	}
	familyName, err := ScimString(name["familyName"], "name.familyName", 120, false)
	if err != nil {
		return nil, err
	}
	given, family := "", ""
	if givenName != nil {
		given = *givenName
	}
	if familyName != nil {
		family = *familyName
	}

	displayName, err := ScimString(doc["displayName"], "displayName", 255, false)
	if err != nil {
		return nil, err
	}

	if given == "" && family == "" {
		formatted, err := ScimString(name["formatted"], "name.formatted", 240, false)
		if err != nil {
			return nil, err
		}
		source := displayName
		if formatted != nil {
			source = formatted
		}
		if source != nil && *source != "" {
			given, family = scimSplitName(*source)
		}
	}

	email, err := scimEmail(doc["emails"], *userName)
	if err != nil {
		return nil, err
	}

	var active *bool
	if value, ok := doc["active"]; ok && value != nil {
		flag, err := ScimBoolean(value, "active")
		if err != nil {
			return nil, err
		}
		active = &flag
	}

	extension, err := scimObject(doc[ScimEnterpriseUserSchema], "The enterprise extension")
	if err != nil {
		return nil, err
	}

	enterprise := make(map[string]*string, len(ScimEnterpriseAttributes))
	for _, attribute := range ScimEnterpriseAttributes {
		value, err := ScimString(extension[attribute], attribute, 255, false)
		if err != nil {
			return nil, err
		}
		enterprise[attribute] = value
	}

	managerGiven := false
	if _, ok := extension["manager"]; ok {
		managerGiven = true
	}
	var manager *string
	if managerGiven && extension["manager"] != nil {
		manager, err = scimParseManager(extension["manager"])
		if err != nil {
			return nil, err
		}
	}

	if given == "" {
		given = scimBefore(email, "@")
	}

	externalID, err := ScimString(doc["externalId"], "externalId", 255, false)
	if err != nil {
		return nil, err
	}
	title, err := ScimString(doc["title"], "title", 255, false)
	if err != nil {
		return nil, err
	}

	provided := make([]string, 0, len(doc))
	for key := range doc {
		provided = append(provided, key)
	}
	// The PHP array_keys keeps the document's key order; the Go map has none,
	// so the keys are sorted for a deterministic list. The provisioner reads
	// the list as a set, so the order carries no meaning. See
	// port/packages/identity/deviations.md.
	slices.Sort(provided)

	return &UserParse{
		UserName:     *userName,
		ExternalID:   externalID,
		Given:        given,
		Family:       family,
		DisplayName:  displayName,
		Title:        title,
		Email:        email,
		Active:       active,
		Enterprise:   enterprise,
		Manager:      manager,
		ManagerGiven: managerGiven,
		Provided:     provided,
	}, nil
}

// UserToScim is the Go port of UserMapper::toScim: the SCIM representation
// of a user, with the groups and the manager the provider knows about. The
// meta carries the weak ETag version over what the client can see. groups
// are the user's groups at this provider; manager is the manager user when
// the provider knows one (nil otherwise).
func UserToScim(user *auth.User, ext *ExternalId, base string, groups []ScimMemberRef, manager *auth.User) map[string]any {
	meta := map[string]any{}
	if ext.Meta != nil {
		meta = ext.Meta.V
	}

	// The enterprise attributes the external id row mirrors, without the
	// null and empty entries (the PHP array_filter).
	enterprise := map[string]any{}
	if raw, ok := meta["enterprise"].(map[string]any); ok {
		for key, value := range raw {
			if value == nil {
				continue
			}
			if text, ok := value.(string); ok && text == "" {
				continue
			}
			enterprise[key] = value
		}
	}

	// The manager the provider knows about, as the enterprise manager
	// attribute.
	if managerValue := meta["manager"]; managerValue != nil && managerValue != "" {
		value := scimStringify(managerValue)
		entry := map[string]any{
			"value": value,
			"$ref":  base + "/Users/" + value,
		}
		if manager != nil {
			entry["displayName"] = strings.TrimSpace(manager.FirstName + " " + manager.LastName)
		}
		enterprise["manager"] = entry
	}

	// The last modification: the later of the user's and the external id
	// row's updated_at (the PHP greaterThan comparison).
	last := user.UpdatedAt
	if ext.UpdatedAt.After(last) {
		last = ext.UpdatedAt
	}

	fullName := strings.TrimSpace(user.FirstName + " " + user.LastName)
	displayName := fullName
	if value, ok := meta["displayName"].(string); ok && value != "" {
		displayName = value
	}

	schemas := []string{ScimUserSchema}
	if len(enterprise) > 0 {
		schemas = append(schemas, ScimEnterpriseUserSchema)
	}

	// The PHP array_filter drops the null and empty entries; the map is
	// built without them.
	resource := map[string]any{
		"schemas": schemas,
		"id":      strconv.FormatInt(user.ID, 10),
		"name": map[string]any{
			"formatted":  fullName,
			"givenName":  user.FirstName,
			"familyName": user.LastName,
		},
		"displayName": displayName,
		"active":      user.IsActive,
	}
	if ext.UserName != nil && *ext.UserName != "" {
		resource["userName"] = *ext.UserName
	}
	if ext.ExternalID != nil && *ext.ExternalID != "" {
		resource["externalId"] = *ext.ExternalID
	}
	if value, ok := meta["title"]; ok && value != nil && value != "" {
		resource["title"] = value
	}
	if user.Email != nil {
		resource["emails"] = []map[string]any{
			{"value": *user.Email, "type": "work", "primary": true},
		}
	}
	if len(groups) > 0 {
		list := make([]map[string]any, 0, len(groups))
		for _, group := range groups {
			id := strconv.FormatInt(group.ID, 10)
			list = append(list, map[string]any{
				"value":   id,
				"$ref":    base + "/Groups/" + id,
				"display": group.Name,
			})
		}
		resource["groups"] = list
	}
	if len(enterprise) > 0 {
		resource[ScimEnterpriseUserSchema] = enterprise
	}

	resourceMeta := map[string]any{
		"resourceType": "User",
		"created":      scimTime(user.CreatedAt),
		"lastModified": scimTime(last),
		"location":     base + "/Users/" + strconv.FormatInt(user.ID, 10),
	}
	resource["meta"] = resourceMeta
	resourceMeta["version"] = ScimVersion(resource)

	return resource
}

// ScimVersion is the Go port of UserMapper::version: a weak ETag over what
// the client can see — the same representation always has the same version.
// The hash runs over the resource without its meta.version, with the keys
// sorted (the PHP sorted() plus json_encode).
func ScimVersion(resource map[string]any) string {
	sorted, ok := ScimSorted(resource).(map[string]any)
	if !ok {
		sorted = resource
	}
	if meta, ok := sorted["meta"].(map[string]any); ok {
		delete(meta, "version")
	}

	encoded, err := json.Marshal(sorted)
	if err != nil {
		return `W/""`
	}
	digest := sha256.Sum256(encoded)

	return `W/"` + hex.EncodeToString(digest[:])[:24] + `"`
}

// ScimSorted is the Go port of UserMapper::sorted: the value with every
// object's keys sorted and every list's entries sorted in turn, so the same
// representation always encodes to the same bytes. Go's json.Marshal sorts
// map keys already, so this makes the sorting explicit and copies the value.
func ScimSorted(value any) any {
	return scimSortedValue(reflect.ValueOf(value)).Interface()
}

// scimSortedValue rebuilds value with its maps and slices copied and their
// entries sorted recursively. Interface values (the any inside a decoded
// JSON document) are unwrapped and sorted in turn.
func scimSortedValue(value reflect.Value) reflect.Value {
	switch value.Kind() {
	case reflect.Interface:
		if value.IsNil() {
			return value
		}

		return scimSortedValue(value.Elem())
	case reflect.Map:
		out := reflect.MakeMapWithSize(value.Type(), value.Len())
		iterator := value.MapRange()
		for iterator.Next() {
			out.SetMapIndex(iterator.Key(), scimSortedValue(iterator.Value()))
		}

		return out
	case reflect.Slice:
		if value.IsNil() {
			return value
		}
		out := reflect.MakeSlice(value.Type(), value.Len(), value.Len())
		for i := range value.Len() {
			out.Index(i).Set(scimSortedValue(value.Index(i)))
		}

		return out
	default:
		return value
	}
}

// ScimString is the Go port of UserMapper::string: the value as a string,
// stripped of control characters and trimmed, length-capped. A nil value
// answers nil; an empty one answers nil unless required; a non-string or an
// over-long one answers the ScimError the PHP throws.
func ScimString(value any, attribute string, max int, required bool) (*string, error) {
	if value == nil {
		return nil, nil
	}
	text, ok := value.(string)
	if !ok {
		return nil, ScimInvalidValue(attribute + " must be a string.")
	}

	// The PHP preg_replace('/[\x00-\x1f\x7f]/u', '', $value) strips the
	// control characters, then trim() strips the surrounding whitespace.
	var stripped strings.Builder
	stripped.Grow(len(text))
	for _, r := range text {
		if r < 0x20 || r == 0x7f {
			continue
		}
		stripped.WriteRune(r)
	}
	text = strings.Trim(stripped.String(), " \t\n\r\x00\x0b")

	if text == "" {
		if required {
			return nil, ScimInvalidValue(attribute + " must not be empty.")
		}

		return nil, nil
	}
	if utf8.RuneCountInString(text) > max {
		return nil, ScimInvalidValue(attribute + " is longer than " + strconv.Itoa(max) + " characters.")
	}

	return &text, nil
}

// ScimBoolean is the Go port of UserMapper::boolean: `true`/`false`, and the
// strings "True"/"False" that Entra ID sends.
func ScimBoolean(value any, attribute string) (bool, error) {
	if flag, ok := value.(bool); ok {
		return flag, nil
	}
	if text, ok := value.(string); ok {
		switch strings.ToLower(text) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
	}

	return false, ScimInvalidValue(attribute + " must be true or false.")
}

// scimParseManager is the Go port of the UserMapper::parse manager branch:
// the manager is either an object with a value or a bare id string. The id
// must be a local id of this provider.
func scimParseManager(value any) (*string, error) {
	var raw any
	attribute := "manager"
	if object, ok := value.(map[string]any); ok {
		raw = object["value"]
		attribute = "manager.value"
	} else {
		raw = value
	}

	manager, err := ScimString(raw, attribute, 64, false)
	if err != nil {
		return nil, err
	}
	if manager != nil && !scimIDPattern.MatchString(*manager) {
		return nil, ScimInvalidValue("manager.value must be the id of a user of this provider.")
	}

	return manager, nil
}

// scimEmail is the Go port of the private UserMapper::email: the e-mail
// address of the document — the primary entry's value when one is marked,
// the first entry's value otherwise, and the userName when there is no
// usable entry. The address is lower-cased, length-capped and validated.
func scimEmail(emails any, userName string) (string, error) {
	var candidate *string
	fromUserName := false

	if emails != nil {
		// The request body decodes to the untyped list shape; the mappers
		// build the typed one (the PHP arrays carry no type). Both are
		// lists.
		var list []any
		switch typed := emails.(type) {
		case []any:
			list = typed
		case []map[string]any:
			list = make([]any, 0, len(typed))
			for _, entry := range typed {
				list = append(list, entry)
			}
		default:
			return "", ScimInvalidValue("emails must be a list.")
		}
		var first *string
		for _, entry := range list {
			object, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			value, ok := object["value"].(string)
			if !ok || value == "" {
				continue
			}
			if first == nil {
				found := value
				first = &found
			}
			primary := false
			switch flag := object["primary"].(type) {
			case bool:
				primary = flag
			case string:
				primary = strings.ToLower(flag) == "true"
			}
			if primary {
				marked := value
				candidate = &marked

				break
			}
		}
		if candidate == nil {
			candidate = first
		}
	}

	if candidate == nil {
		candidate = &userName
		fromUserName = true
	}

	email := strings.ToLower(strings.Trim(*candidate, " \t\n\r\x00\x0b"))
	if len(email) > 120 || !scimValidEmail(email) {
		if fromUserName && emails == nil {
			return "", ScimInvalidValue("Without emails the userName must be an e-mail address.")
		}

		return "", ScimInvalidValue("The e-mail address is not valid or longer than 120 characters.")
	}

	return email, nil
}

// scimValidEmail answers whether the address passes the e-mail check, the
// PHP filter_var($email, FILTER_VALIDATE_EMAIL). The framework's rule.Email
// carries the validator the rest of the API uses. See
// port/packages/identity/deviations.md.
func scimValidEmail(email string) bool {
	return rule.Email.Validate(context.Background(), validation.Field{Value: email}) == nil
}

// scimListsSchema answers whether a schemas entry lists the given schema URN:
// the PHP in_array check over the scalar entries stringified. Only a string
// entry can ever equal the URN, so the other scalars carry no match.
func scimListsSchema(value any, schema string) bool {
	list, ok := value.([]any)
	if !ok {
		return false
	}
	for _, entry := range list {
		if text, ok := entry.(string); ok && text == schema {
			return true
		}
	}

	return false
}

// scimObject answers value as an object: an absent value (nil) or an empty
// list answers an empty object (the PHP `$doc[...] ?? []` plus the array_is_list
// guard), a list or a scalar answers the invalidValue the PHP throws.
func scimObject(value any, attribute string) (map[string]any, error) {
	switch typed := value.(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return typed, nil
	case []any:
		if len(typed) == 0 {
			return map[string]any{}, nil
		}
	}

	return nil, ScimInvalidValue(attribute + " must be an object.")
}

// scimSplitName is the Go port of the Str::before/Str::after name split: the
// given name is what precedes the first space, the family name what follows
// it trimmed; a name without a space is all given name.
func scimSplitName(formatted string) (given, family string) {
	if at := strings.Index(formatted, " "); at >= 0 {
		return formatted[:at], strings.TrimSpace(formatted[at+1:])
	}

	return formatted, ""
}

// scimBefore is the Go port of Laravel's Str::before: what precedes the
// first occurrence of the separator, or the whole string when it holds none.
func scimBefore(subject, separator string) string {
	if at := strings.Index(subject, separator); at >= 0 {
		return subject[:at]
	}

	return subject
}

// scimTime formats a timestamp the way the PHP `?->utc()->format('Y-m-d\TH:i:s.v\Z')`
// does: UTC with milliseconds and a Z suffix, or nil for a zero (null) time.
func scimTime(at time.Time) any {
	if at.IsZero() {
		return nil
	}

	return at.UTC().Format("2006-01-02T15:04:05.000Z")
}

// scimStringify is the Go port of the PHP (string) cast for the values a
// decoded JSON document carries.
func scimStringify(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case bool:
		if typed {
			return "1"
		}

		return ""
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}

		return strconv.FormatFloat(typed, 'g', -1, 64)
	case json.Number:
		return typed.String()
	default:
		return ""
	}
}

// scimInt is the Go port of the PHP (int) cast: the leading digits of a
// string, the truncation of a float, the value of an integer; zero for
// anything else.
func scimInt(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case json.Number:
		if number, err := typed.Int64(); err == nil {
			return number
		}

		return 0
	case string:
		text := strings.TrimLeft(typed, " \t\n\r\x00\x0b")
		if text == "" {
			return 0
		}
		end := 0
		if text[0] == '+' || text[0] == '-' {
			end = 1
		}
		for end < len(text) && text[end] >= '0' && text[end] <= '9' {
			end++
		}
		if end == 0 || end == 1 && (text[0] == '+' || text[0] == '-') {
			return 0
		}
		if number, err := strconv.ParseInt(text[:end], 10, 64); err == nil {
			return number
		}

		return 0
	default:
		return 0
	}
}