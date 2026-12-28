package identity_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/core"
	"app/identity"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the main behaviour of the PHP ScimGroupsTest
// (api/packages/identity/tests/Feature/ScimGroupsTest.php) for the four
// endpoints of task 101419: the create (the members, the Location and ETag
// headers, the group row, the external id row and the audit row, the
// uniqueness conflicts, the members-must-be-managed-users rules), the list
// with filtering and pagination, the single group with the conditional-get
// and the POST search. The full 1:1 port of ScimGroupsTest happens in task
// 101428; this file covers these routes' main behaviour plus the two-tenant
// isolation proof the house style requires.

// --- helpers -----------------------------------------------------------------

// scimGroupsRequest builds a request to the SCIM Groups path on the given
// host, carrying token as the bearer token and body as the JSON request body
// when they are not empty, plus the extra headers (the If-None-Match of the
// conditional-get).
func scimGroupsRequest(method, path, host, token string, body any, headers map[string]string) *http.Request {
	return scimUsersRequest(method, path, host, token, body, headers)
}

// scimGroupBody builds the PHP RunsScim::groupBody document: the Group
// schema, the displayName, an externalId derived from it and the members as
// value entries. The extra entries replace the top-level keys the PHP
// array_replace merges.
func scimGroupBody(name string, members []string, extra map[string]any) map[string]any {
	body := map[string]any{
		"schemas":     []string{identity.ScimGroupSchema},
		"displayName": name,
		"externalId":  "g-" + name,
	}
	list := make([]any, 0, len(members))
	for _, id := range members {
		list = append(list, map[string]any{"value": id})
	}
	body["members"] = list
	for key, value := range extra {
		body[key] = value
	}

	return body
}

// createScimGroup creates a group through POST /Groups and answers the
// created document, asserting the 201.
func createScimGroup(t *testing.T, client *laraveltest.Client, host, token, name string, members []string) map[string]any {
	t.Helper()

	res := client.Do(scimGroupsRequest(http.MethodPost, "/Groups", host, token, scimGroupBody(name, members, nil), nil))
	res.AssertStatus(http.StatusCreated)

	return res.JSON[map[string]any]()
}

// createRawGroup creates a group row directly, the PHP Group::query()->create
// of a group no SCIM client created.
func createRawGroup(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name string) auth.Group {
	t.Helper()

	var group auth.Group
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		group = auth.Group{Name: name}

		return model.Create(ctx, &group)
	}); err != nil {
		t.Fatalf("creating the raw group: %v", err)
	}

	return group
}

// scimGroupMembers answers the user ids of the group's membership, ordered by
// user_id: the PHP members() helper.
func scimGroupMembers(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, groupID int64) []string {
	t.Helper()

	var ids []int64
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		ids, err = model.Query[auth.GroupUser]().
			WhereEq("group_id", groupID).
			OrderBy("user_id").
			Pluck[int64](ctx, "user_id")

		return err
	}); err != nil {
		t.Fatalf("reading the group's members: %v", err)
	}

	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, strconv.FormatInt(id, 10))
	}

	return out
}

// scimGroupRow answers the group's name and registerable flag.
func scimGroupRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, groupID int64) (name string, registerable bool) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		group, err := model.Query[auth.Group]().WhereEq("id", groupID).First(ctx)
		if err != nil {
			return err
		}
		name = group.Name
		registerable = group.Registerable

		return nil
	}); err != nil {
		t.Fatalf("reading the group row: %v", err)
	}

	return
}

// scimGroupCount answers the number of group rows of the tenant.
func scimGroupCount(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[auth.Group]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the groups: %v", err)
	}

	return count
}

// scimGroupNamesOf lists the groups under the query and answers the
// displayName column of the ListResponse's Resources.
func scimGroupNamesOf(t *testing.T, client *laraveltest.Client, host, token, query string) []string {
	t.Helper()

	path := "/Groups"
	if query != "" {
		path += "?" + query
	}

	res := client.Do(scimGroupsRequest(http.MethodGet, path, host, token, nil, nil))
	res.AssertOK()

	doc := res.JSON[map[string]any]()
	resources, _ := doc["Resources"].([]any)
	out := make([]string, 0, len(resources))
	for _, entry := range resources {
		row, _ := entry.(map[string]any)
		out = append(out, scimString(row["displayName"]))
	}

	return out
}

// --- create ------------------------------------------------------------------

