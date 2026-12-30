package identity_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/model"

	"app/auth"
	"app/identity"
	"app/tenancy"
	"app/tenancy/tenancytest"
	identitytest "app/identity/testing"
)

// This file is the 1:1 port of the PHP ScimIsolationTest
// (api/packages/identity/tests/Feature/ScimIsolationTest.php, 5 methods). A
// tenant is one database chosen by host, so a user, group, token or provider
// of tenant A does not exist at tenant B; what is proven here is that inside
// one tenant a token reaches exactly its own provider's resources, that no
// other kind of credential reaches the routes, and that the routes are all
// covered (a new SCIM route must be added to the list or the test fails).
//
// The harness (identitytest.New) is the Go counterpart of the PHP TestCase:
// it seeds the permissions and the roles, stores a fresh Passport key pair and
// creates the personal access client, so the SCIM token service and the admin
// endpoints issue tokens the way the PHP application does.

var (
	// scimRouteParamRegexp matches a registered route parameter segment such
	// as "/{id}", the PHP '#/\{[^}]+\}#'.
	scimRouteParamRegexp = regexp.MustCompile(`/\{[^}]+\}`)
	// scimRouteTailRegexp matches the trailing segment of an exercised path
	// that stands for a route parameter — an id, the literal "User" or a
	// schema urn — the PHP '#/(?:\d+|User|urn:.*)$#'.
	scimRouteTailRegexp = regexp.MustCompile(`/(?:\d+|User|urn:.*)$`)
)

// scimIsolationCall is one SCIM route call the isolation tests exercise.
type scimIsolationCall struct {
	method string
	path   string
	body   any
}

// scimIsolationRoutes answers the SCIM route calls the PHP ScimIsolationTest's
// routes() helper lists: the five discovery endpoints and the seven Users
// endpoints, and — when groupID is not empty — the seven Groups endpoints.
func scimIsolationRoutes(h *identitytest.Harness, userID, groupID string) []scimIsolationCall {
	calls := []scimIsolationCall{
		{http.MethodGet, "/ServiceProviderConfig", nil},
		{http.MethodGet, "/ResourceTypes", nil},
		{http.MethodGet, "/ResourceTypes/User", nil},
		{http.MethodGet, "/Schemas", nil},
		{http.MethodGet, "/Schemas/" + identity.ScimUserSchema, nil},
		{http.MethodGet, "/Users", nil},
		{http.MethodPost, "/Users", h.SCIM.UserBody("new@example.com", nil)},
		{http.MethodPost, "/Users/.search", map[string]any{"schemas": []string{identity.ScimSearchRequestSchema}}},
		{http.MethodGet, "/Users/" + userID, nil},
		{http.MethodPut, "/Users/" + userID, h.SCIM.UserBody("", nil)},
		{http.MethodPatch, "/Users/" + userID, h.SCIM.PatchBody([]any{map[string]any{"op": "replace", "path": "active", "value": false}})},
		{http.MethodDelete, "/Users/" + userID, nil},
	}

	if groupID != "" {
		calls = append(calls,
			scimIsolationCall{http.MethodGet, "/Groups", nil},
			scimIsolationCall{http.MethodPost, "/Groups", map[string]any{"schemas": []string{identity.ScimGroupSchema}, "displayName": "G"}},
			scimIsolationCall{http.MethodPost, "/Groups/.search", map[string]any{"schemas": []string{identity.ScimSearchRequestSchema}}},
			scimIsolationCall{http.MethodGet, "/Groups/" + groupID, nil},
			scimIsolationCall{http.MethodPut, "/Groups/" + groupID, map[string]any{"schemas": []string{identity.ScimGroupSchema}, "displayName": "G"}},
			scimIsolationCall{http.MethodPatch, "/Groups/" + groupID, h.SCIM.PatchBody([]any{map[string]any{"op": "replace", "path": "displayName", "value": "H"}})},
			scimIsolationCall{http.MethodDelete, "/Groups/" + groupID, nil},
		)
	}

	return calls
}

