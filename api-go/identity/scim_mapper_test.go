package identity_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/auth"
	"app/identity"
	"app/models"
)

// This file ports the SCIM mapper unit behaviour: the UserMapper and
// GroupMapper parse/toScim round-trips, the enterprise attribute map and the
// ScimError constructors' status and scimType. The feature tests
// (ScimUsersTest, ScimGroupsTest) land with task 101428.

// scimTestTime is a fixed timestamp the tests stamp the models with, so the
// meta timestamps are deterministic.
var scimTestTime = time.Date(2026, 12, 28, 12, 30, 45, 123000000, time.UTC)

// decodeDoc decodes a SCIM document the way the handlers do: into the
// map[string]any the mappers read.
func decodeDoc(t *testing.T, document string) map[string]any {
	t.Helper()

	var doc map[string]any
	if err := json.Unmarshal([]byte(document), &doc); err != nil {
		t.Fatalf("decoding the SCIM document: %v", err)
	}

	return doc
}

// TestScimErrorConstructors proves every static constructor carries the
// status, scimType and detail the PHP ScimError methods set, and that the
// error renders its detail and status.
func TestScimErrorConstructors(t *testing.T) {
	cases := []struct {
		err      *identity.ScimError
		status   int
		scimType string
		detail   string
	}{
		{identity.ScimInvalidFilter("bad filter"), 400, "invalidFilter", "bad filter"},
		{identity.ScimInvalidSyntax("bad syntax"), 400, "invalidSyntax", "bad syntax"},
		{identity.ScimInvalidPath("bad path"), 400, "invalidPath", "bad path"},
		{identity.ScimInvalidValue("bad value"), 400, "invalidValue", "bad value"},
		{identity.ScimNoTarget("no target"), 400, "noTarget", "no target"},
		{identity.ScimMutability("immutable"), 400, "mutability", "immutable"},
		{identity.ScimUniqueness("duplicate"), 409, "uniqueness", "duplicate"},
		{identity.ScimTooMany("too many"), 400, "tooMany", "too many"},
		{identity.ScimNotFound("User", "42"), 404, "", "User 42 not found."},
		{identity.ScimForbidden("nope"), 403, "", "nope"},
		{identity.ScimPreconditionFailed(), 412, "", "The resource changed since the version in If-Match; fetch it again."},
	}

	for _, c := range cases {
		if c.err.Status != c.status {
			t.Errorf("status = %d, want %d", c.err.Status, c.status)
		}
		if c.err.ScimType != c.scimType {
			t.Errorf("scimType = %q, want %q", c.err.ScimType, c.scimType)
		}
		if c.err.Detail != c.detail {
			t.Errorf("detail = %q, want %q", c.err.Detail, c.detail)
		}
		if c.err.Error() != c.detail {
			t.Errorf("Error() = %q, want %q", c.err.Error(), c.detail)
		}
		if c.err.StatusCode() != c.status {
			t.Errorf("StatusCode() = %d, want %d", c.err.StatusCode(), c.status)
		}
		if got := c.err.Header().Get("Content-Type"); got != identity.ScimContentType {
			t.Errorf("Content-Type = %q, want %q", got, identity.ScimContentType)
		}
	}
}

// TestScimErrorToArray proves the error document: the schemas URN, the status
// as a string, the detail, and the scimType left out when the error carries
// none.
func TestScimErrorToArray(t *testing.T) {
	withType := identity.ScimInvalidValue("bad").ToArray()
	if got := withType["status"]; got != "400" {
		t.Errorf("status = %v, want \"400\"", got)
	}
	if got := withType["scimType"]; got != "invalidValue" {
		t.Errorf("scimType = %v, want invalidValue", got)
	}
	if got := withType["detail"]; got != "bad" {
		t.Errorf("detail = %v, want bad", got)
	}
	schemas, ok := withType["schemas"].([]string)
	if !ok || len(schemas) != 1 || schemas[0] != identity.ScimErrorSchema {
		t.Errorf("schemas = %v, want [%s]", withType["schemas"], identity.ScimErrorSchema)
	}

	withoutType := identity.ScimNotFound("User", "1").ToArray()
	if _, present := withoutType["scimType"]; present {
		t.Errorf("scimType present, want it left out: %v", withoutType)
	}
	if got := withoutType["status"]; got != "404" {
		t.Errorf("status = %v, want \"404\"", got)
	}
}

