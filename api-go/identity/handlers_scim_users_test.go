package identity_test

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schema"
	"go.laravel.com/webtest"

	"app/auth"
	"app/core"
	"app/identity"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the main behaviour of the PHP ScimUsersTest
// (api/packages/identity/tests/Feature/ScimUsersTest.php) for the seven
// endpoints of tasks 101417 and 101418: the create (the default role, the
// e-mail fallback, the Entra "False" string, the uniqueness conflicts), the
// list with filtering and pagination, the single user with the conditional-
// get, the POST search, the full replace (PUT), the RFC 7644 PATCH (the
// Entra quirks, the pathless replace, the removals, the failing operation)
// and the destroy (the deactivation revokes the tokens, the anonymise
// behaviour, the administrators' protection). The full 1:1 port of
// ScimUsersTest happens in task 101428; this file covers these routes' main
// behaviour plus the two-tenant isolation proof the house style requires.

// --- helpers -----------------------------------------------------------------

// scimUsersRequest builds a request to the SCIM Users path on the given host,
// carrying token as the bearer token and body as the JSON request body when
// they are not empty, plus the extra headers (the If-None-Match of the
// conditional-get).
func scimUsersRequest(method, path, host, token string, body any, headers map[string]string) *http.Request {
	request := apiRequest(method, "/api/scim/v2"+path, host, token, body)
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	return request
}

// scimUserBody builds the PHP RunsScim::userBody document: the User schema,
// the userName, an externalId derived from it, the Ada Lovelace name, the
// primary work e-mail and active true. The extra entries replace the top-level
// keys the PHP array_replace_recursive merges.
func scimUserBody(userName string, extra map[string]any) map[string]any {
	body := map[string]any{
		"schemas":    []string{identity.ScimUserSchema},
		"userName":   userName,
		"externalId": "ext-" + userName,
		"name":       map[string]any{"givenName": "Ada", "familyName": "Lovelace"},
		"emails":     []any{map[string]any{"value": userName, "type": "work", "primary": true}},
		"active":     true,
	}
	for key, value := range extra {
		body[key] = value
	}

	return body
}

// createScimUser creates a user through POST /Users and answers the created
// document, asserting the 201.
func createScimUser(t *testing.T, client *laraveltest.Client, host, token, userName string, extra map[string]any) map[string]any {
	t.Helper()

	res := client.Do(scimUsersRequest(http.MethodPost, "/Users", host, token, scimUserBody(userName, extra), nil))
	res.AssertStatus(http.StatusCreated)

	return res.JSON[map[string]any]()
}

// scimUserHasRole answers whether the user of the tenant holds the role.
func scimUserHasRole(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, role string) bool {
	t.Helper()

	var has bool
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user, err := identity.FindUser(ctx, userID)
		if err != nil {
			return err
		}

		has, err = permissions.HasRole(ctx, &user.User, role)

		return err
	}); err != nil {
		t.Fatalf("reading the user's roles: %v", err)
	}

	return has
}

// scimUserRow answers the user row of the tenant.
func scimUserRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) (email *string, firstName, lastName string, isActive bool, verified bool, password string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user, err := identity.FindUser(ctx, userID)
		if err != nil {
			return err
		}

		email = user.Email
		firstName = user.FirstName
		lastName = user.LastName
		isActive = user.IsActive
		verified = user.EmailVerifiedAt != nil
		password = user.Password

		return nil
	}); err != nil {
		t.Fatalf("reading the user row: %v", err)
	}

	return
}

// scimExternalRow answers the external id row of the tenant for the local id.
func scimExternalRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, localID int64) identity.ExternalId {
	t.Helper()

	var row identity.ExternalId
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		found, err := model.Query[identity.ExternalId]().WhereEq("local_id", localID).First(ctx)
		if err != nil {
			return err
		}
		row = found

		return nil
	}); err != nil {
		t.Fatalf("reading the external id row: %v", err)
	}

	return row
}

// scimExternalCount answers the number of external id rows of the tenant.
func scimExternalCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[identity.ExternalId]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the external id rows: %v", err)
	}

	return count
}

// scimResourceUserNames answers the userName column of a ListResponse's
// Resources.
func scimResourceUserNames(doc map[string]any) []string {
	resources, _ := doc["Resources"].([]any)
	names := make([]string, 0, len(resources))
	for _, resource := range resources {
		if object, ok := resource.(map[string]any); ok {
			names = append(names, scimString(object["userName"]))
		}
	}

	return names
}

// scimString is the test-side (string) cast.
func scimString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	default:
		return ""
	}
}

// --- create ------------------------------------------------------------------

// TestScimUsersCreateAUser ports testCreateAUser: the create answers the 201
// with the Location and ETag headers and the full SCIM representation, and
// writes the user row, the external id row and the default role.
func TestScimUsersCreateAUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := client.Do(scimUsersRequest(http.MethodPost, "/Users", tenancytest.HostA, issued.Secret, scimUserBody("ada@example.com", map[string]any{
		"title":       "Nurse",
		"displayName": "Ada L.",
		identity.ScimEnterpriseUserSchema: map[string]any{
			"employeeNumber": "E-7",
			"department":     "ICU",
			"costCenter":     "4130",
		},
	}), nil))
	created.AssertStatus(http.StatusCreated)
	assertScimContentType(t, created)

	doc := created.JSON[map[string]any]()
	id := scimString(doc["id"])

	// The Location and the ETag headers (the PHP resource() for a created
	// model).
	if location := created.Header.Get("Location"); location != "http://a.test/api/scim/v2/Users/"+id {
		t.Errorf("the Location header = %q, want the created user's URL", location)
	}
	meta, _ := doc["meta"].(map[string]any)
	version := scimString(meta["version"])
	if etag := created.Header.Get("ETag"); etag != version {
		t.Errorf("the ETag header = %q, want the resource's meta.version %q", etag, version)
	}
	if !regexp.MustCompile(`^W/"[0-9a-f]{24}"$`).MatchString(version) {
		t.Errorf("the meta.version = %q, want the weak ETag form", version)
	}

	// The representation (the PHP assertions on the JSON).
	schemas, _ := doc["schemas"].([]any)
	if len(schemas) != 2 || scimString(schemas[0]) != identity.ScimUserSchema || scimString(schemas[1]) != identity.ScimEnterpriseUserSchema {
		t.Errorf("the schemas = %v, want the User and the enterprise URNs", schemas)
	}
	if got := scimString(doc["userName"]); got != "ada@example.com" {
		t.Errorf("the userName = %q", got)
	}
	if got := scimString(doc["externalId"]); got != "ext-ada@example.com" {
		t.Errorf("the externalId = %q", got)
	}
	if got := scimString(doc["displayName"]); got != "Ada L." {
		t.Errorf("the displayName = %q", got)
	}
	if got := scimString(doc["title"]); got != "Nurse" {
		t.Errorf("the title = %q", got)
	}
	if active, _ := doc["active"].(bool); !active {
		t.Error("the active = false, want true")
	}
	name, _ := doc["name"].(map[string]any)
	if scimString(name["formatted"]) != "Ada Lovelace" || scimString(name["givenName"]) != "Ada" || scimString(name["familyName"]) != "Lovelace" {
		t.Errorf("the name = %v", name)
	}
	emails, _ := doc["emails"].([]any)
	if len(emails) != 1 {
		t.Fatalf("the emails = %v, want one entry", emails)
	}
	email, _ := emails[0].(map[string]any)
	if scimString(email["value"]) != "ada@example.com" || scimString(email["type"]) != "work" {
		t.Errorf("the email entry = %v", email)
	}
	enterprise, _ := doc[identity.ScimEnterpriseUserSchema].(map[string]any)
	if scimString(enterprise["employeeNumber"]) != "E-7" || scimString(enterprise["department"]) != "ICU" || scimString(enterprise["costCenter"]) != "4130" {
		t.Errorf("the enterprise extension = %v", enterprise)
	}
	if resourceType := scimString(meta["resourceType"]); resourceType != "User" {
		t.Errorf("the meta.resourceType = %q, want User", resourceType)
	}

	// The user row and the external id row.
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}
	rowEmail, firstName, lastName, isActive, verified, password := scimUserRow(t, client, a, userID)
	if rowEmail == nil || *rowEmail != "ada@example.com" || firstName != "Ada" || lastName != "Lovelace" {
		t.Errorf("the user row = %v/%q/%q, want ada@example.com/Ada/Lovelace", rowEmail, firstName, lastName)
	}
	if !isActive {
		t.Error("the user row is not active")
	}
	if !verified {
		t.Error("the user row has no verified e-mail")
	}
	if password != "" {
		t.Error("the user row carries a password, want none")
	}
	if !scimUserHasRole(t, client, a, userID, string(core.UserRoleStudent)) {
		t.Error("the created user does not hold the student role")
	}

	ext := scimExternalRow(t, client, a, userID)
	if ext.Source != "scim" || ext.UserNameKey == nil || *ext.UserNameKey != "ada@example.com" || ext.ExternalID == nil || *ext.ExternalID != "ext-ada@example.com" {
		t.Errorf("the external id row = %+v, want the scim row with the user name key and the external id", ext)
	}
}