// scimBareRequest answers a SCIM request that carries no credential at all,
// the PHP test's $this->call without an Authorization header. It mirrors the
// harness runner's request — the SCIM media types and the tenant host — minus
// the bearer token.
func scimBareRequest(h *identitytest.Harness, method, path string, body any) *http.Request {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}

		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, identitytest.ScimBase+path, reader)
	request.Host = h.Tenant.APIHost
	request.Header.Set("Accept", "application/scim+json")
	if body != nil {
		request.Header.Set("Content-Type", "application/scim+json")
	}

	return request
}

// scimNormalizeRouteList de-duplicates and sorts a list of "METHOD path"
// entries, the PHP collect(...)->unique()->sort()->values().
func scimNormalizeRouteList(list []string) []string {
	seen := make(map[string]bool, len(list))
	out := make([]string, 0, len(list))
	for _, entry := range list {
		if !seen[entry] {
			seen[entry] = true
			out = append(out, entry)
		}
	}

	sort.Strings(out)

	return out
}

// TestScimEveryRegisteredScimRouteIsExercisedHere ports
// testEveryRegisteredScimRouteIsExercisedHere: every SCIM route the
// application registers is exercised by the routes() list above, so a new
// SCIM route that is not added to the list fails this test.
func TestScimEveryRegisteredScimRouteIsExercisedHere(t *testing.T) {
	h, _ := scimAuthTenant(t)

	app := laravel.ServicesOf[*laravel.App](h.Client.Context())

	var registered []string
	for _, route := range app.Routes() {
		if !strings.HasPrefix(route.URI, "/api/scim/v2") {
			continue
		}

		uri := scimRouteParamRegexp.ReplaceAllString(strings.TrimPrefix(route.URI, "/api/scim/v2"), "/{x}")
		for _, method := range route.Methods {
			if method == http.MethodHead {
				continue
			}

			registered = append(registered, method+" "+uri)
		}
	}

	var covered []string
	for _, call := range scimIsolationRoutes(h, "1", "1") {
		covered = append(covered, call.method+" "+scimRouteTailRegexp.ReplaceAllString(call.path, "/{x}"))
	}

	registered = scimNormalizeRouteList(registered)
	covered = scimNormalizeRouteList(covered)

	if !slices.Equal(registered, covered) {
		t.Errorf("the registered SCIM routes and the exercised routes differ:\nregistered: %v\ncovered:    %v", registered, covered)
	}
}

// TestScimNoCredentialMeansNoAccessToAnyRoute ports
// testNoCredentialMeansNoAccessToAnyRoute: a garbage token and no token at
// all are refused with the 401 on every SCIM route, and the routes leave the
// provisioned user, group and external ids untouched.
func TestScimNoCredentialMeansNoAccessToAnyRoute(t *testing.T) {
	h, a := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	user := h.SCIM.CreateScimUser("", nil)
	userID := scimString(user["id"])
	group := h.SCIM.CreateScimGroup("Nurses", []string{userID})
	groupID := scimString(group["id"])

	garbage := "ulams_pat_garbage"
	for _, call := range scimIsolationRoutes(h, userID, groupID) {
		// A garbage token is not a token: the 401.
		res := h.SCIM.Scim(call.method, call.path, call.body, nil, &garbage)
		res.AssertStatus(http.StatusUnauthorized)

		// No credential at all: the 401 in the SCIM error format.
		res = h.Client.Do(scimBareRequest(h, call.method, call.path, call.body))
		res.AssertStatus(http.StatusUnauthorized)
		res.AssertJSONPath("status", "401")
	}

	// The user is untouched: the original email and still active.
	userIDInt, err := strconv.ParseInt(userID, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id: %v", err)
	}

	var scimUser *auth.User
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		var err error
		scimUser, err = identity.FindUser(ctx, userIDInt)
		return err
	}); err != nil {
		t.Fatalf("reading the user: %v", err)
	}
	if scimUser == nil || scimUser.Email == nil || *scimUser.Email != "ada@example.com" {
		t.Errorf("the user's email = %v, want ada@example.com", scimUser.Email)
	}
	if scimUser != nil && !scimUser.IsActive {
		t.Error("the user is inactive, want active")
	}

	// The group is untouched.
	groupIDInt, err := strconv.ParseInt(groupID, 10, 64)
	if err != nil {
		t.Fatalf("parsing the group id: %v", err)
	}

	var groupRow auth.Group
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		found, err := model.Query[auth.Group]().WhereEq("id", groupIDInt).First(ctx)
		groupRow = found
		return err
	}); err != nil {
		t.Fatalf("reading the group: %v", err)
	}
	if groupRow.Name != "Nurses" {
		t.Errorf("the group's name = %q, want Nurses", groupRow.Name)
	}

	// The two external ids are untouched.
	if count := scimExternalIdCount(t, h.Client, a); count != 2 {
		t.Errorf("the external id count = %d, want 2", count)
	}
}

