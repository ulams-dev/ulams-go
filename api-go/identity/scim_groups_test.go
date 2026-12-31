package identity_test

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/eventtest"
	"go.laravel.com/model"

	"app/auth"
	"app/identity"
	"app/permissions"
	"app/tenancy"
	identitytest "app/identity/testing"
)

// This file is the 1:1 port of the PHP ScimGroupsTest
// (api/packages/identity/tests/Feature/ScimGroupsTest.php, 20 methods). It
// drives the Groups endpoints through the identity test harness the way the
// PHP test drives them through the RunsScim trait: every IdP HTTP call is
// faked in memory, so no test needs an external service. The create and the
// read (the create with the members and the audit row, the empty group and
// the users groups attribute, the display name and the externalId
// uniqueness, the members validation, the list with the filters and the
// pagination, the filter that cannot probe unmanaged accounts), the PUT (the
// replace with the membership events, the membership kept without members,
// the empty member list, the id and the name conflicts), the PATCH (the Okta
// and the Entra styles, the failing operation), the If-Match guards, the
// delete (the group goes, the people stay), the deprovisioning (the
// deprovisioned user leaves the groups) and the roles from groups (the grant
// while the membership lasts, the role the person already had, the rename
// that moves the role, the resync on the mapping change, the administrator
// who keeps their roles).
//
// The harness (identitytest.New) is the Go counterpart of the PHP TestCase:
// it seeds the permissions and the roles, stores a fresh Passport key pair and
// creates the personal access client, so the SCIM token service and the admin
// endpoints issue tokens the way the PHP application does. The role mapping
// rides the admin provider endpoint (PUT /api/admin/identity/providers/{id}
// with the scim.group_roles payload), the way the PHP mapRoles helper drives
// it.

// --- helpers -----------------------------------------------------------------

// scimGroupsTenant boots a tenant with the identity harness, the SCIM provider
// and token the PHP setUp's scimToken(scimProvider()) prepares, and the two
// SCIM users ann and bob the PHP setUp creates.
func scimGroupsTenant(t *testing.T) (*identitytest.Harness, tenancy.Tenant, string, map[string]any, map[string]any) {
	t.Helper()

	h, tenant := scimUsersTenant(t, emptyModelFields())
	provider := h.SCIM.ScimProvider(t)
	secret := h.SCIM.ScimToken(provider, "")
	ann := h.SCIM.CreateScimUser("ann@example.com", nil)
	bob := h.SCIM.CreateScimUser("bob@example.com", nil)

	return h, tenant, secret, ann, bob
}

// scimGroupsID parses the id of a SCIM document into the int64 the pivot and
// the audit tables carry.
func scimGroupsID(t *testing.T, doc map[string]any) int64 {
	t.Helper()

	id, err := strconv.ParseInt(scimString(doc["id"]), 10, 64)
	if err != nil {
		t.Fatalf("parsing the id %v: %v", doc["id"], err)
	}

	return id
}

// scimGroupsMemberValues answers the member values of a group document, the
// PHP array_column($json['members'], 'value').
func scimGroupsMemberValues(doc map[string]any) []string {
	list, _ := doc["members"].([]any)
	out := make([]string, 0, len(list))
	for _, entry := range list {
		row, _ := entry.(map[string]any)
		out = append(out, scimString(row["value"]))
	}

	return out
}

// scimGroupsMapRoles PUTs the provider's scim.group_roles mapping through the
// admin endpoint and asserts the 200 — the PHP mapRoles helper.
func scimGroupsMapRoles(t *testing.T, h *identitytest.Harness, tenant tenancy.Tenant, adminToken, providerID string, mapping map[string]any) {
	t.Helper()

	res := h.Client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+providerID, tenant.APIHost, adminToken, map[string]any{
		"scim": map[string]any{"group_roles": mapping},
	}))
	res.AssertOK()
}

// --- create and read -----------------------------------------------------------

// TestScimGroupsCreateAGroupWithMembersAndAudit ports testCreateAGroupWithMembers:
// the create answers the 201 with the Location and ETag headers and the full
// SCIM representation, and writes the group row, the membership, the external
// id row and the audit row.
func TestScimGroupsCreateAGroupWithMembersAndAudit(t *testing.T) {
	h, tenant, _, ann, bob := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])

	res := h.SCIM.Scim(http.MethodPost, "/Groups", h.SCIM.GroupBody("Nurses", []string{annID, bobID}, nil), nil, nil)
	res.AssertStatus(http.StatusCreated)
	assertScimContentType(t, res)

	doc := res.JSON[map[string]any]()
	id := scimString(doc["id"])

	if location := res.Header.Get("Location"); location != "http://"+h.Tenant.APIHost+"/api/scim/v2/Groups/"+id {
		t.Errorf("the Location header = %q, want the created group's URL", location)
	}
	meta, _ := doc["meta"].(map[string]any)
	version := scimString(meta["version"])
	if etag := res.Header.Get("ETag"); etag != version {
		t.Errorf("the ETag header = %q, want the resource's meta.version %q", etag, version)
	}
	schemas, _ := doc["schemas"].([]any)
	if len(schemas) != 1 || scimString(schemas[0]) != identity.ScimGroupSchema {
		t.Errorf("the schemas = %v, want the Group URN", schemas)
	}
	if got := scimString(doc["displayName"]); got != "Nurses" {
		t.Errorf("the displayName = %q, want Nurses", got)
	}
	if got := scimString(doc["externalId"]); got != "g-Nurses" {
		t.Errorf("the externalId = %q, want g-Nurses", got)
	}
	if got := scimGroupsMemberValues(doc); !slices.Equal(got, []string{annID, bobID}) {
		t.Errorf("the member values = %v, want [%s %s]", got, annID, bobID)
	}
	list, _ := doc["members"].([]any)
	first, _ := list[0].(map[string]any)
	wantRef := "http://" + h.Tenant.APIHost + "/api/scim/v2/Users/" + annID
	if scimString(first["value"]) != annID || scimString(first["$ref"]) != wantRef ||
		scimString(first["type"]) != "User" || scimString(first["display"]) != "Ada Lovelace" {
		t.Errorf("the first member = %v, want the full ann entry", first)
	}
	if resourceType := scimString(meta["resourceType"]); resourceType != "Group" {
		t.Errorf("the meta.resourceType = %q, want Group", resourceType)
	}

	groupID := scimGroupsID(t, doc)
	name, registerable := scimGroupRow(t, h.Client, tenant, groupID)
	if name != "Nurses" {
		t.Errorf("the group name = %q, want Nurses", name)
	}
	if registerable {
		t.Error("the group is registerable, want it not")
	}
	if got := scimGroupMembers(t, h.Client, tenant, groupID); !slices.Equal(got, []string{annID, bobID}) {
		t.Errorf("the group's members = %v, want [%s %s]", got, annID, bobID)
	}

	var ext identity.ExternalId
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		found, err := model.Query[identity.ExternalId]().
			WhereEq("resource_type", "group").
			WhereEq("local_id", groupID).
			First(ctx)
		if err != nil {
			return err
		}
		ext = found

		return nil
	}); err != nil {
		t.Fatalf("reading the group's external id row: %v", err)
	}
	if ext.Source != "scim" {
		t.Errorf("the external id source = %q, want scim", ext.Source)
	}

	audit := scimAuditRow(t, h.Client, tenant, "scim.group_created")
	if audit.SubjectType == nil || *audit.SubjectType != "group" {
		t.Errorf("the audit subject_type = %v, want group", audit.SubjectType)
	}
	if audit.SubjectID == nil || *audit.SubjectID != id {
		t.Errorf("the audit subject_id = %v, want %s", audit.SubjectID, id)
	}
	if audit.Data == nil || audit.Data.V["members"] != float64(2) {
		t.Errorf("the audit data = %v, want the two members", audit.Data)
	}
	if strings.Contains(mustJSON(t, audit.Data), "Nurses") {
		t.Error("the audit data carries the display name, want it masked")
	}
}