// TestScimUsersDefaultRoleIsUsedButNeverAdmin ports
// testTheProvidersDefaultRoleIsUsedButNeverAdmin: the provider's default role
// grants tutor, and an admin default role never grants admin.
func TestScimUsersDefaultRoleIsUsedButNeverAdmin(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	tutorProvider := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.DefaultRole = "tutor"
	})
	tutorToken := issueScimToken(t, client, a, tutorProvider)

	created := createScimUser(t, client, tenancytest.HostA, tutorToken.Secret, "t@example.com", nil)
	userID, err := strconv.ParseInt(scimString(created["id"]), 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id: %v", err)
	}
	if !scimUserHasRole(t, client, a, userID, string(core.UserRoleTutor)) {
		t.Error("the created user does not hold the tutor role")
	}

	adminProvider := createProvider(t, client, a, func(p *identity.IdentityProvider) {
		p.DefaultRole = "admin"
	})
	adminToken := issueScimToken(t, client, a, adminProvider)

	created = createScimUser(t, client, tenancytest.HostA, adminToken.Secret, "u@example.com", nil)
	userID, err = strconv.ParseInt(scimString(created["id"]), 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id: %v", err)
	}
	if scimUserHasRole(t, client, a, userID, string(core.UserRoleAdmin)) {
		t.Error("the created user holds the admin role, want it never granted from a provider")
	}
	if !scimUserHasRole(t, client, a, userID, string(core.UserRoleStudent)) {
		t.Error("the created user does not hold the student role")
	}
}

// TestScimUsersEmailDefaultsToTheUserName ports
// testTheEmailDefaultsToTheUserNameAndNamesFallBack: without e-mails the
// userName is the e-mail address, lower-cased, and the given name falls back
// to the part before the @.
func TestScimUsersEmailDefaultsToTheUserName(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	res := client.Do(scimUsersRequest(http.MethodPost, "/Users", tenancytest.HostA, issued.Secret, map[string]any{
		"schemas":  []string{identity.ScimUserSchema},
		"userName": "Grace.Hopper@Example.com",
	}, nil))
	res.AssertStatus(http.StatusCreated)

	doc := res.JSON[map[string]any]()
	if got := scimString(doc["userName"]); got != "Grace.Hopper@Example.com" {
		t.Errorf("the userName = %q, want it kept as sent", got)
	}
	emails, _ := doc["emails"].([]any)
	if len(emails) != 1 {
		t.Fatalf("the emails = %v, want one entry", emails)
	}
	email, _ := emails[0].(map[string]any)
	if got := scimString(email["value"]); got != "grace.hopper@example.com" {
		t.Errorf("the e-mail = %q, want the lower-cased userName", got)
	}
	name, _ := doc["name"].(map[string]any)
	if got := scimString(name["givenName"]); got != "grace.hopper" {
		t.Errorf("the givenName = %q, want the part before the @", got)
	}
}

// TestScimUsersActiveFalseAsEntraString ports
// testActiveFalseAsEntraStringCreatesAnInactiveUser: the Entra ID "False"
// string creates an inactive user.
func TestScimUsersActiveFalseAsEntraString(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "off@example.com", map[string]any{
		"active": "False",
	})
	if active, _ := created["active"].(bool); active {
		t.Error("the created user is active, want the Entra \"False\" to deactivate it")
	}

	userID, err := strconv.ParseInt(scimString(created["id"]), 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id: %v", err)
	}
	_, _, _, isActive, _, _ := scimUserRow(t, client, a, userID)
	if isActive {
		t.Error("the user row is active, want it inactive")
	}
}

// TestScimUsersUniquenessConflicts ports
// testDuplicateUserNameAndExternalIdAreUniquenessErrors: a userName of a live
// row (case-insensitive) and an externalId of a live row are 409 uniqueness
// errors, and no second external id row is written.
func TestScimUsersUniquenessConflicts(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)

	same := client.Do(scimUsersRequest(http.MethodPost, "/Users", tenancytest.HostA, issued.Secret, scimUserBody("ADA@example.com", map[string]any{
		"externalId": "other",
	}), nil))
	assertScimError(t, same, http.StatusConflict, "The userName is already in use.")
	if got := same.JSON[map[string]any]()["scimType"]; scimString(got) != "uniqueness" {
		t.Errorf("the scimType = %v, want uniqueness", got)
	}

	external := client.Do(scimUsersRequest(http.MethodPost, "/Users", tenancytest.HostA, issued.Secret, scimUserBody("bob@example.com", map[string]any{
		"externalId": "ext-ada@example.com",
	}), nil))
	assertScimError(t, external, http.StatusConflict, "The externalId is already in use.")
	if got := external.JSON[map[string]any]()["scimType"]; scimString(got) != "uniqueness" {
		t.Errorf("the scimType = %v, want uniqueness", got)
	}

	if count := scimExternalCount(t, client, a); count != 1 {
		t.Errorf("the external id rows = %d, want 1", count)
	}
}

// --- list --------------------------------------------------------------------