// TestScimParseUser proves the UserMapper parse: a full document yields every
// field, the name splits from formatted when given and family are empty, the
// email comes from the primary entry, and the enterprise extension is read.
func TestScimParseUser(t *testing.T) {
	doc := decodeDoc(t, `{
		"schemas": ["urn:ietf:params:scim:schemas:core:2.0:User"],
		"userName": "ada@example.com",
		"externalId": "ext-7",
		"name": {"givenName": "Ada", "familyName": "Lovelace"},
		"displayName": "Ada L",
		"title": "Engineer",
		"emails": [{"value": "other@example.com"}, {"value": "ada@example.com", "primary": true}],
		"active": true,
		"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User": {
			"employeeNumber": "E-1",
			"department": "R&D"
		}
	}`)

	parsed, err := identity.ScimParseUser(doc, true)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	if parsed.UserName != "ada@example.com" {
		t.Errorf("userName = %q", parsed.UserName)
	}
	if parsed.ExternalID == nil || *parsed.ExternalID != "ext-7" {
		t.Errorf("externalId = %v", parsed.ExternalID)
	}
	if parsed.Given != "Ada" || parsed.Family != "Lovelace" {
		t.Errorf("name = %q %q", parsed.Given, parsed.Family)
	}
	if parsed.DisplayName == nil || *parsed.DisplayName != "Ada L" {
		t.Errorf("displayName = %v", parsed.DisplayName)
	}
	if parsed.Title == nil || *parsed.Title != "Engineer" {
		t.Errorf("title = %v", parsed.Title)
	}
	if parsed.Email != "ada@example.com" {
		t.Errorf("email = %q, want the primary entry", parsed.Email)
	}
	if parsed.Active == nil || !*parsed.Active {
		t.Errorf("active = %v", parsed.Active)
	}
	if parsed.Enterprise["employeeNumber"] == nil || *parsed.Enterprise["employeeNumber"] != "E-1" {
		t.Errorf("employeeNumber = %v", parsed.Enterprise["employeeNumber"])
	}
	if parsed.Enterprise["department"] == nil || *parsed.Enterprise["department"] != "R&D" {
		t.Errorf("department = %v", parsed.Enterprise["department"])
	}
	if parsed.ManagerGiven {
		t.Error("managerGiven = true, want false")
	}
	if len(parsed.Provided) == 0 {
		t.Error("provided is empty")
	}
}