// TestScimGroupsCreateAGroupWithMembers ports testCreateAGroupWithMembers:
// the create answers the 201 with the Location and ETag headers and the full
// SCIM representation, and writes the group row, the membership, the external
// id row and the audit row.
func TestScimGroupsCreateAGroupWithMembers(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	ann := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ann@example.com", nil)
	bob := createScimUser(t, client, tenancytest.HostA, issued.Secret, "bob@example.com", nil)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])

	created := client.Do(scimGroupsRequest(http.MethodPost, "/Groups", tenancytest.HostA, issued.Secret,
		scimGroupBody("Nurses", []string{annID, bobID}, nil), nil))
	created.AssertStatus(http.StatusCreated)
	assertScimContentType(t, created)

	doc := created.JSON[map[string]any]()
	id := scimString(doc["id"])

	// The Location and the ETag headers (the PHP resource() for a created
	// model).
	if location := created.Header.Get("Location"); location != "http://a.test/api/scim/v2/Groups/"+id {
		t.Errorf("the Location header = %q, want the created group's URL", location)
	}
	meta, _ := doc["meta"].(map[string]any)
	version := scimString(meta["version"])
	if etag := created.Header.Get("ETag"); etag != version {
		t.Errorf("the ETag header = %q, want the resource's meta.version %q", etag, version)
	}

	// The representation (the PHP assertions on the JSON).
	schemas, _ := doc["schemas"].([]any)
	if len(schemas) != 1 || scimString(schemas[0]) != identity.ScimGroupSchema {
		t.Errorf("the schemas = %v, want the Group URN", schemas)
	}
	if got := scimString(doc["displayName"]); got != "Nurses" {
		t.Errorf("the displayName = %q", got)
	}
	if got := scimString(doc["externalId"]); got != "g-Nurses" {
		t.Errorf("the externalId = %q", got)
	}
	members, _ := doc["members"].([]any)
	if len(members) != 2 {
		t.Fatalf("the members = %v, want two entries", members)
	}
	first, _ := members[0].(map[string]any)
	want := map[string]any{
		"value":   annID,
		"$ref":    "http://a.test/api/scim/v2/Users/" + annID,
		"type":    "User",
		"display": "Ada Lovelace",
	}
	if !reflect.DeepEqual(first, want) {
		t.Errorf("the first member = %v, want %v", first, want)
	}
	second, _ := members[1].(map[string]any)
	if scimString(second["value"]) != bobID {
		t.Errorf("the second member's value = %q, want %q", scimString(second["value"]), bobID)
	}
	if resourceType := scimString(meta["resourceType"]); resourceType != "Group" {
		t.Errorf("the meta.resourceType = %q, want Group", resourceType)
	}

	// The group row and the membership.
	groupID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("parsing the group id %q: %v", id, err)
	}
	name, registerable := scimGroupRow(t, client, a, groupID)
	if name != "Nurses" || registerable {
		t.Errorf("the group row = %q/registerable %v, want Nurses/false", name, registerable)
	}
	if got := scimGroupMembers(t, client, a, groupID); len(got) != 2 || got[0] != annID || got[1] != bobID {
		t.Errorf("the group's members = %v, want %s and %s", got, annID, bobID)
	}

	// The external id row flags the group as managed by the provider.
	ext := scimExternalRow(t, client, a, groupID)
	if ext.Source != "scim" || ext.ResourceType != identity.ExternalIdGroup {
		t.Errorf("the external id row = %+v, want the scim group row", ext)
	}

	// The audit row records the creation with the member count and without
	// the group's name.
	audit := scimAuditRow(t, client, a, "scim.group_created")
	if audit.SubjectType == nil || *audit.SubjectType != "group" {
		t.Errorf("the audit subject_type = %v, want group", audit.SubjectType)
	}
	if audit.SubjectID == nil || *audit.SubjectID != id {
		t.Errorf("the audit subject_id = %v, want %q", audit.SubjectID, id)
	}
	if audit.Data == nil {
		t.Fatal("the audit row carries no data")
	}
	if got := audit.Data.V["members"]; got != float64(2) {
		t.Errorf("the audit data members = %#v, want 2", got)
	}
	encoded, err := json.Marshal(audit.Data.V)
	if err != nil {
		t.Fatalf("encoding the audit data: %v", err)
	}
	if strings.Contains(string(encoded), "Nurses") {
		t.Errorf("the audit data = %s, want no group name in it", encoded)
	}
}