// TestScimUsersPaginationFollowsRfc7644 ports testPaginationFollowsRfc7644:
// the ListResponse envelope, the startIndex/count pagination, the count=0
// total-only page, the negative startIndex and the capped count.
func TestScimUsersPaginationFollowsRfc7644(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	for i := 1; i <= 5; i++ {
		createScimUser(t, client, tenancytest.HostA, issued.Secret, "u"+strconv.Itoa(i)+"@example.com", nil)
	}

	page := client.Do(scimUsersRequest(http.MethodGet, "/Users?startIndex=2&count=2", tenancytest.HostA, issued.Secret, nil, nil))
	page.AssertOK()
	pageDoc := page.JSON[map[string]any]()
	if total := pageDoc["totalResults"]; total != float64(5) {
		t.Errorf("the totalResults = %v, want 5", total)
	}
	if start := pageDoc["startIndex"]; start != float64(2) {
		t.Errorf("the startIndex = %v, want 2", start)
	}
	if perPage := pageDoc["itemsPerPage"]; perPage != float64(2) {
		t.Errorf("the itemsPerPage = %v, want 2", perPage)
	}
	if got := scimResourceUserNames(pageDoc); len(got) != 2 || got[0] != "u2@example.com" || got[1] != "u3@example.com" {
		t.Errorf("the page = %v, want u2 and u3", got)
	}

	last := client.Do(scimUsersRequest(http.MethodGet, "/Users?startIndex=5&count=10", tenancytest.HostA, issued.Secret, nil, nil))
	if got := scimResourceUserNames(last.JSON[map[string]any]()); len(got) != 1 || got[0] != "u5@example.com" {
		t.Errorf("the last page = %v, want u5", got)
	}

	empty := client.Do(scimUsersRequest(http.MethodGet, "/Users?startIndex=50", tenancytest.HostA, issued.Secret, nil, nil))
	if got := scimResourceUserNames(empty.JSON[map[string]any]()); len(got) != 0 {
		t.Errorf("the empty page = %v, want none", got)
	}

	zero := client.Do(scimUsersRequest(http.MethodGet, "/Users?count=0", tenancytest.HostA, issued.Secret, nil, nil))
	zeroDoc := zero.JSON[map[string]any]()
	if total := zeroDoc["totalResults"]; total != float64(5) {
		t.Errorf("the count=0 totalResults = %v, want 5", total)
	}
	if perPage := zeroDoc["itemsPerPage"]; perPage != float64(0) {
		t.Errorf("the count=0 itemsPerPage = %v, want 0", perPage)
	}
	if got := scimResourceUserNames(zeroDoc); len(got) != 0 {
		t.Errorf("the count=0 Resources = %v, want none", got)
	}

	negative := client.Do(scimUsersRequest(http.MethodGet, "/Users?startIndex=-3", tenancytest.HostA, issued.Secret, nil, nil))
	negativeDoc := negative.JSON[map[string]any]()
	if start := negativeDoc["startIndex"]; start != float64(1) {
		t.Errorf("the startIndex = %v, want 1", start)
	}
	if got := scimResourceUserNames(negativeDoc); len(got) != 5 {
		t.Errorf("the negative startIndex page = %d entries, want 5", len(got))
	}

	capped := client.Do(scimUsersRequest(http.MethodGet, "/Users?count=100000", tenancytest.HostA, issued.Secret, nil, nil))
	if got := scimResourceUserNames(capped.JSON[map[string]any]()); len(got) != 5 {
		t.Errorf("the capped count page = %d entries, want 5", len(got))
	}

	bad := client.Do(scimUsersRequest(http.MethodGet, "/Users?count=abc", tenancytest.HostA, issued.Secret, nil, nil))
	assertScimError(t, bad, http.StatusBadRequest, "count must be an integer.")
}

// TestScimUsersFilters ports testFilters: the filter compiler over the
// filterable attributes — case-insensitive strings, exact externalIds, booleans,
// sub-attribute filters, presence, negation and the id comparisons.
func TestScimUsersFilters(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	ada := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", map[string]any{
		"name":       map[string]any{"givenName": "Ada"},
		"externalId": "E1",
	})
	bob := createScimUser(t, client, tenancytest.HostA, issued.Secret, "bob@example.org", map[string]any{
		"name":       map[string]any{"givenName": "Bob", "familyName": "O'Malley"},
		"externalId": "E2",
		"active":     false,
	})
	createScimUser(t, client, tenancytest.HostA, issued.Secret, "cy@example.com", map[string]any{
		"name":       map[string]any{"givenName": "Cy"},
		"externalId": "E3",
	})

	names := func(filter string) []string {
		t.Helper()

		res := client.Do(scimUsersRequest(http.MethodGet, "/Users?filter="+url.QueryEscape(filter), tenancytest.HostA, issued.Secret, nil, nil))
		res.AssertOK()

		return scimResourceUserNames(res.JSON[map[string]any]())
	}

	assertNames := func(filter string, want ...string) {
		t.Helper()

		got := names(filter)
		if len(got) != len(want) {
			t.Errorf("filter %q = %v, want %v", filter, got, want)

			return
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("filter %q = %v, want %v", filter, got, want)

				return
			}
		}
	}

	assertNames(`userName eq "ADA@example.com"`, "ada@example.com")
	assertNames(`userName ne "ada@example.com" and userName ne "cy@example.com"`, "bob@example.org")
	assertNames(`emails.value ew "example.com"`, "ada@example.com", "cy@example.com")
	assertNames(`emails.value co "example.org"`, "bob@example.org")
	assertNames(`userName sw "ad"`, "ada@example.com")
	assertNames(`active eq false`, "bob@example.org")
	assertNames(`active eq true`, "ada@example.com", "cy@example.com")
	assertNames(`externalId eq "E1" or externalId eq "E2"`, "ada@example.com", "bob@example.org")
	assertNames(`externalId eq "e1"`)
	assertNames(`not (active eq false)`, "ada@example.com", "cy@example.com")
	assertNames(`(userName eq "ada@example.com" or userName eq "zed@example.com") and active eq true`, "ada@example.com")
	assertNames(`name.familyName co "o'mal"`, "bob@example.org")
	assertNames(`name.familyName pr and not (name.familyName eq "Lovelace")`, "bob@example.org")
	assertNames(`emails[type eq "work"]`, "ada@example.com", "bob@example.org", "cy@example.com")
	assertNames(`emails[type eq "work" and value sw "ada"]`, "ada@example.com")
	assertNames(`emails[type eq "home"]`)
	assertNames(`meta.lastModified gt "2000-01-01T00:00:00Z"`, "ada@example.com", "bob@example.org", "cy@example.com")
	assertNames(`meta.lastModified lt "2000-01-01T00:00:00Z"`)
	assertNames(`id eq "`+scimString(ada["id"])+`"`, "ada@example.com")
	assertNames(`id eq "not-a-number"`)
	assertNames(`id ne "not-a-number"`, "ada@example.com", "bob@example.org", "cy@example.com")
	assertNames(`id eq `+scimString(bob["id"]), "bob@example.org")
}

// TestScimUsersAttributesAndExcludedAttributes ports
// testAttributesAndExcludedAttributes: the projection keeps the named
// attributes (plus id and schemas) and drops the excluded ones, sub-attributes
// included.
func TestScimUsersAttributesAndExcludedAttributes(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", map[string]any{
		"title": "Nurse",
		identity.ScimEnterpriseUserSchema: map[string]any{
			"department": "ICU",
			"costCenter": "4",
		},
	})

	only := client.Do(scimUsersRequest(http.MethodGet, "/Users?attributes=userName,name.givenName,"+identity.ScimEnterpriseUserSchema+":department", tenancytest.HostA, issued.Secret, nil, nil))
	only.AssertOK()
	resources, _ := only.JSON[map[string]any]()["Resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("the projected page = %v, want one resource", resources)
	}
	resource, _ := resources[0].(map[string]any)
	keys := make([]string, 0, len(resource))
	for key := range resource {
		keys = append(keys, key)
	}
	if len(keys) != 5 {
		t.Errorf("the projected resource keys = %v, want schemas, id, userName, name and the enterprise URN", keys)
	}
	if projectedName, _ := resource["name"].(map[string]any); len(projectedName) != 1 || scimString(projectedName["givenName"]) != "Ada" {
		t.Errorf("the projected name = %v, want the givenName only", projectedName)
	}
	if projectedEnterprise, _ := resource[identity.ScimEnterpriseUserSchema].(map[string]any); len(projectedEnterprise) != 1 || scimString(projectedEnterprise["department"]) != "ICU" {
		t.Errorf("the projected enterprise = %v, want the department only", projectedEnterprise)
	}

	without := client.Do(scimUsersRequest(http.MethodGet, "/Users?excludedAttributes=emails,name.familyName,title", tenancytest.HostA, issued.Secret, nil, nil))
	without.AssertOK()
	resources, _ = without.JSON[map[string]any]()["Resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("the excluded page = %v, want one resource", resources)
	}
	resource, _ = resources[0].(map[string]any)
	if _, ok := resource["emails"]; ok {
		t.Error("the excluded resource still carries emails")
	}
	if _, ok := resource["title"]; ok {
		t.Error("the excluded resource still carries title")
	}
	projectedName, _ := resource["name"].(map[string]any)
	if _, ok := projectedName["familyName"]; ok {
		t.Error("the excluded resource still carries name.familyName")
	}
	if scimString(resource["userName"]) != "ada@example.com" {
		t.Error("the excluded resource lost its userName")
	}
}