// TestScimParseUserValidation proves the parse errors: the schema check, the
// required userName, the object checks, the email rules and the manager id.
func TestScimParseUserValidation(t *testing.T) {
	cases := []struct {
		name     string
		document string
		schema   bool
		message  string
	}{
		{
			"missing schemas",
			`{"userName": "ada@example.com"}`,
			true,
			"schemas must list urn:ietf:params:scim:schemas:core:2.0:User.",
		},
		{
			"missing userName",
			`{"schemas": ["urn:ietf:params:scim:schemas:core:2.0:User"]}`,
			false,
			"userName is required.",
		},
		{
			"name not an object",
			`{"userName": "ada@example.com", "name": "Ada"}`,
			false,
			"name must be an object.",
		},
		{
			"emails not a list",
			`{"userName": "ada@example.com", "emails": {"value": "ada@example.com"}}`,
			false,
			"emails must be a list.",
		},
		{
			"userName not an email",
			`{"userName": "not-an-email"}`,
			false,
			"Without emails the userName must be an e-mail address.",
		},
		{
			"invalid email",
			`{"userName": "ada@example.com", "emails": [{"value": "nope"}]}`,
			false,
			"The e-mail address is not valid or longer than 120 characters.",
		},
		{
			"active not boolean",
			`{"userName": "ada@example.com", "active": "yes"}`,
			false,
			"active must be true or false.",
		},
		{
			"enterprise not an object",
			`{"userName": "ada@example.com", "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User": "E-1"}`,
			false,
			"The enterprise extension must be an object.",
		},
		{
			"manager not an id",
			`{"userName": "ada@example.com", "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User": {"manager": "abc"}}`,
			false,
			"manager.value must be the id of a user of this provider.",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := identity.ScimParseUser(decodeDoc(t, c.document), c.schema)
			if err == nil {
				t.Fatalf("parse answered no error, want %q", c.message)
			}
			scimErr, ok := err.(*identity.ScimError)
			if !ok {
				t.Fatalf("error type = %T, want *identity.ScimError", err)
			}
			if scimErr.Detail != c.message {
				t.Errorf("detail = %q, want %q", scimErr.Detail, c.message)
			}
		})
	}
}

// TestScimParseUserNameSplit proves the name fallbacks: the given and family
// names come from the formatted name when they are empty, a formatted name
// without a space is all given name, and the given name falls back to the
// email's local part.
func TestScimParseUserNameSplit(t *testing.T) {
	parsed, err := identity.ScimParseUser(decodeDoc(t, `{
		"userName": "ada@example.com",
		"name": {"formatted": "Ada Lovelace"}
	}`), false)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Given != "Ada" || parsed.Family != "Lovelace" {
		t.Errorf("name = %q %q, want Ada Lovelace", parsed.Given, parsed.Family)
	}

	parsed, err = identity.ScimParseUser(decodeDoc(t, `{
		"userName": "ada@example.com",
		"name": {"formatted": "Ada"}
	}`), false)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Given != "Ada" || parsed.Family != "" {
		t.Errorf("name = %q %q, want Ada and an empty family", parsed.Given, parsed.Family)
	}

	parsed, err = identity.ScimParseUser(decodeDoc(t, `{
		"userName": "ada@example.com"
	}`), false)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Given != "ada" {
		t.Errorf("given = %q, want the email local part", parsed.Given)
	}
}

// TestScimParseUserManager proves the manager is read from the enterprise
// extension, both as an object with a value and as a bare id, and that a null
// manager still marks managerGiven.
func TestScimParseUserManager(t *testing.T) {
	parsed, err := identity.ScimParseUser(decodeDoc(t, `{
		"userName": "ada@example.com",
		"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User": {"manager": {"value": "42"}}
	}`), false)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !parsed.ManagerGiven || parsed.Manager == nil || *parsed.Manager != "42" {
		t.Errorf("manager = %v (given %v), want 42", parsed.Manager, parsed.ManagerGiven)
	}

	parsed, err = identity.ScimParseUser(decodeDoc(t, `{
		"userName": "ada@example.com",
		"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User": {"manager": "42"}
	}`), false)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Manager == nil || *parsed.Manager != "42" {
		t.Errorf("manager = %v, want 42", parsed.Manager)
	}

	parsed, err = identity.ScimParseUser(decodeDoc(t, `{
		"userName": "ada@example.com",
		"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User": {"manager": null}
	}`), false)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !parsed.ManagerGiven || parsed.Manager != nil {
		t.Errorf("manager = %v (given %v), want nil and given", parsed.Manager, parsed.ManagerGiven)
	}
}