// TestScimGroupsAnEmptyGroupAndTheUsersGroupsAttribute ports
// testAnEmptyGroupAndTheUsersGroupsAttribute: the empty group's document
// carries no members, the member's user document carries the groups
// attribute, the group-less user's carries none, and the attribute is
// read-only.
func TestScimGroupsAnEmptyGroupAndTheUsersGroupsAttribute(t *testing.T) {
	h, _, _, ann, bob := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])

	empty := h.SCIM.CreateScimGroup("Empty", nil)
	if _, ok := empty["members"]; ok {
		t.Error("the empty group's document carries a members attribute")
	}

	group := h.SCIM.CreateScimGroup("Nurses", []string{annID})
	groupID := scimString(group["id"])

	user := h.SCIM.Scim(http.MethodGet, "/Users/"+annID, nil, nil, nil)
	user.AssertOK()
	groups, _ := user.JSON[map[string]any]()["groups"].([]any)
	if len(groups) != 1 {
		t.Fatalf("the user's groups = %v, want one entry", groups)
	}
	entry, _ := groups[0].(map[string]any)
	wantRef := "http://" + h.Tenant.APIHost + "/api/scim/v2/Groups/" + groupID
	if scimString(entry["value"]) != groupID || scimString(entry["$ref"]) != wantRef || scimString(entry["display"]) != "Nurses" {
		t.Errorf("the groups entry = %v, want the Nurses group", entry)
	}

	bobRes := h.SCIM.Scim(http.MethodGet, "/Users/"+bobID, nil, nil, nil)
	bobRes.AssertOK()
	if _, ok := bobRes.JSON[map[string]any]()["groups"]; ok {
		t.Error("the group-less user's document carries a groups attribute")
	}

	// groups is read-only.
	patch := h.SCIM.Scim(http.MethodPatch, "/Users/"+annID,
		h.SCIM.PatchBody([]any{map[string]any{"op": "remove", "path": "groups"}}), nil, nil)
	assertScimErrorType(t, patch, http.StatusBadRequest, "mutability")
}

// TestScimGroupsDuplicateDisplayNamesAndExternalIdsAreUniquenessErrors ports
// testDuplicateDisplayNamesAndExternalIdsAreUniquenessErrors: the display
// name (in any case) and the externalId are unique across all the groups,
// including the ones no SCIM client created.
func TestScimGroupsDuplicateDisplayNamesAndExternalIdsAreUniquenessErrors(t *testing.T) {
	h, tenant, _, _, _ := scimGroupsTenant(t)

	h.SCIM.CreateScimGroup("Nurses", nil)
	createRawGroup(t, h.Client, tenant, "Admins group")

	res := h.SCIM.Scim(http.MethodPost, "/Groups",
		h.SCIM.GroupBody("nurses", nil, map[string]any{"externalId": "x"}), nil, nil)
	assertScimErrorType(t, res, http.StatusConflict, "uniqueness")

	res = h.SCIM.Scim(http.MethodPost, "/Groups",
		h.SCIM.GroupBody("Other", nil, map[string]any{"externalId": "g-Nurses"}), nil, nil)
	assertScimErrorType(t, res, http.StatusConflict, "uniqueness")

	// The name check reaches the groups no SCIM client created either.
	res = h.SCIM.Scim(http.MethodPost, "/Groups", h.SCIM.GroupBody("admins GROUP", nil, nil), nil, nil)
	assertScimErrorType(t, res, http.StatusConflict, "uniqueness")

	if got := scimGroupCount(t, h.Client, tenant); got != 2 {
		t.Errorf("the group count = %d, want 2", got)
	}
}