// --- show and search ----------------------------------------------------------

// TestScimUsersShowAndConditionalGet ports testGetOneUserAndConditionalGet
// and the visibility half of testOnlyUsersTheProviderProvisionedAreVisible:
// the single user answers the created representation with its ETag, the
// If-None-Match conditional-get answers the 304, and an id the provider did
// not provision answers the 404.
func TestScimUsersShowAndConditionalGet(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)
	id := scimString(created["id"])

	show := client.Do(scimUsersRequest(http.MethodGet, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, nil))
	show.AssertOK()
	assertScimContentType(t, show)
	doc := show.JSON[map[string]any]()
	if scimString(doc["id"]) != id || scimString(doc["userName"]) != "ada@example.com" {
		t.Errorf("the shown user = %v, want the created one", doc)
	}
	meta, _ := doc["meta"].(map[string]any)
	version := scimString(meta["version"])
	if etag := show.Header.Get("ETag"); etag != version {
		t.Errorf("the ETag header = %q, want the resource's meta.version %q", etag, version)
	}

	// The conditional-get: the matching If-None-Match answers the 304 with the
	// ETag, a foreign tag answers the full document.
	notModified := client.Do(scimUsersRequest(http.MethodGet, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, map[string]string{
		"If-None-Match": version,
	}))
	notModified.AssertStatus(http.StatusNotModified)
	if etag := notModified.Header.Get("ETag"); etag != version {
		t.Errorf("the 304 ETag header = %q, want %q", etag, version)
	}

	foreign := client.Do(scimUsersRequest(http.MethodGet, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, map[string]string{
		"If-None-Match": `"other"`,
	}))
	foreign.AssertOK()

	// The ids the provider did not provision: a non-numeric id, the zero id
	// and an id longer than the pattern.
	for _, path := range []string{"/Users/abc", "/Users/0", "/Users/" + strings.Repeat("9", 25)} {
		nope := client.Do(scimUsersRequest(http.MethodGet, path, tenancytest.HostA, issued.Secret, nil, nil))
		assertScimError(t, nope, http.StatusNotFound, "User "+strings.TrimPrefix(path, "/Users/")+" not found.")
	}

	// The list carries only the provisioned user.
	list := client.Do(scimUsersRequest(http.MethodGet, "/Users", tenancytest.HostA, issued.Secret, nil, nil))
	list.AssertOK()
	listDoc := list.JSON[map[string]any]()
	if total := listDoc["totalResults"]; total != float64(1) {
		t.Errorf("the totalResults = %v, want 1", total)
	}
	if got := scimResourceUserNames(listDoc); len(got) != 1 || got[0] != "ada@example.com" {
		t.Errorf("the list = %v, want the provisioned user only", got)
	}
}

// TestScimUsersPostSearch ports testPostSearch: the POST search variant
// filters, paginates and projects like the GET list, and a body without the
// SearchRequest schema or with a bad filter answers the SCIM error.
func TestScimUsersPostSearch(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)
	createScimUser(t, client, tenancytest.HostA, issued.Secret, "bob@example.com", nil)

	res := client.Do(scimUsersRequest(http.MethodPost, "/Users/.search", tenancytest.HostA, issued.Secret, map[string]any{
		"schemas":    []string{identity.ScimSearchRequestSchema},
		"filter":     `userName eq "bob@example.com"`,
		"startIndex": 1,
		"count":      10,
		"attributes": []string{"userName"},
	}, nil))
	res.AssertOK()
	assertScimContentType(t, res)

	doc := res.JSON[map[string]any]()
	if total := doc["totalResults"]; total != float64(1) {
		t.Errorf("the totalResults = %v, want 1", total)
	}
	resources, _ := doc["Resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("the search Resources = %v, want one entry", resources)
	}
	resource, _ := resources[0].(map[string]any)
	keys := make([]string, 0, len(resource))
	for key := range resource {
		keys = append(keys, key)
	}
	if len(keys) != 3 {
		t.Errorf("the projected resource keys = %v, want schemas, id and userName", keys)
	}
	if scimString(resource["userName"]) != "bob@example.com" {
		t.Errorf("the projected userName = %q", scimString(resource["userName"]))
	}

	// A body without the SearchRequest schema.
	noSchema := client.Do(scimUsersRequest(http.MethodPost, "/Users/.search", tenancytest.HostA, issued.Secret, map[string]any{
		"filter": `userName eq "x"`,
	}, nil))
	assertScimError(t, noSchema, http.StatusBadRequest, "The request must list "+identity.ScimSearchRequestSchema+" in schemas.")

	// A bad filter.
	bad := client.Do(scimUsersRequest(http.MethodPost, "/Users/.search", tenancytest.HostA, issued.Secret, map[string]any{
		"schemas": []string{identity.ScimSearchRequestSchema},
		"filter":  "bad filter",
	}, nil))
	if got := bad.JSON[map[string]any]()["scimType"]; scimString(got) != "invalidFilter" {
		t.Errorf("the scimType = %v, want invalidFilter", got)
	}
}

// --- isolation ----------------------------------------------------------------

// TestScimUsersIsolatesTenants is the two-tenant isolation proof: a user
// provisioned in tenant a is invisible to tenant b, and a SCIM token of one
// provider reaches only the resources that provider provisioned — another
// provider's user in the same tenant answers the 404.
func TestScimUsersIsolatesTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)
	setupScimTenant(t, client, &b)

	providerA := createProvider(t, client, a, nil)
	issuedA := issueScimToken(t, client, a, providerA)
	providerB := createProvider(t, client, a, nil)
	issuedB := issueScimToken(t, client, a, providerB)

	createdA := createScimUser(t, client, tenancytest.HostA, issuedA.Secret, "ada@a.test", nil)
	createdB := createScimUser(t, client, tenancytest.HostA, issuedB.Secret, "bob@a.test", nil)

	// Tenant a's token of provider A sees only provider A's user.
	listA := client.Do(scimUsersRequest(http.MethodGet, "/Users", tenancytest.HostA, issuedA.Secret, nil, nil))
	listA.AssertOK()
	listDoc := listA.JSON[map[string]any]()
	if total := listDoc["totalResults"]; total != float64(1) {
		t.Errorf("tenant a's provider A list totalResults = %v, want 1", total)
	}
	if got := scimResourceUserNames(listDoc); len(got) != 1 || got[0] != "ada@a.test" {
		t.Errorf("tenant a's provider A list = %v, want ada@a.test only", got)
	}

	// Provider B's user answers the 404 under provider A's token.
	foreign := client.Do(scimUsersRequest(http.MethodGet, "/Users/"+scimString(createdB["id"]), tenancytest.HostA, issuedA.Secret, nil, nil))
	assertScimError(t, foreign, http.StatusNotFound, "User "+scimString(createdB["id"])+" not found.")

	// Tenant b sees none of it: its own provider provisions nothing yet.
	providerB2 := createProvider(t, client, b, nil)
	issuedB2 := issueScimTokenFor(t, client, b, tenancytest.HostB, providerB2)
	listB := client.Do(scimUsersRequest(http.MethodGet, "/Users", tenancytest.HostB, issuedB2.Secret, nil, nil))
	listB.AssertOK()
	listDoc = listB.JSON[map[string]any]()
	if total := listDoc["totalResults"]; total != float64(0) {
		t.Errorf("tenant b's list totalResults = %v, want 0", total)
	}

	// The user of tenant a answers the 404 on tenant b: the databases are
	// separate.
	absent := client.Do(scimUsersRequest(http.MethodGet, "/Users/"+scimString(createdA["id"]), tenancytest.HostB, issuedB2.Secret, nil, nil))
	assertScimError(t, absent, http.StatusNotFound, "User "+scimString(createdA["id"])+" not found.")
}