// TestScimStringAndBoolean proves the UserMapper string and boolean helpers:
// the control-character strip, the trim, the length cap, the required flag
// and the Entra ID "True"/"False" strings.
func TestScimStringAndBoolean(t *testing.T) {
	value, err := identity.ScimString("  a\x01b  ", "field", 10, false)
	if err != nil || value == nil || *value != "ab" {
		t.Errorf("string = %v (err %v), want ab", value, err)
	}

	if _, err := identity.ScimString(123, "field", 10, false); err == nil ||
		err.(*identity.ScimError).Detail != "field must be a string." {
		t.Errorf("non-string error = %v", err)
	}
	if _, err := identity.ScimString("", "field", 10, true); err == nil ||
		err.(*identity.ScimError).Detail != "field must not be empty." {
		t.Errorf("empty required error = %v", err)
	}
	if _, err := identity.ScimString(strings.Repeat("x", 11), "field", 10, false); err == nil ||
		err.(*identity.ScimError).Detail != "field is longer than 10 characters." {
		t.Errorf("length error = %v", err)
	}
	if value, err := identity.ScimString(nil, "field", 10, false); err != nil || value != nil {
		t.Errorf("nil = %v (err %v)", value, err)
	}

	for _, c := range []struct {
		value any
		want  bool
	}{
		{true, true},
		{false, false},
		{"True", true},
		{"false", false},
		{"FALSE", false},
	} {
		got, err := identity.ScimBoolean(c.value, "field")
		if err != nil || got != c.want {
			t.Errorf("boolean(%v) = %v (err %v), want %v", c.value, got, err, c.want)
		}
	}
	if _, err := identity.ScimBoolean(1, "field"); err == nil ||
		err.(*identity.ScimError).Detail != "field must be true or false." {
		t.Errorf("boolean error = %v", err)
	}
}

// TestScimEnterpriseConstants proves the enterprise attribute list and the
// field map the provisioner mirrors through.
func TestScimEnterpriseConstants(t *testing.T) {
	want := []string{"employeeNumber", "department", "organization", "division", "costCenter"}
	if strings.Join(identity.ScimEnterpriseAttributes, ",") != strings.Join(want, ",") {
		t.Errorf("enterprise attributes = %v, want %v", identity.ScimEnterpriseAttributes, want)
	}

	fields := map[string]string{
		"employeeNumber": "employee_id",
		"department":     "department",
		"organization":   "organization",
		"division":       "division",
		"costCenter":     "cost_center",
		"title":          "job_title",
	}
	for attribute, field := range fields {
		if identity.ScimUserFieldMap[attribute] != field {
			t.Errorf("field map[%s] = %q, want %q", attribute, identity.ScimUserFieldMap[attribute], field)
		}
	}
	if identity.ScimMaxMembers != 10000 {
		t.Errorf("max members = %d, want 10000", identity.ScimMaxMembers)
	}
}

// scimTestUser builds the user the toScim tests render.
func scimTestUser() auth.User {
	email := "ada@example.com"

	return auth.User{User: models.User{
		ID:        7,
		FirstName: "Ada",
		LastName:  "Lovelace",
		Email:     &email,
		IsActive:  true,
		CreatedAt: scimTestTime,
		UpdatedAt: scimTestTime,
	}}
}

// scimTestExternal builds the external id row the toScim tests render, with
// the meta carrying the enterprise attributes, the display name, the title
// and the manager id.
func scimTestExternal() identity.ExternalId {
	userName := "ada@example.com"
	externalID := "ext-7"

	return identity.ExternalId{
		UserName:   &userName,
		ExternalID: &externalID,
		Source:     "scim",
		Meta: &db.JSON[map[string]any]{V: map[string]any{
			"enterprise":  map[string]any{"employeeNumber": "E-1"},
			"displayName": "Ada L",
			"title":       "Engineer",
			"manager":     "42",
		}},
		CreatedAt: scimTestTime,
		UpdatedAt: scimTestTime,
	}
}