// TestScimGroupsMembersMustBeUsersOfThisProviderAndBodiesAreValidated ports
// testMembersMustBeUsersOfThisProvider: the members must be users this
// provider provisioned, the member entries must be well formed, and the
// document must carry the schemas and the displayName.
func TestScimGroupsMembersMustBeUsersOfThisProviderAndBodiesAreValidated(t *testing.T) {
	h, tenant, _, ann, _ := scimGroupsTenant(t)
	annID := scimString(ann["id"])

	outsider, _ := h.Student(t, "Out", "outsider@a.test")
	admin, _ := h.Admin(t, "Ad", "admin@a.test")
	outsiderID := strconv.FormatInt(outsider.ID, 10)
	adminID := strconv.FormatInt(admin.ID, 10)

	for _, members := range [][]string{
		{outsiderID},
		{adminID},
		{"99999"},
		{annID, "99999"},
	} {
		res := h.SCIM.Scim(http.MethodPost, "/Groups", h.SCIM.GroupBody("G", members, nil), nil, nil)
		assertScimErrorType(t, res, http.StatusBadRequest, "invalidValue")
	}

	// A member of the wrong type.
	res := h.SCIM.Scim(http.MethodPost, "/Groups", h.SCIM.GroupBody("G", nil, map[string]any{
		"members": []any{map[string]any{"value": annID, "type": "Group"}},
	}), nil, nil)
	assertScimErrorType(t, res, http.StatusBadRequest, "invalidValue")

	// A member value that is not a number.
	res = h.SCIM.Scim(http.MethodPost, "/Groups", h.SCIM.GroupBody("G", nil, map[string]any{
		"members": []any{map[string]any{"value": "abc"}},
	}), nil, nil)
	assertScimErrorType(t, res, http.StatusBadRequest, "invalidValue")

	// members that is not a list.
	res = h.SCIM.Scim(http.MethodPost, "/Groups", h.SCIM.GroupBody("G", nil, map[string]any{
		"members": "x",
	}), nil, nil)
	assertScimErrorType(t, res, http.StatusBadRequest, "invalidValue")

	// No displayName.
	res = h.SCIM.Scim(http.MethodPost, "/Groups", map[string]any{
		"schemas": []string{identity.ScimGroupSchema},
	}, nil, nil)
	assertScimErrorType(t, res, http.StatusBadRequest, "invalidValue")

	// No schemas.
	res = h.SCIM.Scim(http.MethodPost, "/Groups", map[string]any{
		"displayName": "G",
	}, nil, nil)
	assertScimErrorType(t, res, http.StatusBadRequest, "invalidSyntax")

	if got := scimGroupCount(t, h.Client, tenant); got != 0 {
		t.Errorf("the group count = %d, want 0", got)
	}
}

// TestScimGroupsGetListFilterAndPaginate ports testGetListFilterAndPaginate:
// the single group reads back as the created document with the conditional
// get, and the list carries the filters, the pagination, the excluded
// attributes and the POST search.
func TestScimGroupsGetListFilterAndPaginate(t *testing.T) {
	h, _, secret, ann, bob := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])

	a := h.SCIM.CreateScimGroup("Alpha", []string{annID})
	b := h.SCIM.CreateScimGroup("Beta", []string{bobID})
	h.SCIM.CreateScimGroup("Gamma", nil)

	names := func(query string) []string {
		return scimGroupNamesOf(t, h.Client, h.Tenant.APIHost, secret, query)
	}

	// The single group reads back as the created document, and the conditional
	// get answers the 304.
	get := h.SCIM.Scim(http.MethodGet, "/Groups/"+scimString(a["id"]), nil, nil, nil)
	get.AssertOK()
	if !reflect.DeepEqual(a, get.JSON[map[string]any]()) {
		t.Errorf("the GET document = %v, want the created document", get.JSON[map[string]any]())
	}
	meta, _ := a["meta"].(map[string]any)
	conditional := h.SCIM.Scim(http.MethodGet, "/Groups/"+scimString(a["id"]), nil,
		map[string]string{"If-None-Match": scimString(meta["version"])}, nil)
	conditional.AssertStatus(http.StatusNotModified)

	if got := names(""); !slices.Equal(got, []string{"Alpha", "Beta", "Gamma"}) {
		t.Errorf("the list = %v, want [Alpha Beta Gamma]", got)
	}
	if got := names("filter=" + url.QueryEscape(`displayName eq "BETA"`)); !slices.Equal(got, []string{"Beta"}) {
		t.Errorf("the displayName eq filter = %v, want [Beta]", got)
	}
	if got := names("filter=" + url.QueryEscape(`displayName sw "a" or displayName ew "ma"`)); !slices.Equal(got, []string{"Alpha", "Gamma"}) {
		t.Errorf("the sw/ew filter = %v, want [Alpha Gamma]", got)
	}
	if got := names("filter=" + url.QueryEscape(`members[value eq "`+annID+`"]`)); !slices.Equal(got, []string{"Alpha"}) {
		t.Errorf("the bracket member filter = %v, want [Alpha]", got)
	}
	if got := names("filter=" + url.QueryEscape(`members.value eq "`+bobID+`"`)); !slices.Equal(got, []string{"Beta"}) {
		t.Errorf("the dot member filter = %v, want [Beta]", got)
	}
	if got := names("filter=" + url.QueryEscape(`not (members.value eq "`+bobID+`")`)); !slices.Equal(got, []string{"Alpha", "Gamma"}) {
		t.Errorf("the not filter = %v, want [Alpha Gamma]", got)
	}
	if got := names("filter=" + url.QueryEscape(`externalId eq "g-Alpha"`)); !slices.Equal(got, []string{"Alpha"}) {
		t.Errorf("the externalId filter = %v, want [Alpha]", got)
	}
	if got := names("startIndex=2&count=5"); !slices.Equal(got, []string{"Beta", "Gamma"}) {
		t.Errorf("the pagination = %v, want [Beta Gamma]", got)
	}

	page := h.SCIM.Scim(http.MethodGet, "/Groups?count=1&startIndex=2", nil, nil, nil)
	page.AssertOK()
	pageDoc := page.JSON[map[string]any]()
	if pageDoc["totalResults"] != float64(3) || pageDoc["itemsPerPage"] != float64(1) || pageDoc["startIndex"] != float64(2) {
		t.Errorf("the page = %v/%v/%v, want 3/1/2", pageDoc["totalResults"], pageDoc["itemsPerPage"], pageDoc["startIndex"])
	}

	bad := h.SCIM.Scim(http.MethodGet, "/Groups?filter="+url.QueryEscape(`members.value co "1"`), nil, nil, nil)
	assertScimErrorType(t, bad, http.StatusBadRequest, "invalidFilter")
	bad = h.SCIM.Scim(http.MethodGet, "/Groups?filter="+url.QueryEscape(`name eq "x"`), nil, nil, nil)
	assertScimErrorType(t, bad, http.StatusBadRequest, "invalidFilter")

	slim := h.SCIM.Scim(http.MethodGet, "/Groups?excludedAttributes=members", nil, nil, nil)
	slim.AssertOK()
	resources, _ := slim.JSON[map[string]any]()["Resources"].([]any)
	if len(resources) == 0 {
		t.Fatal("the slim list carries no resources")
	}
	first, _ := resources[0].(map[string]any)
	if _, ok := first["members"]; ok {
		t.Error("the slim resource still carries members")
	}

	search := h.SCIM.Scim(http.MethodPost, "/Groups/.search", map[string]any{
		"schemas": []string{identity.ScimSearchRequestSchema},
		"filter":  `displayName eq "Beta"`,
	}, nil, nil)
	search.AssertOK()
	searchResources, _ := search.JSON[map[string]any]()["Resources"].([]any)
	if len(searchResources) == 0 {
		t.Fatal("the search carries no resources")
	}
	found, _ := searchResources[0].(map[string]any)
	if scimString(found["id"]) != scimString(b["id"]) {
		t.Errorf("the search found %v, want the Beta group %v", found["id"], b["id"])
	}
}