// TestScimGroupsDuplicateNamesAndExternalIdsAreUniquenessErrors ports
// testDuplicateDisplayNamesAndExternalIdsAreUniquenessErrors: the display
// name (in any case) and the externalId of the provider's groups are unique,
// and a group the client did not create blocks its name without being
// claimed.
func TestScimGroupsDuplicateNamesAndExternalIdsAreUniquenessErrors(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	createScimGroup(t, client, tenancytest.HostA, issued.Secret, "Nurses", nil)
	createRawGroup(t, client, a, "Admins group")

	dup := client.Do(scimGroupsRequest(http.MethodPost, "/Groups", tenancytest.HostA, issued.Secret,
		scimGroupBody("nurses", nil, map[string]any{"externalId": "x"}), nil))
	assertScimErrorType(t, dup, http.StatusConflict, "uniqueness")

	taken := client.Do(scimGroupsRequest(http.MethodPost, "/Groups", tenancytest.HostA, issued.Secret,
		scimGroupBody("Other", nil, map[string]any{"externalId": "g-Nurses"}), nil))
	assertScimErrorType(t, taken, http.StatusConflict, "uniqueness")

	foreign := client.Do(scimGroupsRequest(http.MethodPost, "/Groups", tenancytest.HostA, issued.Secret,
		scimGroupBody("admins GROUP", nil, nil), nil))
	assertScimErrorType(t, foreign, http.StatusConflict, "uniqueness")

	if got := scimGroupCount(t, client, a); got != 2 {
		t.Errorf("the group count = %d, want 2", got)
	}
}

// TestScimGroupsMembersMustBeUsersOfThisProvider ports
// testMembersMustBeUsersOfThisProvider: the members must be users of this
// provider — accounts it does not manage, unknown ids, a Group-typed member,
// a non-numeric value and a members entry that is not a list all answer the
// invalidValue, a missing displayName the invalidValue and a missing schemas
// the invalidSyntax, and nothing is written.
func TestScimGroupsMembersMustBeUsersOfThisProvider(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	ann := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ann@example.com", nil)
	annID := scimString(ann["id"])

	// Accounts the provider does not manage: a raw student and an admin.
	outsiderEmail := "outsider@a.test"
	outsider := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Out", LastName: "Sider", Email: &outsiderEmail,
		IsActive: true, Roles: []string{string(core.UserRoleStudent)}, Verified: true,
	})
	adminEmail := "admin@a.test"
	admin := createUser(t, client, a, auth.UserSaveDto{
		FirstName: "Ada", LastName: "Admin", Email: &adminEmail,
		IsActive: true, Roles: []string{string(core.UserRoleAdmin)}, Verified: true,
	})

	for _, members := range [][]string{
		{strconv.FormatInt(outsider.ID, 10)},
		{strconv.FormatInt(admin.ID, 10)},
		{"99999"},
		{annID, "99999"},
	} {
		res := client.Do(scimGroupsRequest(http.MethodPost, "/Groups", tenancytest.HostA, issued.Secret,
			scimGroupBody("G", members, nil), nil))
		assertScimErrorType(t, res, http.StatusBadRequest, "invalidValue")
	}

	for _, body := range []map[string]any{
		scimGroupBody("G", nil, map[string]any{"members": []any{map[string]any{"value": annID, "type": "Group"}}}),
		scimGroupBody("G", nil, map[string]any{"members": []any{map[string]any{"value": "abc"}}}),
		scimGroupBody("G", nil, map[string]any{"members": "x"}),
		{"schemas": []string{identity.ScimGroupSchema}},
		{"displayName": "G"},
	} {
		res := client.Do(scimGroupsRequest(http.MethodPost, "/Groups", tenancytest.HostA, issued.Secret, body, nil))
		want := "invalidValue"
		if _, ok := body["schemas"]; !ok {
			want = "invalidSyntax"
		}
		assertScimErrorType(t, res, http.StatusBadRequest, want)
	}

	if got := scimGroupCount(t, client, a); got != 0 {
		t.Errorf("the group count = %d, want 0", got)
	}
}

// --- list, show and search ----------------------------------------------------