// TestScimNoOtherKindOfTokenReachesAnyRoute ports
// testNoOtherKindOfTokenReachesAnyRoute: a personal access token of the cli,
// ci or agent kind and a login token are refused with the 403 on every SCIM
// route, and the routes leave the provisioned data untouched.
func TestScimNoOtherKindOfTokenReachesAnyRoute(t *testing.T) {
	h, a := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	user := h.SCIM.CreateScimUser("", nil)
	userID := scimString(user["id"])
	group := h.SCIM.CreateScimGroup("Nurses", []string{userID})
	groupID := scimString(group["id"])

	admin, adminToken := h.Admin(t, "Alice", "alice@a.test")
	tokens := []string{
		issueKindToken(t, h.Client, a, &admin, auth.ApiTokenKindCli),
		issueKindToken(t, h.Client, a, &admin, auth.ApiTokenKindCi),
		issueKindToken(t, h.Client, a, &admin, auth.ApiTokenKindAgent),
		adminToken,
	}

	for _, secret := range tokens {
		for _, call := range scimIsolationRoutes(h, userID, groupID) {
			res := h.SCIM.Scim(call.method, call.path, call.body, nil, &secret)
			res.AssertStatus(http.StatusForbidden)
		}
	}

	if count := scimExternalIdCount(t, h.Client, a); count != 2 {
		t.Errorf("the external id count = %d, want 2", count)
	}

	var deactivated int
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		var err error
		deactivated, err = model.Query[identity.IdentityAudit]().WhereEq("action", "scim.user_deactivated").Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the deactivations: %v", err)
	}
	if deactivated != 0 {
		t.Errorf("the scim.user_deactivated audit count = %d, want 0", deactivated)
	}
}