// TestScimGroupsAFilterCannotProbeAccountsTheProviderDoesNotManage ports
// testAFilterCannotProbeAccountsTheProviderDoesNotManage: an account an
// administrator attached to a managed group by hand is invisible to the
// member filter, and the group document omits its members when one of them
// is unmanaged.
func TestScimGroupsAFilterCannotProbeAccountsTheProviderDoesNotManage(t *testing.T) {
	h, tenant, _, _, _ := scimGroupsTenant(t)

	outsider, _ := h.Student(t, "Out", "outsider@a.test")
	group := h.SCIM.CreateScimGroup("Nurses", nil)
	groupID := scimGroupsID(t, group)

	// An administrator put an unmanaged account into the managed group by hand.
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &auth.GroupUser{ID: outsider.ID, GroupID: groupID})
	}); err != nil {
		t.Fatalf("attaching the outsider to the group: %v", err)
	}

	outsiderID := strconv.FormatInt(outsider.ID, 10)
	found := h.SCIM.Scim(http.MethodGet, "/Groups?filter="+url.QueryEscape(`members.value eq "`+outsiderID+`"`), nil, nil, nil)
	found.AssertOK()
	if total := found.JSON[map[string]any]()["totalResults"]; total != float64(0) {
		t.Errorf("the filter totalResults = %v, want 0", total)
	}

	shown := h.SCIM.Scim(http.MethodGet, "/Groups/"+scimString(group["id"]), nil, nil, nil)
	shown.AssertOK()
	if _, ok := shown.JSON[map[string]any]()["members"]; ok {
		t.Error("the group document still carries members although one is unmanaged")
	}
}

// --- PUT and PATCH -------------------------------------------------------------

// TestScimGroupsPutReplacesNameAndMembersAndFiresTheMembershipEvents ports
// testPutReplacesNameAndMembersAndFiresTheMembershipEvents: the PUT replaces
// the name and the members, fires the membership events and records the
// change in the audit.
func TestScimGroupsPutReplacesNameAndMembersAndFiresTheMembershipEvents(t *testing.T) {
	h, tenant, _, ann, bob := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])

	group := h.SCIM.CreateScimGroup("Nurses", []string{annID})
	groupID := scimString(group["id"])
	oldMeta, _ := group["meta"].(map[string]any)
	oldVersion := scimString(oldMeta["version"])

	dispatched := eventtest.New(h.Client, eventtest.Only(auth.UserAddedToGroup{}, auth.UserRemovedFromGroup{}))

	res := h.SCIM.Scim(http.MethodPut, "/Groups/"+groupID,
		h.SCIM.GroupBody("Night nurses", []string{bobID}, map[string]any{"id": groupID}), nil, nil)
	res.AssertOK()
	doc := res.JSON[map[string]any]()

	if got := scimString(doc["displayName"]); got != "Night nurses" {
		t.Errorf("the displayName = %q, want Night nurses", got)
	}
	if got := scimGroupsMemberValues(doc); !slices.Equal(got, []string{bobID}) {
		t.Errorf("the member values = %v, want [%s]", got, bobID)
	}
	parsedID := scimGroupsID(t, group)
	if got := scimGroupMembers(t, h.Client, tenant, parsedID); !slices.Equal(got, []string{bobID}) {
		t.Errorf("the group's members = %v, want [%s]", got, bobID)
	}

	dispatched.AssertDispatchedTimes[auth.UserAddedToGroup](1)
	dispatched.AssertDispatchedTimes[auth.UserRemovedFromGroup](1)

	newMeta, _ := doc["meta"].(map[string]any)
	if scimString(newMeta["version"]) == oldVersion {
		t.Error("the meta.version did not change")
	}

	audit := scimAuditRow(t, h.Client, tenant, "scim.group_members_changed")
	if audit.Data == nil || audit.Data.V["added"] != float64(1) || audit.Data.V["removed"] != float64(1) {
		t.Errorf("the audit data = %v, want added 1 and removed 1", audit.Data)
	}
}

// TestScimGroupsPutWithoutMembersKeepsTheMembership ports
// testPutWithoutMembersKeepsTheMembership: a PUT whose document carries no
// members renames the group and keeps the membership.
func TestScimGroupsPutWithoutMembersKeepsTheMembership(t *testing.T) {
	h, tenant, _, ann, _ := scimGroupsTenant(t)
	annID := scimString(ann["id"])

	group := h.SCIM.CreateScimGroup("Nurses", []string{annID})
	groupID := scimString(group["id"])

	body := h.SCIM.GroupBody("Renamed", nil, nil)
	delete(body, "members")

	res := h.SCIM.Scim(http.MethodPut, "/Groups/"+groupID, body, nil, nil)
	res.AssertOK()

	parsedID := scimGroupsID(t, group)
	if got := scimGroupMembers(t, h.Client, tenant, parsedID); !slices.Equal(got, []string{annID}) {
		t.Errorf("the group's members = %v, want [%s]", got, annID)
	}
	name, _ := scimGroupRow(t, h.Client, tenant, parsedID)
	if name != "Renamed" {
		t.Errorf("the group name = %q, want Renamed", name)
	}
}