// TestUserToScim proves the user representation: the schemas URNs, the id,
// the name, the meta display name and title, the email, the groups, the
// enterprise attributes with the manager, and the meta with its version.
func TestUserToScim(t *testing.T) {
	user := scimTestUser()
	ext := scimTestExternal()
	manager := auth.User{User: models.User{ID: 42, FirstName: "Grace", LastName: "Hopper"}}
	base := "https://academy.test/scim"

	resource := identity.UserToScim(&user, &ext, base,
		[]identity.ScimMemberRef{{ID: 3, Name: "Staff"}}, &manager)

	schemas, _ := resource["schemas"].([]string)
	if len(schemas) != 2 || schemas[0] != identity.ScimUserSchema || schemas[1] != identity.ScimEnterpriseUserSchema {
		t.Errorf("schemas = %v, want the User and Enterprise URNs", resource["schemas"])
	}
	if resource["id"] != "7" {
		t.Errorf("id = %v", resource["id"])
	}
	if resource["userName"] != "ada@example.com" {
		t.Errorf("userName = %v", resource["userName"])
	}
	if resource["externalId"] != "ext-7" {
		t.Errorf("externalId = %v", resource["externalId"])
	}
	name, _ := resource["name"].(map[string]any)
	if name["formatted"] != "Ada Lovelace" || name["givenName"] != "Ada" || name["familyName"] != "Lovelace" {
		t.Errorf("name = %v", resource["name"])
	}
	if resource["displayName"] != "Ada L" {
		t.Errorf("displayName = %v, want the meta value", resource["displayName"])
	}
	if resource["title"] != "Engineer" {
		t.Errorf("title = %v", resource["title"])
	}
	emails, _ := resource["emails"].([]map[string]any)
	if len(emails) != 1 || emails[0]["value"] != "ada@example.com" || emails[0]["type"] != "work" || emails[0]["primary"] != true {
		t.Errorf("emails = %v", resource["emails"])
	}
	if resource["active"] != true {
		t.Errorf("active = %v", resource["active"])
	}
	groups, _ := resource["groups"].([]map[string]any)
	if len(groups) != 1 || groups[0]["value"] != "3" || groups[0]["$ref"] != base+"/Groups/3" || groups[0]["display"] != "Staff" {
		t.Errorf("groups = %v", resource["groups"])
	}
	enterprise, _ := resource[identity.ScimEnterpriseUserSchema].(map[string]any)
	if enterprise["employeeNumber"] != "E-1" {
		t.Errorf("enterprise = %v", resource[identity.ScimEnterpriseUserSchema])
	}
	managerEntry, _ := enterprise["manager"].(map[string]any)
	if managerEntry["value"] != "42" || managerEntry["$ref"] != base+"/Users/42" || managerEntry["displayName"] != "Grace Hopper" {
		t.Errorf("manager = %v", enterprise["manager"])
	}
	meta, _ := resource["meta"].(map[string]any)
	if meta["resourceType"] != "User" || meta["location"] != base+"/Users/7" {
		t.Errorf("meta = %v", resource["meta"])
	}
	if meta["created"] != "2026-12-28T12:30:45.123Z" || meta["lastModified"] != "2026-12-28T12:30:45.123Z" {
		t.Errorf("meta timestamps = %v / %v", meta["created"], meta["lastModified"])
	}
	version, _ := meta["version"].(string)
	if !strings.HasPrefix(version, `W/"`) || !strings.HasSuffix(version, `"`) || len(version) != len(`W/"`)+24+1 {
		t.Errorf("version = %q, want a weak ETag of 24 hex characters", version)
	}
}