// --- replace, patch and destroy (task 101418) ---------------------------------

// scimPatchBody builds the PHP RunsScim::patchBody document: the PatchOp
// schema URN and the operations list.
func scimPatchBody(operations ...map[string]any) map[string]any {
	return map[string]any{
		"schemas":    []string{identity.ScimPatchOpSchema},
		"Operations": operations,
	}
}

// assertScimErrorType asserts the response is the SCIM error document with
// the given status and scimType.
func assertScimErrorType(t *testing.T, res *webtest.Response, status int, scimType string) {
	t.Helper()

	if contentType := res.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "application/scim+json") {
		t.Errorf("the response content type = %q, want the SCIM media type", contentType)
	}

	res.AssertStatus(status)
	res.AssertJSONPath("schemas.0", identity.ScimErrorSchema)
	res.AssertJSONPath("status", strconv.Itoa(status))
	if got := res.JSON[map[string]any]()["scimType"]; scimString(got) != scimType {
		t.Errorf("the scimType = %v, want %q", got, scimType)
	}
}

// scimAuditRow answers the first audit row of the tenant for the action.
func scimAuditRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, action string) identity.IdentityAudit {
	t.Helper()

	var row identity.IdentityAudit
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		found, err := model.Query[identity.IdentityAudit]().WhereEq("action", action).First(ctx)
		if err != nil {
			return err
		}
		row = found

		return nil
	}); err != nil {
		t.Fatalf("reading the %s audit row: %v", action, err)
	}

	return row
}

// scimAuditChanged answers the sorted changed list of an audit row's data.
func scimAuditChanged(row identity.IdentityAudit) []string {
	if row.Data == nil {
		return nil
	}

	raw, _ := row.Data.V["changed"].([]any)
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		if text, ok := entry.(string); ok {
			out = append(out, text)
		}
	}
	slices.Sort(out)

	return out
}

// issueScimProfileToken issues a plain passport token for the user in
// tenant's context — the login-token shape the profile endpoints'
// token-scopes area admits (the PHP signedInToken).
func issueScimProfileToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *auth.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, &user.User, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the profile token: %v", err)
	}

	return issued.Token
}

// countScimLiveTokens answers the number of the user's non-revoked passport
// tokens, the PHP Token::where('revoked', false)->count().
func countScimLiveTokens(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[passport.AccessToken]().
			WhereEq("user_id", userID).
			WhereEq("revoked", false).
			Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the live tokens: %v", err)
	}

	return count
}

// scimCategoriesDDL is the categories table the auth tests create: the
// categories table belongs to the categories package this port has not
// reached yet, and the auth user's interests relation queries it (the
// category_user pivot exists, the categories table does not).
const scimCategoriesDDL = `create table categories (
	id bigserial primary key,
	name varchar(255) not null default '',
	created_at timestamp null,
	updated_at timestamp null
)`

// ensureScimCategories creates the categories table in tenant's database when
// it does not carry it, the way the auth tests' ensureTable does: the
// /api/profile/me endpoint eager-loads the interests relation, which reads it.
func ensureScimCategories(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		has, err := schema.HasTable(ctx, "categories")
		if err != nil || has {
			return err
		}

		_, err = db.Exec(ctx, scimCategoriesDDL)

		return err
	}); err != nil {
		t.Fatalf("creating the categories table: %v", err)
	}
}

// TestScimUsersReplaceReplacesTheUser ports testPutReplacesTheUser: PUT
// replaces everything the document carries, clears what it omits (RFC 7644
// 3.5.1), moves the version, writes the user row and the audit entry.
func TestScimUsersReplaceReplacesTheUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", map[string]any{
		"title": "Nurse",
		identity.ScimEnterpriseUserSchema: map[string]any{"department": "ICU"},
	})
	id := scimString(created["id"])
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}
	createdMeta, _ := created["meta"].(map[string]any)

	body := scimUserBody("ada.king@example.com", map[string]any{
		"name":       map[string]any{"givenName": "Augusta", "familyName": "King"},
		"externalId": "new-ext",
	})
	body["id"] = id

	res := client.Do(scimUsersRequest(http.MethodPut, "/Users/"+id, tenancytest.HostA, issued.Secret, body, nil))
	res.AssertOK()
	assertScimContentType(t, res)
	doc := res.JSON[map[string]any]()

	if got := scimString(doc["userName"]); got != "ada.king@example.com" {
		t.Errorf("the userName = %q, want ada.king@example.com", got)
	}
	if got := scimString(doc["externalId"]); got != "new-ext" {
		t.Errorf("the externalId = %q, want new-ext", got)
	}
	name, _ := doc["name"].(map[string]any)
	if got := scimString(name["givenName"]); got != "Augusta" {
		t.Errorf("the givenName = %q, want Augusta", got)
	}
	emails, _ := doc["emails"].([]any)
	if len(emails) != 1 {
		t.Fatalf("the emails = %v, want one entry", emails)
	}
	email, _ := emails[0].(map[string]any)
	if got := scimString(email["value"]); got != "ada.king@example.com" {
		t.Errorf("the email value = %q, want ada.king@example.com", got)
	}

	// The omitted attributes are cleared (RFC 7644 3.5.1).
	if _, ok := doc["title"]; ok {
		t.Error("the replaced user still carries the title, want it cleared")
	}
	if _, ok := doc[identity.ScimEnterpriseUserSchema]; ok {
		t.Error("the replaced user still carries the enterprise extension, want it cleared")
	}

	meta, _ := doc["meta"].(map[string]any)
	if scimString(meta["version"]) == scimString(createdMeta["version"]) {
		t.Error("the meta.version did not move after the replace")
	}

	// The user row and the roles.
	rowEmail, firstName, lastName, _, _, _ := scimUserRow(t, client, a, userID)
	if rowEmail == nil || *rowEmail != "ada.king@example.com" || firstName != "Augusta" || lastName != "King" {
		t.Errorf("the user row = %v/%q/%q, want ada.king@example.com/Augusta/King", rowEmail, firstName, lastName)
	}
	if !scimUserHasRole(t, client, a, userID, string(core.UserRoleStudent)) {
		t.Error("the replaced user lost the student role")
	}

	// The audit entry carries the changed attributes (the PHP
	// assertEqualsCanonicalizing).
	audit := scimAuditRow(t, client, a, "scim.user_updated")
	want := []string{"emails", "enterprise", "externalId", "name.familyName", "name.givenName", "title", "userName"}
	if got := scimAuditChanged(audit); !slices.Equal(got, want) {
		t.Errorf("the audit changed list = %v, want %v", got, want)
	}
}