// TestScimGroupsPutWithAnEmptyMemberListEmptiesTheGroupButNotAdminAddedMembers
// ports testPutWithAnEmptyMemberListEmptiesTheGroupButNotAdminAddedMembers:
// an empty members list empties the group of the members this provider
// provisioned, but a member an administrator attached by hand stays.
func TestScimGroupsPutWithAnEmptyMemberListEmptiesTheGroupButNotAdminAddedMembers(t *testing.T) {
	h, tenant, _, ann, _ := scimGroupsTenant(t)
	annID := scimString(ann["id"])

	group := h.SCIM.CreateScimGroup("Nurses", []string{annID})
	groupID := scimGroupsID(t, group)

	outsider, _ := h.Student(t, "Out", "outsider@a.test")
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &auth.GroupUser{ID: outsider.ID, GroupID: groupID})
	}); err != nil {
		t.Fatalf("attaching the outsider to the group: %v", err)
	}

	res := h.SCIM.Scim(http.MethodPut, "/Groups/"+scimString(group["id"]),
		h.SCIM.GroupBody("Nurses", nil, nil), nil, nil)
	res.AssertOK()

	outsiderID := strconv.FormatInt(outsider.ID, 10)
	if got := scimGroupMembers(t, h.Client, tenant, groupID); !slices.Equal(got, []string{outsiderID}) {
		t.Errorf("the group's members = %v, want only the admin-added %s", got, outsiderID)
	}
}

// TestScimGroupsPutCannotChangeTheIdOrTakeANameInUse ports
// testPutCannotChangeTheIdOrTakeANameInUse: the id cannot change (the
// mutability error), the name and the externalId of another group conflict
// (the uniqueness error), and the group's own name in another case is fine.
func TestScimGroupsPutCannotChangeTheIdOrTakeANameInUse(t *testing.T) {
	h, _, _, _, _ := scimGroupsTenant(t)

	a := h.SCIM.CreateScimGroup("Alpha", nil)
	h.SCIM.CreateScimGroup("Beta", nil)
	aID := scimString(a["id"])

	res := h.SCIM.Scim(http.MethodPut, "/Groups/"+aID,
		h.SCIM.GroupBody("Alpha", nil, map[string]any{"id": "999999"}), nil, nil)
	assertScimErrorType(t, res, http.StatusBadRequest, "mutability")

	res = h.SCIM.Scim(http.MethodPut, "/Groups/"+aID, h.SCIM.GroupBody("beta", nil, nil), nil, nil)
	res.AssertStatus(http.StatusConflict)

	res = h.SCIM.Scim(http.MethodPut, "/Groups/"+aID,
		h.SCIM.GroupBody("Alpha", nil, map[string]any{"externalId": "g-Beta"}), nil, nil)
	res.AssertStatus(http.StatusConflict)

	// Its own name, other case.
	res = h.SCIM.Scim(http.MethodPut, "/Groups/"+aID, h.SCIM.GroupBody("alpha", nil, nil), nil, nil)
	res.AssertOK()
}

// TestScimGroupsPatchAsOktaAndEntraSendIt ports testPatchAsOktaAndEntraSendIt:
// the Okta member patches (the add with the value list, the remove with the
// value path) and the Entra ones (the capitalised ops, the remove by listing
// the members to remove, the rename without a path) all work.
func TestScimGroupsPatchAsOktaAndEntraSendIt(t *testing.T) {
	h, _, _, ann, bob := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])

	group := h.SCIM.CreateScimGroup("Nurses", nil)
	groupID := scimString(group["id"])
	parsedID := scimGroupsID(t, group)

	// Okta: add members.
	res := h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "add", "path": "members", "value": []any{
			map[string]any{"value": annID},
			map[string]any{"value": bobID},
		}},
	}), nil, nil)
	res.AssertOK()
	if got := scimGroupMembers(t, h.Client, h.Tenant, parsedID); !slices.Equal(got, []string{annID, bobID}) {
		t.Errorf("the members = %v, want [%s %s]", got, annID, bobID)
	}

	// Okta: remove one member by the value path.
	res = h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "remove", "path": `members[value eq "` + annID + `"]`},
	}), nil, nil)
	res.AssertOK()
	if got := scimGroupMembers(t, h.Client, h.Tenant, parsedID); !slices.Equal(got, []string{bobID}) {
		t.Errorf("the members = %v, want [%s]", got, bobID)
	}

	// Entra: capitalised ops, remove by listing the members to remove, rename
	// without a path.
	res = h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "Add", "path": "members", "value": []any{map[string]any{"value": annID}}},
	}), nil, nil)
	res.AssertOK()

	res = h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "Remove", "path": "members", "value": []any{map[string]any{"value": bobID}}},
		map[string]any{"op": "Replace", "value": map[string]any{"displayName": "Day nurses"}},
	}), nil, nil)
	res.AssertOK()
	doc := res.JSON[map[string]any]()
	if got := scimGroupMembers(t, h.Client, h.Tenant, parsedID); !slices.Equal(got, []string{annID}) {
		t.Errorf("the members = %v, want [%s]", got, annID)
	}
	if got := scimString(doc["displayName"]); got != "Day nurses" {
		t.Errorf("the displayName = %q, want Day nurses", got)
	}

	// Replace and remove all.
	res = h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "members", "value": []any{map[string]any{"value": bobID}}},
	}), nil, nil)
	res.AssertOK()
	if got := scimGroupMembers(t, h.Client, h.Tenant, parsedID); !slices.Equal(got, []string{bobID}) {
		t.Errorf("the members = %v, want [%s]", got, bobID)
	}

	res = h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "remove", "path": "members"},
	}), nil, nil)
	res.AssertOK()
	if got := scimGroupMembers(t, h.Client, h.Tenant, parsedID); len(got) != 0 {
		t.Errorf("the members = %v, want none", got)
	}
}