// TestScimGroupsListFilterAndPaginate ports testGetListFilterAndPaginate:
// the single group answers its full representation and the conditional-get
// answers the 304, the list filters on the display name, the members and the
// externalId, paginates per the RFC, rejects the unsupported filter
// attributes and operators, honours the excludedAttributes projection, and
// the POST search answers the filtered list.
func TestScimGroupsListFilterAndPaginate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)

	provider := createProvider(t, client, a, nil)
	issued := issueScimToken(t, client, a, provider)

	ann := createScimUser(t, client, tenancytest.HostA, issued.Secret, "ann@example.com", nil)
	bob := createScimUser(t, client, tenancytest.HostA, issued.Secret, "bob@example.com", nil)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])

	alpha := createScimGroup(t, client, tenancytest.HostA, issued.Secret, "Alpha", []string{annID})
	beta := createScimGroup(t, client, tenancytest.HostA, issued.Secret, "Beta", []string{bobID})
	createScimGroup(t, client, tenancytest.HostA, issued.Secret, "Gamma", nil)

	// The single group answers its full representation, and the
	// conditional-get with its version answers the 304.
	show := client.Do(scimGroupsRequest(http.MethodGet, "/Groups/"+scimString(alpha["id"]), tenancytest.HostA, issued.Secret, nil, nil))
	show.AssertOK()
	if !reflect.DeepEqual(alpha, show.JSON[map[string]any]()) {
		t.Errorf("the shown group = %v, want the created document %v", show.JSON[map[string]any](), alpha)
	}

	meta, _ := alpha["meta"].(map[string]any)
	cached := client.Do(scimGroupsRequest(http.MethodGet, "/Groups/"+scimString(alpha["id"]), tenancytest.HostA, issued.Secret, nil,
		map[string]string{"If-None-Match": scimString(meta["version"])}))
	cached.AssertStatus(http.StatusNotModified)

	// The list and its filters (the PHP names() helper).
	names := func(query string) []string {
		return scimGroupNamesOf(t, client, tenancytest.HostA, issued.Secret, query)
	}
	if got := names(""); !reflect.DeepEqual(got, []string{"Alpha", "Beta", "Gamma"}) {
		t.Errorf("the list = %v, want Alpha, Beta, Gamma", got)
	}
	if got := names("filter=" + url.QueryEscape(`displayName eq "BETA"`)); !reflect.DeepEqual(got, []string{"Beta"}) {
		t.Errorf("the displayName eq filter = %v, want Beta", got)
	}
	if got := names("filter=" + url.QueryEscape(`displayName sw "a" or displayName ew "ma"`)); !reflect.DeepEqual(got, []string{"Alpha", "Gamma"}) {
		t.Errorf("the sw/ew filter = %v, want Alpha, Gamma", got)
	}
	if got := names("filter=" + url.QueryEscape(`members[value eq "`+annID+`"]`)); !reflect.DeepEqual(got, []string{"Alpha"}) {
		t.Errorf("the members[value eq] filter = %v, want Alpha", got)
	}
	if got := names("filter=" + url.QueryEscape(`members.value eq "`+bobID+`"`)); !reflect.DeepEqual(got, []string{"Beta"}) {
		t.Errorf("the members.value eq filter = %v, want Beta", got)
	}
	if got := names("filter=" + url.QueryEscape(`not (members.value eq "`+bobID+`")`)); !reflect.DeepEqual(got, []string{"Alpha", "Gamma"}) {
		t.Errorf("the not filter = %v, want Alpha, Gamma", got)
	}
	if got := names("filter=" + url.QueryEscape(`externalId eq "g-Alpha"`)); !reflect.DeepEqual(got, []string{"Alpha"}) {
		t.Errorf("the externalId eq filter = %v, want Alpha", got)
	}

	// The pagination (the PHP startIndex/count assertions).
	if got := names("startIndex=2&count=5"); !reflect.DeepEqual(got, []string{"Beta", "Gamma"}) {
		t.Errorf("the paged list = %v, want Beta, Gamma", got)
	}
	page := client.Do(scimGroupsRequest(http.MethodGet, "/Groups?count=1&startIndex=2", tenancytest.HostA, issued.Secret, nil, nil))
	page.AssertOK()
	pageDoc := page.JSON[map[string]any]()
	if pageDoc["totalResults"] != float64(3) || pageDoc["itemsPerPage"] != float64(1) || pageDoc["startIndex"] != float64(2) {
		t.Errorf("the page = %v/%v/%v, want 3/1/2", pageDoc["totalResults"], pageDoc["itemsPerPage"], pageDoc["startIndex"])
	}

	// The unsupported filter attribute and operator answer the
	// invalidFilter.
	badAttr := client.Do(scimGroupsRequest(http.MethodGet, "/Groups?filter="+url.QueryEscape(`name eq "x"`), tenancytest.HostA, issued.Secret, nil, nil))
	assertScimErrorType(t, badAttr, http.StatusBadRequest, "invalidFilter")
	badOp := client.Do(scimGroupsRequest(http.MethodGet, "/Groups?filter="+url.QueryEscape(`members.value co "1"`), tenancytest.HostA, issued.Secret, nil, nil))
	assertScimErrorType(t, badOp, http.StatusBadRequest, "invalidFilter")

	// The excludedAttributes projection drops the members.
	slim := client.Do(scimGroupsRequest(http.MethodGet, "/Groups?excludedAttributes=members", tenancytest.HostA, issued.Secret, nil, nil))
	slim.AssertOK()
	slimDoc := slim.JSON[map[string]any]()
	slimResources, _ := slimDoc["Resources"].([]any)
	if len(slimResources) == 0 {
		t.Fatal("the projected list carries no resources")
	}
	if row, _ := slimResources[0].(map[string]any); row["members"] != nil {
		t.Errorf("the projected resource keeps the members: %v", row["members"])
	}

	// The POST search answers the filtered list.
	search := client.Do(scimGroupsRequest(http.MethodPost, "/Groups/.search", tenancytest.HostA, issued.Secret,
		map[string]any{"schemas": []string{identity.ScimSearchRequestSchema}, "filter": `displayName eq "Beta"`}, nil))
	search.AssertOK()
	searchDoc := search.JSON[map[string]any]()
	searchResources, _ := searchDoc["Resources"].([]any)
	if len(searchResources) != 1 {
		t.Fatalf("the search resources = %v, want one entry", searchResources)
	}
	if row, _ := searchResources[0].(map[string]any); scimString(row["id"]) != scimString(beta["id"]) {
		t.Errorf("the search resource id = %v, want %v", row["id"], beta["id"])
	}
}