// TestUserToScimRoundTrip proves the parse/toScim round-trip: a SCIM document
// parsed into the provisioner's values renders back into a SCIM
// representation carrying the same userName, name, email, display name and
// enterprise attributes.
func TestUserToScimRoundTrip(t *testing.T) {
	doc := decodeDoc(t, `{
		"schemas": ["urn:ietf:params:scim:schemas:core:2.0:User"],
		"userName": "ada@example.com",
		"externalId": "ext-7",
		"name": {"givenName": "Ada", "familyName": "Lovelace"},
		"displayName": "Ada L",
		"emails": [{"value": "ada@example.com", "primary": true}],
		"active": true,
		"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User": {"employeeNumber": "E-1"}
	}`)

	parsed, err := identity.ScimParseUser(doc, true)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	// The provisioner writes the parsed values into the user and the
	// external id row's meta; the round-trip renders them back.
	user := auth.User{User: models.User{
		ID:        7,
		FirstName: parsed.Given,
		LastName:  parsed.Family,
		Email:     &parsed.Email,
		IsActive:  parsed.Active == nil || *parsed.Active,
		CreatedAt: scimTestTime,
		UpdatedAt: scimTestTime,
	}}
	enterprise := map[string]any{}
	for attribute, value := range parsed.Enterprise {
		if value != nil {
			enterprise[attribute] = *value
		}
	}
	meta := map[string]any{"enterprise": enterprise}
	if parsed.DisplayName != nil {
		meta["displayName"] = *parsed.DisplayName
	}
	ext := identity.ExternalId{
		UserName:   &parsed.UserName,
		ExternalID: parsed.ExternalID,
		Source:     "scim",
		Meta:       &db.JSON[map[string]any]{V: meta},
		CreatedAt:  scimTestTime,
		UpdatedAt:  scimTestTime,
	}

	resource := identity.UserToScim(&user, &ext, "https://academy.test/scim", nil, nil)

	if resource["userName"] != parsed.UserName {
		t.Errorf("userName = %v, want %q", resource["userName"], parsed.UserName)
	}
	name, _ := resource["name"].(map[string]any)
	if name["givenName"] != parsed.Given || name["familyName"] != parsed.Family {
		t.Errorf("name = %v", resource["name"])
	}
	emails, _ := resource["emails"].([]map[string]any)
	if len(emails) != 1 || emails[0]["value"] != parsed.Email {
		t.Errorf("emails = %v", resource["emails"])
	}
	if resource["displayName"] != "Ada L" {
		t.Errorf("displayName = %v, want the parsed display name", resource["displayName"])
	}
	enterpriseOut, _ := resource[identity.ScimEnterpriseUserSchema].(map[string]any)
	if enterpriseOut["employeeNumber"] != "E-1" {
		t.Errorf("enterprise = %v", resource[identity.ScimEnterpriseUserSchema])
	}
	schemas, _ := resource["schemas"].([]string)
	if len(schemas) != 2 {
		t.Errorf("schemas = %v, want the User and Enterprise URNs", resource["schemas"])
	}
}

// TestScimVersion proves the version is a weak ETag that is stable for the
// same representation and changes when the representation changes.
func TestScimVersion(t *testing.T) {
	resource := map[string]any{
		"schemas": []string{identity.ScimUserSchema},
		"id":      "7",
		"meta":    map[string]any{"resourceType": "User"},
	}

	first := identity.ScimVersion(resource)
	second := identity.ScimVersion(resource)
	if first != second {
		t.Errorf("version = %q then %q, want stable", first, second)
	}

	// The version does not depend on the key order the map happens to have.
	reordered := map[string]any{
		"meta":    map[string]any{"resourceType": "User"},
		"id":      "7",
		"schemas": []string{identity.ScimUserSchema},
	}
	if identity.ScimVersion(reordered) != first {
		t.Errorf("version differs for the same representation")
	}

	changed := map[string]any{
		"schemas": []string{identity.ScimUserSchema},
		"id":      "8",
		"meta":    map[string]any{"resourceType": "User"},
	}
	if identity.ScimVersion(changed) == first {
		t.Errorf("version unchanged for a different representation")
	}
}