// TestScimGroupsAFailingPatchOperationChangesNothing ports
// testAFailingPatchOperationChangesNothing: when one operation of a patch
// fails, the whole patch is rolled back and the resource answers the created
// document.
func TestScimGroupsAFailingPatchOperationChangesNothing(t *testing.T) {
	h, _, _, ann, bob := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])

	group := h.SCIM.CreateScimGroup("Nurses", []string{annID})
	groupID := scimString(group["id"])

	res := h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "add", "path": "members", "value": []any{map[string]any{"value": bobID}}},
		map[string]any{"op": "replace", "path": "displayName", "value": "Changed"},
		map[string]any{"op": "add", "path": "members", "value": []any{map[string]any{"value": "99999"}}},
	}), nil, nil)
	assertScimErrorType(t, res, http.StatusBadRequest, "invalidValue")

	get := h.SCIM.Scim(http.MethodGet, "/Groups/"+groupID, nil, nil, nil)
	get.AssertOK()
	if !reflect.DeepEqual(group, get.JSON[map[string]any]()) {
		t.Errorf("the group document = %v, want the created one", get.JSON[map[string]any]())
	}

	parsedID := scimGroupsID(t, group)
	if got := scimGroupMembers(t, h.Client, h.Tenant, parsedID); !slices.Equal(got, []string{annID}) {
		t.Errorf("the members = %v, want [%s]", got, annID)
	}

	res = h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "remove", "path": `members[value eq "` + bobID + `"].x.y`},
	}), nil, nil)
	res.AssertStatus(http.StatusBadRequest)
}

// TestScimGroupsIfMatchGuardsGroupWritesAndAllowsTheMatchingDelete ports
// testIfMatchGuardsGroupWrites: the stale If-Match guards the PUT, the PATCH
// and the DELETE with the 412, and the matching one lets the delete through.
func TestScimGroupsIfMatchGuardsGroupWritesAndAllowsTheMatchingDelete(t *testing.T) {
	h, tenant, _, _, _ := scimGroupsTenant(t)

	group := h.SCIM.CreateScimGroup("Nurses", nil)
	groupID := scimString(group["id"])
	stale := map[string]string{"If-Match": `W/"000000000000000000dead"`}

	res := h.SCIM.Scim(http.MethodPut, "/Groups/"+groupID, h.SCIM.GroupBody("X", nil, nil), stale, nil)
	res.AssertStatus(http.StatusPreconditionFailed)

	res = h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID,
		h.SCIM.PatchBody([]any{map[string]any{"op": "replace", "path": "displayName", "value": "X"}}), stale, nil)
	res.AssertStatus(http.StatusPreconditionFailed)

	res = h.SCIM.Scim(http.MethodDelete, "/Groups/"+groupID, nil, stale, nil)
	res.AssertStatus(http.StatusPreconditionFailed)

	parsedID := scimGroupsID(t, group)
	name, _ := scimGroupRow(t, h.Client, tenant, parsedID)
	if name != "Nurses" {
		t.Errorf("the group name = %q, want Nurses", name)
	}

	meta, _ := group["meta"].(map[string]any)
	res = h.SCIM.Scim(http.MethodDelete, "/Groups/"+groupID, nil,
		map[string]string{"If-Match": scimString(meta["version"])}, nil)
	res.AssertStatus(http.StatusNoContent)
}

// --- delete ----------------------------------------------------------------------

// TestScimGroupsDeleteRemovesTheGroupButNotThePeople ports
// testDeleteRemovesTheGroupButNotThePeople: the delete soft-deletes the group
// and leaves the people; the name and the externalId can be used again.
func TestScimGroupsDeleteRemovesTheGroupButNotThePeople(t *testing.T) {
	h, tenant, _, ann, _ := scimGroupsTenant(t)
	annID := scimString(ann["id"])

	group := h.SCIM.CreateScimGroup("Nurses", []string{annID})
	groupID := scimString(group["id"])

	res := h.SCIM.Scim(http.MethodDelete, "/Groups/"+groupID, nil, nil, nil)
	res.AssertStatus(http.StatusNoContent)

	// The group row is soft-deleted, the people stay.
	parsedID := scimGroupsID(t, group)
	var trashed bool
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		row, err := model.Query[auth.Group]().WhereEq("id", parsedID).First(ctx)
		if err != nil {
			return err
		}
		trashed = row.DeletedAt != nil

		return nil
	}); err != nil {
		t.Fatalf("reading the group row: %v", err)
	}
	if !trashed {
		t.Error("the group row is not soft-deleted")
	}

	annUserID := scimGroupsID(t, ann)
	_, _, _, isActive, _, _ := scimUserRow(t, h.Client, tenant, annUserID)
	if !isActive {
		t.Error("the member is inactive after the group deletion, want it active")
	}

	// The group answers the 404 on the read and on a second delete.
	h.SCIM.Scim(http.MethodGet, "/Groups/"+groupID, nil, nil, nil).
		AssertStatus(http.StatusNotFound)
	h.SCIM.Scim(http.MethodDelete, "/Groups/"+groupID, nil, nil, nil).
		AssertStatus(http.StatusNotFound)

	// The list carries none of it, and the user's groups attribute is gone.
	list := h.SCIM.Scim(http.MethodGet, "/Groups", nil, nil, nil)
	list.AssertOK()
	if total := list.JSON[map[string]any]()["totalResults"]; total != float64(0) {
		t.Errorf("the list totalResults = %v, want 0", total)
	}
	userDoc := h.SCIM.Scim(http.MethodGet, "/Users/"+annID, nil, nil, nil)
	userDoc.AssertOK()
	if _, ok := userDoc.JSON[map[string]any]()["groups"]; ok {
		t.Error("the user representation still carries a groups attribute")
	}

	if got := scimAuditCount(t, h.Client, tenant, "scim.group_deleted"); got != 1 {
		t.Errorf("the scim.group_deleted audit rows = %d, want 1", got)
	}

	// The name and the externalId can be used again.
	h.SCIM.CreateScimGroup("Nurses", nil)
}