// TestScimUsersReplaceLeavesActiveOut ports
// testPutThatLeavesActiveOutKeepsTheCurrentState: a replace that leaves
// `active` out can never switch an account back on.
func TestScimUsersReplaceLeavesActiveOut(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", map[string]any{"active": false})
	id := scimString(created["id"])

	body := scimUserBody("ada@example.com", nil)
	delete(body, "active")

	res := client.Do(scimUsersRequest(http.MethodPut, "/Users/"+id, tenancytest.HostA, issued.Secret, body, nil))
	res.AssertOK()
	doc := res.JSON[map[string]any]()
	if active, _ := doc["active"].(bool); active {
		t.Error("the replaced user is active, want it kept inactive")
	}

	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}
	_, _, _, isActive, _, _ := scimUserRow(t, client, a, userID)
	if isActive {
		t.Error("the user row is active, want it kept inactive")
	}
}

// TestScimUsersReplaceIdAndNameConflicts ports
// testPutCannotChangeTheIdOrTakeAnotherUsersNames: the id cannot change
// (mutability), and another user's userName, e-mail and externalId are
// uniqueness conflicts that leave the user row untouched.
func TestScimUsersReplaceIdAndNameConflicts(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	aDoc := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)
	bDoc := createScimUser(t, client, tenancytest.HostA, issued.Secret, "bob@example.com", nil)
	aID := scimString(aDoc["id"])

	// The id cannot change.
	body := scimUserBody("ada@example.com", nil)
	body["id"] = "999999"
	res := client.Do(scimUsersRequest(http.MethodPut, "/Users/"+aID, tenancytest.HostA, issued.Secret, body, nil))
	assertScimErrorType(t, res, http.StatusBadRequest, "mutability")

	// Another user's userName.
	res = client.Do(scimUsersRequest(http.MethodPut, "/Users/"+aID, tenancytest.HostA, issued.Secret,
		scimUserBody("bob@example.com", map[string]any{"externalId": "x"}), nil))
	assertScimErrorType(t, res, http.StatusConflict, "uniqueness")

	// Another user's e-mail.
	res = client.Do(scimUsersRequest(http.MethodPut, "/Users/"+aID, tenancytest.HostA, issued.Secret,
		scimUserBody("ada@example.com", map[string]any{"emails": []any{map[string]any{"value": "bob@example.com"}}}), nil))
	res.AssertStatus(http.StatusConflict)

	// Another user's externalId.
	res = client.Do(scimUsersRequest(http.MethodPut, "/Users/"+aID, tenancytest.HostA, issued.Secret,
		scimUserBody("ada@example.com", map[string]any{"externalId": scimString(bDoc["externalId"])}), nil))
	res.AssertStatus(http.StatusConflict)

	// The user row is untouched.
	userID, err := strconv.ParseInt(aID, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", aID, err)
	}
	rowEmail, _, _, _, _, _ := scimUserRow(t, client, a, userID)
	if rowEmail == nil || *rowEmail != "ada@example.com" {
		t.Errorf("the user row's email = %v, want ada@example.com", rowEmail)
	}
}

// TestScimUsersIfMatchGuardsPutPatchDelete ports testIfMatchGuardsPutPatchAndDelete:
// a stale If-Match answers the 412 on all three, the matching version
// passes and moves on, and the wildcard passes.
func TestScimUsersIfMatchGuardsPutPatchDelete(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)
	id := scimString(created["id"])
	meta, _ := created["meta"].(map[string]any)
	version := scimString(meta["version"])

	stale := map[string]string{"If-Match": `W/"0000000000000000deadbeef"`}

	client.Do(scimUsersRequest(http.MethodPut, "/Users/"+id, tenancytest.HostA, issued.Secret, scimUserBody("ada@example.com", nil), stale)).
		AssertStatus(http.StatusPreconditionFailed)
	client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+id, tenancytest.HostA, issued.Secret,
		scimPatchBody(map[string]any{"op": "replace", "path": "title", "value": "x"}), stale)).
		AssertStatus(http.StatusPreconditionFailed)
	client.Do(scimUsersRequest(http.MethodDelete, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, stale)).
		AssertStatus(http.StatusPreconditionFailed)

	// Nothing happened.
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}
	_, _, _, isActive, _, _ := scimUserRow(t, client, a, userID)
	if !isActive {
		t.Error("the user is inactive after the refused requests, want it active")
	}

	// The matching version passes; the title changes.
	ok := client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+id, tenancytest.HostA, issued.Secret,
		scimPatchBody(map[string]any{"op": "replace", "path": "title", "value": "x"}), map[string]string{"If-Match": version}))
	ok.AssertOK()
	doc := ok.JSON[map[string]any]()
	if got := scimString(doc["title"]); got != "x" {
		t.Errorf("the title = %q, want x", got)
	}

	// The version moved on, so the old one is stale now.
	client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+id, tenancytest.HostA, issued.Secret,
		scimPatchBody(map[string]any{"op": "replace", "path": "title", "value": "y"}), map[string]string{"If-Match": version})).
		AssertStatus(http.StatusPreconditionFailed)

	// The wildcard passes.
	star := client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+id, tenancytest.HostA, issued.Secret,
		scimPatchBody(map[string]any{"op": "replace", "path": "title", "value": "z"}), map[string]string{"If-Match": "*"}))
	star.AssertOK()
}

// TestScimUsersPatchAsEntra ports testPatchAsEntraSendsIt: the Entra ID
// quirks — the mixed-case op, the "False" string for active, the value path
// into the e-mails, the enterprise extension path and the userName replace —
// all apply in one request.
func TestScimUsersPatchAsEntra(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", map[string]any{
		identity.ScimEnterpriseUserSchema: map[string]any{"department": "ICU"},
	})
	id := scimString(created["id"])

	res := client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+id, tenancytest.HostA, issued.Secret, scimPatchBody(
		map[string]any{"op": "Replace", "path": "active", "value": "False"},
		map[string]any{"op": "Replace", "path": "name.givenName", "value": "Augusta"},
		map[string]any{"op": "Replace", "path": `emails[type eq "work"].value`, "value": "augusta@example.com"},
		map[string]any{"op": "Add", "path": identity.ScimEnterpriseUserSchema + ":department", "value": "Surgery"},
		map[string]any{"op": "Replace", "path": "userName", "value": "augusta@example.com"},
	), nil))
	res.AssertOK()
	doc := res.JSON[map[string]any]()

	if active, _ := doc["active"].(bool); active {
		t.Error("the active = true, want the Entra 'False' string to deactivate")
	}
	name, _ := doc["name"].(map[string]any)
	if got := scimString(name["givenName"]); got != "Augusta" {
		t.Errorf("the givenName = %q, want Augusta", got)
	}
	emails, _ := doc["emails"].([]any)
	if len(emails) != 1 {
		t.Fatalf("the emails = %v, want one entry", emails)
	}
	email, _ := emails[0].(map[string]any)
	if got := scimString(email["value"]); got != "augusta@example.com" {
		t.Errorf("the email value = %q, want augusta@example.com", got)
	}
	if got := scimString(doc["userName"]); got != "augusta@example.com" {
		t.Errorf("the userName = %q, want augusta@example.com", got)
	}
	enterprise, _ := doc[identity.ScimEnterpriseUserSchema].(map[string]any)
	if got := scimString(enterprise["department"]); got != "Surgery" {
		t.Errorf("the enterprise department = %q, want Surgery", got)
	}

	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}
	_, _, _, isActive, _, _ := scimUserRow(t, client, a, userID)
	if isActive {
		t.Error("the user row is active, want it deactivated")
	}
}