// TestScimATokenReachesOnlyItsOwnProvidersResources ports
// testATokenReachesOnlyItsOwnProvidersResources: inside one tenant a token
// reaches exactly its own provider's resources — another provider's token
// cannot read, replace, patch or delete them, cannot list them and cannot
// take one of them as a group member.
func TestScimATokenReachesOnlyItsOwnProvidersResources(t *testing.T) {
	h, a := scimAuthTenant(t)
	providerA := h.SCIM.ScimProvider(t)
	providerB := h.ProviderWith(t, "other", func(p *identity.IdentityProvider) {
		p.Name = "Other"
	})

	tokenA := h.SCIM.ScimToken(providerA, "")
	tokenB := h.SCIM.ScimToken(providerB, "")

	created := h.SCIM.Scim(http.MethodPost, "/Users", h.SCIM.UserBody("", nil), nil, &tokenA)
	created.AssertStatus(http.StatusCreated)
	userID := scimString(created.JSON[map[string]any]()["id"])

	createdGroup := h.SCIM.Scim(http.MethodPost, "/Groups", h.SCIM.GroupBody("Nurses", []string{userID}, nil), nil, &tokenA)
	createdGroup.AssertStatus(http.StatusCreated)
	groupID := scimString(createdGroup.JSON[map[string]any]()["id"])

	// Provider B cannot reach provider A's group.
	for _, call := range []scimIsolationCall{
		{http.MethodGet, "/Groups/" + groupID, nil},
		{http.MethodPut, "/Groups/" + groupID, h.SCIM.GroupBody("Hacked", nil, nil)},
		{http.MethodPatch, "/Groups/" + groupID, h.SCIM.PatchBody([]any{map[string]any{"op": "replace", "path": "displayName", "value": "Hacked"}})},
		{http.MethodDelete, "/Groups/" + groupID, nil},
	} {
		res := h.SCIM.Scim(call.method, call.path, call.body, nil, &tokenB)
		res.AssertStatus(http.StatusNotFound)
	}

	// The group is still named Nurses.
	groupIDInt, err := strconv.ParseInt(groupID, 10, 64)
	if err != nil {
		t.Fatalf("parsing the group id: %v", err)
	}

	var groupRow auth.Group
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		found, err := model.Query[auth.Group]().WhereEq("id", groupIDInt).First(ctx)
		groupRow = found
		return err
	}); err != nil {
		t.Fatalf("reading the group: %v", err)
	}
	if groupRow.Name != "Nurses" {
		t.Errorf("the group's name = %q, want Nurses", groupRow.Name)
	}

	// Provider B's group list is empty.
	listB := h.SCIM.Scim(http.MethodGet, "/Groups", nil, nil, &tokenB)
	listB.AssertOK()
	listB.AssertJSONPath("totalResults", 0)

	// A group of provider B cannot take a user of provider A as a member.
	spies := h.SCIM.Scim(http.MethodPost, "/Groups", h.SCIM.GroupBody("Spies", []string{userID}, nil), nil, &tokenB)
	assertScimErrorType(t, spies, http.StatusBadRequest, "invalidValue")

	// Provider B cannot reach provider A's user.
	for _, call := range []scimIsolationCall{
		{http.MethodGet, "/Users/" + userID, nil},
		{http.MethodPut, "/Users/" + userID, h.SCIM.UserBody("", nil)},
		{http.MethodPatch, "/Users/" + userID, h.SCIM.PatchBody([]any{map[string]any{"op": "replace", "path": "active", "value": false}})},
		{http.MethodDelete, "/Users/" + userID, nil},
	} {
		res := h.SCIM.Scim(call.method, call.path, call.body, nil, &tokenB)
		res.AssertStatus(http.StatusNotFound)
	}

	// The user is still active.
	userIDInt, err := strconv.ParseInt(userID, 10, 64)
	if err != nil {
		t.Fatalf("parsing the user id: %v", err)
	}

	var scimUser *auth.User
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		var err error
		scimUser, err = identity.FindUser(ctx, userIDInt)
		return err
	}); err != nil {
		t.Fatalf("reading the user: %v", err)
	}
	if scimUser == nil || !scimUser.IsActive {
		t.Error("the user is inactive, want active")
	}

	// Provider A's external ids are not tombstoned.
	var externalIDs []identity.ExternalId
	if err := tenancy.Run(h.Client.Context(), a, func(ctx context.Context) error {
		var err error
		externalIDs, err = model.Query[identity.ExternalId]().WhereEq("provider_id", providerA.ID).Get(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the external ids: %v", err)
	}
	for _, ext := range externalIDs {
		if ext.DeletedAt != nil {
			t.Errorf("an external id of provider A is tombstoned: %v", ext.DeletedAt)
		}
	}

	// Provider B's user list is empty, provider A's carries the one user.
	listB = h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &tokenB)
	listB.AssertOK()
	listB.AssertJSONPath("totalResults", 0)

	listA := h.SCIM.Scim(http.MethodGet, "/Users", nil, nil, &tokenA)
	listA.AssertOK()
	listA.AssertJSONPath("totalResults", 1)
}

// TestScimTheServiceUserIsNotInTheAdminUserList ports
// testTheServiceUserIsNotInTheAdminUserList: the passwordless service user
// the SCIM token service creates is hidden from the administrator's user
// list, while an ordinary student is listed.
func TestScimTheServiceUserIsNotInTheAdminUserList(t *testing.T) {
	h, _ := scimAuthTenant(t)
	provider := h.SCIM.ScimProvider(t)
	h.SCIM.ScimToken(provider, "")

	_, adminToken := h.Admin(t, "Alice", "alice@a.test")
	h.Student(t, "Student", "visible@example.com")

	res := h.Client.Do(apiRequest(http.MethodGet, "/api/admin/users?per_page=100", tenancytest.HostA, adminToken, nil))
	res.AssertOK()

	body := res.JSON[map[string]any]()
	rows, _ := body["data"].([]any)

	emails := make([]string, 0, len(rows))
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		emails = append(emails, scimString(row["email"]))
	}

	foundVisible := false
	for _, email := range emails {
		switch email {
		case "visible@example.com":
			foundVisible = true
		case "scim+acme@identity.invalid":
			t.Error("the admin user list carries the service user")
		}
	}

	if !foundVisible {
		t.Errorf("the admin user list does not carry visible@example.com: %v", emails)
	}
}