// TestScimParseGroup proves the GroupMapper parse: the required displayName,
// the members list with its deduplication and type check, and the schema
// check.
func TestScimParseGroup(t *testing.T) {
	parsed, err := identity.ScimParseGroup(decodeDoc(t, `{
		"schemas": ["urn:ietf:params:scim:schemas:core:2.0:Group"],
		"displayName": "Staff",
		"externalId": "ext-3",
		"members": [
			{"value": "7", "type": "User"},
			{"value": "7"},
			{"value": "8", "type": "user"}
		]
	}`), true)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.DisplayName != "Staff" {
		t.Errorf("displayName = %q", parsed.DisplayName)
	}
	if parsed.ExternalID == nil || *parsed.ExternalID != "ext-3" {
		t.Errorf("externalId = %v", parsed.ExternalID)
	}
	if strings.Join(parsed.Members, ",") != "7,8" {
		t.Errorf("members = %v, want the deduplicated 7,8", parsed.Members)
	}

	// An absent members key answers nil, an empty list answers an empty list.
	parsed, err = identity.ScimParseGroup(decodeDoc(t, `{"displayName": "Staff"}`), false)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Members != nil {
		t.Errorf("members = %v, want nil", parsed.Members)
	}
	parsed, err = identity.ScimParseGroup(decodeDoc(t, `{"displayName": "Staff", "members": []}`), false)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Members == nil || len(parsed.Members) != 0 {
		t.Errorf("members = %v, want an empty list", parsed.Members)
	}

	cases := []struct {
		name     string
		document string
		schema   bool
		message  string
	}{
		{
			"missing schemas",
			`{"displayName": "Staff"}`,
			true,
			"schemas must list urn:ietf:params:scim:schemas:core:2.0:Group.",
		},
		{
			"missing displayName",
			`{}`,
			false,
			"displayName is required.",
		},
		{
			"members not a list",
			`{"displayName": "Staff", "members": {"value": "7"}}`,
			false,
			"members must be a list.",
		},
		{
			"member without value",
			`{"displayName": "Staff", "members": [{"type": "User"}]}`,
			false,
			"Every member needs a value: the id of a user of this identity provider.",
		},
		{
			"member value not an id",
			`{"displayName": "Staff", "members": [{"value": "abc"}]}`,
			false,
			"Every member needs a value: the id of a user of this identity provider.",
		},
		{
			"member a group",
			`{"displayName": "Staff", "members": [{"value": "7", "type": "Group"}]}`,
			false,
			"Only users can be members; nested groups are not supported.",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := identity.ScimParseGroup(decodeDoc(t, c.document), c.schema)
			if err == nil {
				t.Fatalf("parse answered no error, want %q", c.message)
			}
			scimErr, ok := err.(*identity.ScimError)
			if !ok {
				t.Fatalf("error type = %T, want *identity.ScimError", err)
			}
			if scimErr.Detail != c.message {
				t.Errorf("detail = %q, want %q", scimErr.Detail, c.message)
			}
		})
	}

	// More members than the cap answers tooMany.
	members := make([]string, 0, identity.ScimMaxMembers+1)
	members = append(members, `{"displayName": "Staff", "members": [`)
	for i := 0; i <= identity.ScimMaxMembers; i++ {
		if i > 0 {
			members = append(members, ",")
		}
		members = append(members, `{"value": "`+strings.Repeat("1", 1)+`"}`)
	}
	members = append(members, `]}`)
	_, err = identity.ScimParseGroup(decodeDoc(t, strings.Join(members, "")), false)
	if err == nil {
		t.Fatal("parse answered no error, want tooMany")
	}
	if scimErr, ok := err.(*identity.ScimError); !ok || scimErr.Detail != "At most 10000 members per request." {
		t.Errorf("error = %v, want tooMany", err)
	}
}