// TestScimUsersPatchWithoutPathAndRemoves ports
// testPatchWithoutAPathReplacesTheObjectOfAttributes and
// testPatchRemovesAttributes: the pathless replace replaces the object of
// attributes, and the removals drop the attribute and the enterprise sub-
// attribute.
func TestScimUsersPatchWithoutPathAndRemoves(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	// The pathless replace.
	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)
	id := scimString(created["id"])

	res := client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+id, tenancytest.HostA, issued.Secret, scimPatchBody(
		map[string]any{"op": "replace", "value": map[string]any{"active": false, "title": "Retired"}},
	), nil))
	res.AssertOK()
	doc := res.JSON[map[string]any]()
	if active, _ := doc["active"].(bool); active {
		t.Error("the pathless replace did not deactivate")
	}
	if got := scimString(doc["title"]); got != "Retired" {
		t.Errorf("the title = %q, want Retired", got)
	}

	// The removals.
	other := createScimUser(t, client, tenancytest.HostA, issued.Secret, "bob@example.com", map[string]any{
		"title": "Nurse",
		identity.ScimEnterpriseUserSchema: map[string]any{"department": "ICU"},
	})
	otherID := scimString(other["id"])

	res = client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+otherID, tenancytest.HostA, issued.Secret, scimPatchBody(
		map[string]any{"op": "remove", "path": "title"},
		map[string]any{"op": "remove", "path": identity.ScimEnterpriseUserSchema + ":department"},
	), nil))
	res.AssertOK()
	doc = res.JSON[map[string]any]()
	if _, ok := doc["title"]; ok {
		t.Error("the removed title is still there")
	}
	if _, ok := doc[identity.ScimEnterpriseUserSchema]; ok {
		t.Error("the removed enterprise department left the extension, want it gone")
	}
}

// TestScimUsersPatchFailingOperationChangesNothing ports
// testAFailingOperationChangesNothing: every operation is applied to a copy
// of the representation, so a failing operation leaves the resource as it was.
func TestScimUsersPatchFailingOperationChangesNothing(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)
	id := scimString(created["id"])

	res := client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+id, tenancytest.HostA, issued.Secret, scimPatchBody(
		map[string]any{"op": "replace", "path": "title", "value": "Changed"},
		map[string]any{"op": "replace", "path": "active", "value": false},
		map[string]any{"op": "replace", "path": `emails[type eq "home"].value`, "value": "x@example.com"},
	), nil))
	assertScimErrorType(t, res, http.StatusBadRequest, "noTarget")

	// Nothing changed: the resource answers the created document.
	after := client.Do(scimUsersRequest(http.MethodGet, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, nil))
	after.AssertOK()
	if !reflect.DeepEqual(created, after.JSON[map[string]any]()) {
		t.Error("the resource changed although one operation failed")
	}

	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}
	_, _, _, isActive, _, _ := scimUserRow(t, client, a, userID)
	if !isActive {
		t.Error("the failing operation deactivated the user")
	}
}

// TestScimUsersDestroyDeactivates ports
// testDeleteDeactivatesUnlinksKeepsTheAccountAndAllowsReprovisioning: DELETE
// deactivates and unlinks, keeps the account and the e-mail, revokes the
// user's tokens, tombstones the external id, and the client can provision
// the person again onto the same account.
func TestScimUsersDestroyDeactivates(t *testing.T) {
	// The Me endpoint reads the additional fields through
	// contracts.ModelFields; the scimModelFields fake (provisioner_test.go)
	// stands in for the model-fields package this port has not reached yet.
	client := tests.New(t, laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		options.Packages = append(options.Packages, scimModelFieldsPackage{fields: emptyModelFields()})
	}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)
	// The Me endpoint eager-loads the interests relation, which reads the
	// categories table the categories package would create.
	ensureScimCategories(t, client, a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)
	id := scimString(created["id"])
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}

	// The user holds the user_read_self permission and a login token; the
	// Me endpoint answers 200 before the delete (the PHP signedInToken).
	var user auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		found, err := identity.FindUser(ctx, userID)
		if err != nil {
			return err
		}
		user = *found

		return permissions.GivePermission(ctx, &user.User, string(auth.PermissionUserReadSelf))
	}); err != nil {
		t.Fatalf("preparing the user: %v", err)
	}
	login := issueScimProfileToken(t, client, a, &user)
	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, login, nil)).AssertOK()

	// The provider link (the PHP IdentityLink::create).
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &identity.IdentityLink{
			ProviderID: provider.ID,
			UserID:     userID,
			Subject:    "sub-1",
			LinkedVia:  identity.LinkedViaJIT,
		})
	}); err != nil {
		t.Fatalf("creating the identity link: %v", err)
	}

	// DELETE answers the empty 204.
	del := client.Do(scimUsersRequest(http.MethodDelete, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, nil))
	del.AssertStatus(http.StatusNoContent)

	// The account is kept: not soft-deleted, deactivated, the e-mail stays.
	var reloaded *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		found, err := identity.FindUser(ctx, userID)
		reloaded = found

		return err
	}); err != nil {
		t.Fatalf("reloading the user: %v", err)
	}
	if reloaded == nil {
		t.Fatal("the user is gone, want it kept (deactivate)")
	}
	if reloaded.DeletedAt != nil {
		t.Error("the user is soft-deleted, want it kept (deactivate)")
	}
	if reloaded.IsActive {
		t.Error("the user is still active, want it deactivated")
	}
	if reloaded.Email == nil || *reloaded.Email != "ada@example.com" {
		t.Errorf("the user's email = %v, want ada@example.com", reloaded.Email)
	}

	// The deactivation revoked the user's tokens: the Me endpoint refuses
	// them and no live token remains.
	client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, login, nil)).AssertUnauthorized()
	if count := countScimLiveTokens(t, client, a, userID); count != 0 {
		t.Errorf("the live tokens = %d, want 0", count)
	}

	// The link is gone and the external id is a tombstone.
	var links int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		links, err = model.Query[identity.IdentityLink]().WhereEq("user_id", userID).Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the links: %v", err)
	}
	if links != 0 {
		t.Errorf("the links = %d, want 0", links)
	}
	ext := scimExternalRow(t, client, a, userID)
	if ext.DeletedAt == nil {
		t.Error("the external id is not a tombstone, want deleted_at set")
	}

	// The resource is gone for the client.
	client.Do(scimUsersRequest(http.MethodGet, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, nil)).
		AssertStatus(http.StatusNotFound)
	client.Do(scimUsersRequest(http.MethodDelete, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, nil)).
		AssertStatus(http.StatusNotFound)
	list := client.Do(scimUsersRequest(http.MethodGet, "/Users", tenancytest.HostA, issued.Secret, nil, nil))
	list.AssertOK()
	listDoc := list.JSON[map[string]any]()
	if total := listDoc["totalResults"]; total != float64(0) {
		t.Errorf("the totalResults = %v, want 0", total)
	}

	// The client provisions the person again: the same account comes back,
	// active.
	again := client.Do(scimUsersRequest(http.MethodPost, "/Users", tenancytest.HostA, issued.Secret, scimUserBody("ada@example.com", nil), nil))
	again.AssertStatus(http.StatusCreated)
	againDoc := again.JSON[map[string]any]()
	if scimString(againDoc["id"]) != id {
		t.Errorf("the re-provisioned id = %q, want %q", scimString(againDoc["id"]), id)
	}
	if active, _ := againDoc["active"].(bool); !active {
		t.Error("the re-provisioned user is not active")
	}

	var revived *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		found, err := identity.FindUser(ctx, userID)
		revived = found

		return err
	}); err != nil {
		t.Fatalf("reloading the user: %v", err)
	}
	if revived == nil || !revived.IsActive {
		t.Error("the re-provisioned user row is not active")
	}
}