// TestScimGroupsADeprovisionedUserLeavesTheGroups ports
// testADeprovisionedUserLeavesTheGroups: the deactivation keeps the members
// (so a reactivation restores them), and the deprovisioned user leaves the
// groups.
func TestScimGroupsADeprovisionedUserLeavesTheGroups(t *testing.T) {
	h, _, _, ann, bob := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])

	group := h.SCIM.CreateScimGroup("Nurses", []string{annID, bobID})
	parsedID := scimGroupsID(t, group)

	// Deactivation keeps the members, so a reactivation restores them.
	res := h.SCIM.Scim(http.MethodPatch, "/Users/"+bobID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "active", "value": false},
	}), nil, nil)
	res.AssertOK()
	if got := scimGroupMembers(t, h.Client, h.Tenant, parsedID); !slices.Equal(got, []string{annID, bobID}) {
		t.Errorf("the members = %v, want [%s %s]", got, annID, bobID)
	}

	// The deprovisioned user leaves the groups.
	res = h.SCIM.Scim(http.MethodDelete, "/Users/"+annID, nil, nil, nil)
	res.AssertStatus(http.StatusNoContent)
	if got := scimGroupMembers(t, h.Client, h.Tenant, parsedID); !slices.Equal(got, []string{bobID}) {
		t.Errorf("the members = %v, want [%s]", got, bobID)
	}
}

// --- roles from groups -------------------------------------------------------------

// TestScimGroupsMembersOfAMappedGroupGetTheRoleWhileTheyAreMembers ports
// testMembersOfAMappedGroupGetTheRoleWhileTheyAreMembers: a member of a
// mapped group holds the mapped role for as long as they are a member; the
// grant and the revocation are audit rows.
func TestScimGroupsMembersOfAMappedGroupGetTheRoleWhileTheyAreMembers(t *testing.T) {
	h, tenant, _, ann, bob := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	bobID := scimString(bob["id"])
	annUserID := scimGroupsID(t, ann)
	bobUserID := scimGroupsID(t, bob)

	_, adminToken := h.Admin(t, "Admin", "admin@a.test")
	provider := scimFirstProvider(t, h, tenant)
	scimGroupsMapRoles(t, h, tenant, adminToken, provider.ID.String(), map[string]any{"Instructors": "tutor"})

	if got := scimUserRoles(t, h.Client, tenant, annUserID); !slices.Equal(got, []string{"student"}) {
		t.Errorf("ann's roles = %v, want [student]", got)
	}

	group := h.SCIM.CreateScimGroup("instructors", []string{annID})
	groupID := scimString(group["id"])

	if got := scimUserRoles(t, h.Client, tenant, annUserID); !slices.Equal(got, []string{"student", "tutor"}) {
		t.Errorf("ann's roles = %v, want [student tutor]", got)
	}
	if got := scimUserRoles(t, h.Client, tenant, bobUserID); !slices.Equal(got, []string{"student"}) {
		t.Errorf("bob's roles = %v, want [student]", got)
	}

	granted := scimAuditRow(t, h.Client, tenant, "role.granted_by_mapping")
	if granted.SubjectID == nil || *granted.SubjectID != annID {
		t.Errorf("the grant audit subject_id = %v, want %s", granted.SubjectID, annID)
	}
	if granted.Data == nil || scimString(granted.Data.V["role"]) != "tutor" {
		t.Errorf("the grant audit data = %v, want the tutor role", granted.Data)
	}

	// Adding a member grants the role.
	res := h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "add", "path": "members", "value": []any{map[string]any{"value": bobID}}},
	}), nil, nil)
	res.AssertOK()
	if got := scimUserRoles(t, h.Client, tenant, bobUserID); !slices.Contains(got, "tutor") {
		t.Errorf("bob's roles = %v, want tutor among them", got)
	}

	// Removing a member takes the role away.
	res = h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "remove", "path": `members[value eq "` + annID + `"]`},
	}), nil, nil)
	res.AssertOK()
	if got := scimUserRoles(t, h.Client, tenant, annUserID); !slices.Equal(got, []string{"student"}) {
		t.Errorf("ann's roles = %v, want [student]", got)
	}
	if got := scimAuditCount(t, h.Client, tenant, "role.revoked_by_mapping"); got != 1 {
		t.Errorf("the revocation audit rows = %d, want 1", got)
	}

	// Deleting the group takes the role away from the remaining members.
	res = h.SCIM.Scim(http.MethodDelete, "/Groups/"+groupID, nil, nil, nil)
	res.AssertStatus(http.StatusNoContent)
	if got := scimUserRoles(t, h.Client, tenant, bobUserID); !slices.Equal(got, []string{"student"}) {
		t.Errorf("bob's roles = %v, want [student]", got)
	}
}

// TestScimGroupsARoleThePersonAlreadyHadIsNeverTakenAway ports
// testARoleThePersonAlreadyHadIsNeverTakenAway: a role the person held before
// the mapping is never taken away when the group goes, and the mapping
// records nothing for it.
func TestScimGroupsARoleThePersonAlreadyHadIsNeverTakenAway(t *testing.T) {
	h, tenant, _, ann, _ := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	annUserID := scimGroupsID(t, ann)

	_, adminToken := h.Admin(t, "Admin", "admin@a.test")
	provider := scimFirstProvider(t, h, tenant)
	scimGroupsMapRoles(t, h, tenant, adminToken, provider.ID.String(), map[string]any{"Instructors": "tutor"})

	// ann already holds the role the mapping would grant.
	found := scimFindUser(t, h, tenant, annUserID)
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		return permissions.Assign(ctx, &found.User, "tutor")
	}); err != nil {
		t.Fatalf("assigning the tutor role: %v", err)
	}

	group := h.SCIM.CreateScimGroup("Instructors", []string{annID})
	groupID := scimString(group["id"])

	res := h.SCIM.Scim(http.MethodDelete, "/Groups/"+groupID, nil, nil, nil)
	res.AssertStatus(http.StatusNoContent)

	if got := scimUserRoles(t, h.Client, tenant, annUserID); !slices.Contains(got, "tutor") {
		t.Errorf("ann's roles = %v, want tutor among them", got)
	}
	granted := scimAuditCount(t, h.Client, tenant, "role.granted_by_mapping")
	revoked := scimAuditCount(t, h.Client, tenant, "role.revoked_by_mapping")
	if granted+revoked != 0 {
		t.Errorf("the mapping audit rows = %d granted + %d revoked, want none", granted, revoked)
	}
}