// TestScimGroupsIsolatesTenants is the two-tenant isolation proof: a group
// provisioned in tenant a is invisible to tenant b — its list carries none of
// it, its single-group read answers the 404 and its search finds nothing.
func TestScimGroupsIsolatesTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	setupScimTenant(t, client, &a)
	setupScimTenant(t, client, &b)

	providerA := createProvider(t, client, a, nil)
	issuedA := issueScimToken(t, client, a, providerA)
	providerB := createProvider(t, client, b, nil)
	issuedB := issueScimTokenFor(t, client, b, tenancytest.HostB, providerB)

	ann := createScimUser(t, client, tenancytest.HostA, issuedA.Secret, "ann@a.test", nil)
	group := createScimGroup(t, client, tenancytest.HostA, issuedA.Secret, "Nurses", []string{scimString(ann["id"])})

	// Tenant b's list carries none of tenant a's groups.
	listB := client.Do(scimGroupsRequest(http.MethodGet, "/Groups", tenancytest.HostB, issuedB.Secret, nil, nil))
	listB.AssertOK()
	listDoc := listB.JSON[map[string]any]()
	if total := listDoc["totalResults"]; total != float64(0) {
		t.Errorf("tenant b's list totalResults = %v, want 0", total)
	}

	// Tenant a's group answers the 404 on tenant b: the databases are
	// separate.
	absent := client.Do(scimGroupsRequest(http.MethodGet, "/Groups/"+scimString(group["id"]), tenancytest.HostB, issuedB.Secret, nil, nil))
	assertScimError(t, absent, http.StatusNotFound, "Group "+scimString(group["id"])+" not found.")

	// Tenant b's search finds nothing of tenant a's either.
	search := client.Do(scimGroupsRequest(http.MethodPost, "/Groups/.search", tenancytest.HostB, issuedB.Secret,
		map[string]any{"schemas": []string{identity.ScimSearchRequestSchema}, "filter": `displayName eq "Nurses"`}, nil))
	search.AssertOK()
	if total := search.JSON[map[string]any]()["totalResults"]; total != float64(0) {
		t.Errorf("tenant b's search totalResults = %v, want 0", total)
	}

	// The other way round: a group tenant b provisions stays invisible to
	// tenant a.
	createScimGroup(t, client, tenancytest.HostB, issuedB.Secret, "Staff", nil)
	listA := client.Do(scimGroupsRequest(http.MethodGet, "/Groups", tenancytest.HostA, issuedA.Secret, nil, nil))
	listA.AssertOK()
	if total := listA.JSON[map[string]any]()["totalResults"]; total != float64(1) {
		t.Errorf("tenant a's list totalResults = %v, want 1", total)
	}
}