// TestScimUsersDestroyAnonymises ports testDeleteCanAnonymiseInsteadWhenConfigured:
// with delete_behaviour = anonymise the account is soft-deleted, its personal
// data masked and the external id's identifiers cleared; the client can
// provision the person again.
func TestScimUsersDestroyAnonymises(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{"IDENTITY_SCIM_DELETE": "anonymise"}))
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)
	id := scimString(created["id"])
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}

	del := client.Do(scimUsersRequest(http.MethodDelete, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, nil))
	del.AssertStatus(http.StatusNoContent)

	// The account is soft-deleted and its personal data masked.
	var reloaded *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		found, err := identity.WithTrashedUsers(ctx).WhereEq("id", userID).First(ctx)
		if err != nil {
			return err
		}
		reloaded = &found

		return nil
	}); err != nil {
		t.Fatalf("reloading the user: %v", err)
	}
	if reloaded == nil {
		t.Fatal("the user row is gone, want it soft-deleted")
	}
	if reloaded.DeletedAt == nil {
		t.Error("the user is not soft-deleted, want it anonymised")
	}
	if reloaded.Email == nil || *reloaded.Email == "ada@example.com" {
		t.Errorf("the user's email = %v, want it masked", reloaded.Email)
	}

	// The plain query excludes the soft-deleted row.
	live, err := func() (*auth.User, error) {
		var found *auth.User
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			found, err = identity.FindUser(ctx, userID)

			return err
		}); err != nil {
			return nil, err
		}

		return found, nil
	}()
	if err != nil {
		t.Fatalf("reading the live user: %v", err)
	}
	if live != nil {
		t.Error("the soft-deleted user is visible without the trashed scope")
	}

	// The external id lost its identifiers.
	ext := scimExternalRow(t, client, a, userID)
	if ext.UserNameKey != nil {
		t.Error("the external id still carries its user name key")
	}
	if ext.DeletedAt == nil {
		t.Error("the external id is not a tombstone, want deleted_at set")
	}

	// The client provisions the person again: a fresh account answers 201.
	again := client.Do(scimUsersRequest(http.MethodPost, "/Users", tenancytest.HostA, issued.Secret, scimUserBody("ada@example.com", nil), nil))
	again.AssertStatus(http.StatusCreated)
}

// TestScimUsersAdministratorsProtected ports testAdministratorsCannotBeChangedThroughScim:
// an administrator cannot be changed, deactivated or deleted through SCIM.
func TestScimUsersAdministratorsProtected(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	created := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ada@example.com", nil)
	id := scimString(created["id"])
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id %q: %v", id, err)
	}

	// The user becomes an administrator.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user, err := identity.FindUser(ctx, userID)
		if err != nil {
			return err
		}

		return permissions.Assign(ctx, &user.User, string(core.UserRoleAdmin))
	}); err != nil {
		t.Fatalf("granting the admin role: %v", err)
	}

	client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+id, tenancytest.HostA, issued.Secret,
		scimPatchBody(map[string]any{"op": "replace", "path": "active", "value": false}), nil)).
		AssertStatus(http.StatusForbidden)
	client.Do(scimUsersRequest(http.MethodPut, "/Users/"+id, tenancytest.HostA, issued.Secret,
		scimUserBody("ada@example.com", map[string]any{"active": false}), nil)).
		AssertStatus(http.StatusForbidden)
	client.Do(scimUsersRequest(http.MethodDelete, "/Users/"+id, tenancytest.HostA, issued.Secret, nil, nil)).
		AssertStatus(http.StatusForbidden)

	var reloaded *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		found, err := identity.FindUser(ctx, userID)
		reloaded = found

		return err
	}); err != nil {
		t.Fatalf("reloading the user: %v", err)
	}
	if reloaded == nil || !reloaded.IsActive {
		t.Error("the administrator was changed through SCIM, want it protected")
	}
	ext := scimExternalRow(t, client, a, userID)
	if ext.DeletedAt != nil {
		t.Error("the administrator's external id is a tombstone, want it kept")
	}
}

// TestScimUsersPatchAndDeleteIsolatesTenants is the two-tenant isolation
// proof for the replace, patch and destroy: a user patched or deleted in
// tenant a does not touch tenant b's user, and the databases stay apart.
func TestScimUsersPatchAndDeleteIsolatesTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)
	setupScimTenant(t, client, &b)

	providerA := createProvider(t, client, a, nil)
	issuedA := issueScimToken(t, client, a, providerA)
	providerB := createProvider(t, client, b, nil)
	issuedB := issueScimTokenFor(t, client, b, tenancytest.HostB, providerB)

	createdA := createScimUser(t, client, tenancytest.HostA, issuedA.Secret, "ada@example.com", nil)
	createdB := createScimUser(t, client, tenancytest.HostB, issuedB.Secret, "ada@example.com", nil)
	idA := scimString(createdA["id"])
	idB := scimString(createdB["id"])

	// The patch in tenant a touches only tenant a's user.
	patched := client.Do(scimUsersRequest(http.MethodPatch, "/Users/"+idA, tenancytest.HostA, issuedA.Secret, scimPatchBody(
		map[string]any{"op": "replace", "path": "title", "value": "Nurse"},
	), nil))
	patched.AssertOK()

	untouched := client.Do(scimUsersRequest(http.MethodGet, "/Users/"+idB, tenancytest.HostB, issuedB.Secret, nil, nil))
	untouched.AssertOK()
	untouchedDoc := untouched.JSON[map[string]any]()
	if _, ok := untouchedDoc["title"]; ok {
		t.Error("tenant b's user gained the title, want it untouched")
	}

	// The delete in tenant a touches only tenant a's user.
	del := client.Do(scimUsersRequest(http.MethodDelete, "/Users/"+idA, tenancytest.HostA, issuedA.Secret, nil, nil))
	del.AssertStatus(http.StatusNoContent)

	// Tenant a's user is gone for the client.
	client.Do(scimUsersRequest(http.MethodGet, "/Users/"+idA, tenancytest.HostA, issuedA.Secret, nil, nil)).
		AssertStatus(http.StatusNotFound)

	// Tenant b's user is still there and active.
	still := client.Do(scimUsersRequest(http.MethodGet, "/Users/"+idB, tenancytest.HostB, issuedB.Secret, nil, nil))
	still.AssertOK()
	stillDoc := still.JSON[map[string]any]()
	if active, _ := stillDoc["active"].(bool); !active {
		t.Error("tenant b's user is not active, want it untouched")
	}
	listB := client.Do(scimUsersRequest(http.MethodGet, "/Users", tenancytest.HostB, issuedB.Secret, nil, nil))
	listB.AssertOK()
	listDoc := listB.JSON[map[string]any]()
	if total := listDoc["totalResults"]; total != float64(1) {
		t.Errorf("tenant b's totalResults = %v, want 1", total)
	}
}