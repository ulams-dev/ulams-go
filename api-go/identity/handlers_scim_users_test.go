package identity_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/core"
	"app/identity"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the main behaviour of the PHP ScimUsersTest
// (api/packages/identity/tests/Feature/ScimUsersTest.php) for the four
// endpoints of task 101417: the create (the default role, the e-mail
// fallback, the Entra "False" string, the uniqueness conflicts), the list
// with filtering and pagination, the single user with the conditional-get and
// the POST search. The full 1:1 port of ScimUsersTest happens in task 101428;
// this file covers these routes' main behaviour plus the two-tenant isolation
// proof the house style requires.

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