// TestScimGroupsRenamingAGroupMovesTheRoleWithTheMapping ports
// testRenamingAGroupMovesTheRoleWithTheMapping: renaming a group out of the
// mapping takes the role away, renaming it back grants it again.
func TestScimGroupsRenamingAGroupMovesTheRoleWithTheMapping(t *testing.T) {
	h, tenant, _, ann, _ := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	annUserID := scimGroupsID(t, ann)

	_, adminToken := h.Admin(t, "Admin", "admin@a.test")
	provider := scimFirstProvider(t, h, tenant)
	scimGroupsMapRoles(t, h, tenant, adminToken, provider.ID.String(), map[string]any{"Instructors": "tutor"})

	group := h.SCIM.CreateScimGroup("Instructors", []string{annID})
	groupID := scimString(group["id"])

	if got := scimUserRoles(t, h.Client, tenant, annUserID); !slices.Contains(got, "tutor") {
		t.Fatalf("ann's roles = %v, want tutor among them", got)
	}

	// Renaming the group out of the mapping takes the role away.
	res := h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "displayName", "value": "Staff"},
	}), nil, nil)
	res.AssertOK()
	if got := scimUserRoles(t, h.Client, tenant, annUserID); slices.Contains(got, "tutor") {
		t.Errorf("ann's roles = %v, want tutor taken away", got)
	}

	// Renaming it back grants it again.
	res = h.SCIM.Scim(http.MethodPatch, "/Groups/"+groupID, h.SCIM.PatchBody([]any{
		map[string]any{"op": "replace", "path": "displayName", "value": "instructors"},
	}), nil, nil)
	res.AssertOK()
	if got := scimUserRoles(t, h.Client, tenant, annUserID); !slices.Contains(got, "tutor") {
		t.Errorf("ann's roles = %v, want tutor granted again", got)
	}
}

// TestScimGroupsChangingTheMappingResyncsEverybodyAndAdminCanNeverBeMapped
// ports testChangingTheMappingResyncsEverybodyAndAdminCanNeverBeMapped: a
// mapping change resyncs every provisioned user, only student and tutor can
// be mapped, the group name cannot be empty, and the shown mapping is the
// stored one.
func TestScimGroupsChangingTheMappingResyncsEverybodyAndAdminCanNeverBeMapped(t *testing.T) {
	h, tenant, _, ann, _ := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	annUserID := scimGroupsID(t, ann)

	// The group exists before the mapping; the mapping change resyncs it.
	h.SCIM.CreateScimGroup("Instructors", []string{annID})
	if got := scimUserRoles(t, h.Client, tenant, annUserID); slices.Contains(got, "tutor") {
		t.Fatalf("ann's roles = %v, want no tutor before the mapping", got)
	}

	_, adminToken := h.Admin(t, "Admin", "admin@a.test")
	provider := scimFirstProvider(t, h, tenant)
	providerID := provider.ID.String()

	scimGroupsMapRoles(t, h, tenant, adminToken, providerID, map[string]any{"Instructors": "tutor"})
	if got := scimUserRoles(t, h.Client, tenant, annUserID); !slices.Contains(got, "tutor") {
		t.Errorf("ann's roles = %v, want tutor after the mapping", got)
	}

	scimGroupsMapRoles(t, h, tenant, adminToken, providerID, map[string]any{})
	if got := scimUserRoles(t, h.Client, tenant, annUserID); slices.Contains(got, "tutor") {
		t.Errorf("ann's roles = %v, want tutor taken away after the mapping was cleared", got)
	}

	// Only student and tutor can be mapped, and the group name cannot be empty.
	for _, role := range []any{"admin", "superadmin", "Student ", "", nil, []any{"x"}} {
		res := h.Client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+providerID, tenant.APIHost, adminToken, map[string]any{
			"scim": map[string]any{"group_roles": map[string]any{"Instructors": role}},
		}))
		res.AssertStatus(http.StatusUnprocessableEntity)
	}
	res := h.Client.Do(apiRequest(http.MethodPut, adminProviderBase+"/"+providerID, tenant.APIHost, adminToken, map[string]any{
		"scim": map[string]any{"group_roles": map[string]any{"": "tutor"}},
	}))
	res.AssertStatus(http.StatusUnprocessableEntity)

	if got := scimUserRoles(t, h.Client, tenant, annUserID); !slices.Equal(got, []string{"student"}) {
		t.Errorf("ann's roles = %v, want [student]", got)
	}

	show := h.Client.Do(apiRequest(http.MethodGet, adminProviderBase+"/"+providerID, tenant.APIHost, adminToken, nil))
	show.AssertOK()
	scimSection, _ := show.JSON[adminProviderData]().Data["scim"].(map[string]any)
	groupRoles, _ := scimSection["group_roles"].(map[string]any)
	if len(groupRoles) != 0 {
		t.Errorf("the shown group_roles = %v, want an empty object", groupRoles)
	}
}

// TestScimGroupsAnAdministratorKeepsTheirRolesWhateverTheMapping ports
// testAnAdministratorKeepsTheirRolesWhateverTheMapping: an administrator is
// never mapped; joining a mapped group leaves their roles alone.
func TestScimGroupsAnAdministratorKeepsTheirRolesWhateverTheMapping(t *testing.T) {
	h, tenant, _, ann, _ := scimGroupsTenant(t)
	annID := scimString(ann["id"])
	annUserID := scimGroupsID(t, ann)

	_, adminToken := h.Admin(t, "Admin", "admin@a.test")
	provider := scimFirstProvider(t, h, tenant)
	scimGroupsMapRoles(t, h, tenant, adminToken, provider.ID.String(), map[string]any{"Instructors": "tutor"})

	// ann is an administrator on top of her student role.
	found := scimFindUser(t, h, tenant, annUserID)
	if err := tenancy.Run(h.Client.Context(), tenant, func(ctx context.Context) error {
		return permissions.Assign(ctx, &found.User, "admin")
	}); err != nil {
		t.Fatalf("assigning the admin role: %v", err)
	}

	res := h.SCIM.Scim(http.MethodPost, "/Groups", h.SCIM.GroupBody("Instructors", []string{annID}, nil), nil, nil)
	res.AssertStatus(http.StatusCreated)

	if got := scimUserRoles(t, h.Client, tenant, annUserID); !slices.Equal(got, []string{"admin", "student"}) {
		t.Errorf("ann's roles = %v, want [admin student] and no tutor", got)
	}
}