// TestGroupToScim proves the group representation: the schemas URN, the id,
// the displayName, the members with their value, $ref, type and display, and
// the meta with its version.
func TestGroupToScim(t *testing.T) {
	group := auth.Group{ID: 3, Name: "Staff", CreatedAt: scimTestTime, UpdatedAt: scimTestTime}
	externalID := "ext-3"
	ext := identity.ExternalId{ExternalID: &externalID, Source: "scim", CreatedAt: scimTestTime, UpdatedAt: scimTestTime}
	base := "https://academy.test/scim"

	resource := identity.GroupToScim(&group, &ext, base,
		[]identity.ScimMemberRef{{ID: 7, Name: "Ada Lovelace"}})

	schemas, _ := resource["schemas"].([]string)
	if len(schemas) != 1 || schemas[0] != identity.ScimGroupSchema {
		t.Errorf("schemas = %v", resource["schemas"])
	}
	if resource["id"] != "3" || resource["displayName"] != "Staff" || resource["externalId"] != "ext-3" {
		t.Errorf("resource = %v", resource)
	}
	members, _ := resource["members"].([]map[string]any)
	if len(members) != 1 ||
		members[0]["value"] != "7" ||
		members[0]["$ref"] != base+"/Users/7" ||
		members[0]["type"] != "User" ||
		members[0]["display"] != "Ada Lovelace" {
		t.Errorf("members = %v", resource["members"])
	}
	meta, _ := resource["meta"].(map[string]any)
	if meta["resourceType"] != "Group" || meta["location"] != base+"/Groups/3" {
		t.Errorf("meta = %v", resource["meta"])
	}
	if version, _ := meta["version"].(string); !strings.HasPrefix(version, `W/"`) {
		t.Errorf("version = %q", meta["version"])
	}
}

// TestScimDiscoveryDocuments proves the discovery documents: the
// ServiceProviderConfig carries the filter cap and the documentation URI only
// when set, the ResourceTypes list the two resource types, and the Schemas
// list the three schemas with their attributes.
func TestScimDiscoveryDocuments(t *testing.T) {
	base := "https://academy.test/scim"

	config := identity.ScimServiceProviderConfig(base, "")
	if docs, present := config["documentationUri"]; present {
		t.Errorf("documentationUri = %v, want it left out", docs)
	}
	filter, _ := config["filter"].(map[string]any)
	if filter["maxResults"] != identity.ScimMaxCount {
		t.Errorf("filter.maxResults = %v, want %d", filter["maxResults"], identity.ScimMaxCount)
	}
	if patch, _ := config["patch"].(map[string]any); patch["supported"] != true {
		t.Errorf("patch = %v", config["patch"])
	}

	config = identity.ScimServiceProviderConfig(base, "https://docs.test")
	if config["documentationUri"] != "https://docs.test" {
		t.Errorf("documentationUri = %v", config["documentationUri"])
	}

	types := identity.ScimResourceTypes(base)
	if len(types) != 2 || types[0]["id"] != "User" || types[1]["id"] != "Group" {
		t.Errorf("resource types = %v", types)
	}
	if types[0]["schema"] != identity.ScimUserSchema {
		t.Errorf("User resource type schema = %v", types[0]["schema"])
	}

	schemas := identity.ScimSchemas(base)
	if len(schemas) != 3 {
		t.Fatalf("schemas = %d, want 3", len(schemas))
	}
	if schemas[0]["id"] != identity.ScimUserSchema || schemas[1]["id"] != identity.ScimEnterpriseUserSchema || schemas[2]["id"] != identity.ScimGroupSchema {
		t.Errorf("schema ids = %v %v %v", schemas[0]["id"], schemas[1]["id"], schemas[2]["id"])
	}
	attributes, _ := schemas[0]["attributes"].([]map[string]any)
	var userName map[string]any
	for _, attribute := range attributes {
		if attribute["name"] == "userName" {
			userName = attribute
		}
	}
	if userName == nil || userName["required"] != true || userName["uniqueness"] != "server" {
		t.Errorf("userName attribute = %v", userName)
	}
}