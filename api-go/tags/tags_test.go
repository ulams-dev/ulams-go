package tags_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"go.laravel.com/model"

	"app/tags"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The feature tests port api/packages/tags/tests/API/TagsApiTest.php over
// HTTP: the seven tests that do not depend on the permission seeder (the
// student and tutor role tests come with the seeder task). The tenants run
// on separate databases the tenancytest helper provisions; the handlers
// carry no tenancy code, the Identify middleware binds the database.

// TestAUserCanCreateATag ports TagsApiTest::testTagsInsert: an admin user
// holding tags_create creates a tag and the answer carries it under data.
func TestAUserCanCreateATag(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	t.Setenv("ULAMS_TAGS_TAG_MODEL_MAP", `{"test":"test"}`)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/tags", tenancytest.HostA, token, map[string]any{
		"model_type": "test",
		"model_id":   1,
		"tags":       []map[string]any{{"title": "test"}},
	}))
	created.AssertOK()
	created.AssertJSONPath("success", true)
	created.AssertJSONPath("message", "Tag created successfully")
	created.AssertJSONCount("data", 1)
	created.AssertJSONPath("data.0.title", "test")
	created.AssertJSONPath("data.0.morphable_type", "test")
	created.AssertJSONPath("data.0.morphable_id", 1)
}

// TestTagsIndexIsPublic ports TagsApiTest::testTagsIndex: the list endpoint
// answers 200 without a token, and the title query parameter filters the
// answer the way the repository's only searchable field does.
func TestTagsIndexIsPublic(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	createTag(t, client, a, "public tag", "test", 1)
	createTag(t, client, a, "other tag", "test", 2)

	list := client.Do(apiRequest(http.MethodGet, "/api/tags", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("message", "Tags fetched successfully")
	list.AssertJSONCount("data", 2)

	filtered := client.Do(apiRequest(http.MethodGet, "/api/tags?title=public+tag", tenancytest.HostA, "", nil))
	filtered.AssertOK()
	filtered.AssertJSONCount("data", 1)
	filtered.AssertJSONPath("data.0.title", "public tag")
}

// TestTagShow ports TagsApiTest::testTagShow: a created tag reads back
// through the admin show endpoint.
func TestTagShow(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	t.Setenv("ULAMS_TAGS_TAG_MODEL_MAP", `{"test":"test"}`)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/tags", tenancytest.HostA, token, map[string]any{
		"model_type": "test",
		"model_id":   1,
		"tags":       []map[string]any{{"title": "shown"}},
	}))
	created.AssertOK()
	tagID := created.JSON[tagsEnvelope]().Data[0].ID

	show := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/"+strconv.FormatInt(tagID, 10), tenancytest.HostA, token, nil))
	show.AssertOK()
	show.AssertJSONPath("message", "Tag fetched successfully")
	show.AssertJSONPath("data.id", tagID)
	show.AssertJSONPath("data.title", "shown")
}

// TestATagCanBeDestroyed ports TagsApiTest::testTagDestroy: two created
// tags delete by id and the answer carries an empty data array.
func TestATagCanBeDestroyed(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	t.Setenv("ULAMS_TAGS_TAG_MODEL_MAP", `{"test":"test"}`)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/tags", tenancytest.HostA, token, map[string]any{
		"model_type": "test",
		"model_id":   1,
		"tags":       []map[string]any{{"title": "first"}, {"title": "second"}},
	}))
	created.AssertOK()

	ids := make([]int64, 0, 2)
	for _, tag := range created.JSON[tagsEnvelope]().Data {
		ids = append(ids, tag.ID)
	}

	destroyed := client.Do(apiRequest(http.MethodDelete, "/api/admin/tags", tenancytest.HostA, token, map[string]any{
		"tags": ids,
	}))
	destroyed.AssertOK()
	destroyed.AssertJSONPath("message", "Tags deleted successfully")
	destroyed.AssertJSONCount("data", 0)

	if n := countTags(t, client, a); n != 0 {
		t.Errorf("the database holds %d tags, want 0", n)
	}
}

// TestTagsUniqueIsPublicAndDistinct ports TagsApiTest::testTagsUnique: the
// public unique endpoint answers 200 with each distinct title once.
func TestTagsUniqueIsPublicAndDistinct(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	createTag(t, client, a, "go", "test", 1)
	createTag(t, client, a, "go", "test", 2) // the same title twice
	createTag(t, client, a, "rust", "test", 3)

	unique := client.Do(apiRequest(http.MethodGet, "/api/tags/unique", tenancytest.HostA, "", nil))
	unique.AssertOK()
	unique.AssertJSONPath("success", true)
	unique.AssertJSONPath("message", "Tags unique fetched successfully")
	unique.AssertJSONCount("data", 2)

	seen := map[string]bool{}
	for _, item := range unique.JSON[titleEnvelope]().Data {
		if seen[item.Title] {
			t.Errorf("the unique list carries the title %q twice", item.Title)
		}
		seen[item.Title] = true
	}
}

// TestAdminUniqueListsDistinctTitles ports TagsApiTest::testTagsUniqueAdmin:
// the admin unique endpoint answers 200 with each distinct title once for a
// user holding tags_list.
func TestAdminUniqueListsDistinctTitles(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	createTag(t, client, a, "go", "test", 1)
	createTag(t, client, a, "go", "test", 2)

	unique := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/unique", tenancytest.HostA, token, nil))
	unique.AssertOK()
	unique.AssertJSONCount("data", 1)
	unique.AssertJSONPath("data.0.title", "go")
}

// TestAdminRoutesRequireAuthentication ports
// TagsApiTest::testAdminRoutesRequireAuthentication: all four admin routes
// answer 401 without a token, the database keeps the pre-existing tag and
// gains no "guest" tag.
func TestAdminRoutesRequireAuthentication(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	tag := createTag(t, client, a, "existing", "test", 1)

	unique := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/unique", tenancytest.HostA, "", nil))
	unique.AssertUnauthorized()

	show := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/"+strconv.FormatInt(tag.ID, 10), tenancytest.HostA, "", nil))
	show.AssertUnauthorized()

	create := client.Do(apiRequest(http.MethodPost, "/api/admin/tags", tenancytest.HostA, "", map[string]any{
		"model_type": "test",
		"model_id":   1,
		"tags":       []map[string]any{{"title": "guest"}},
	}))
	create.AssertUnauthorized()

	destroy := client.Do(apiRequest(http.MethodDelete, "/api/admin/tags", tenancytest.HostA, "", map[string]any{
		"tags": []int64{tag.ID},
	}))
	destroy.AssertUnauthorized()

	// The database keeps the pre-existing tag and gains no "guest" tag.
	var kept, guests int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		kept, err = model.Query[tags.Tag]().WhereEq("id", tag.ID).Count(ctx)
		if err != nil {
			return err
		}

		guests, err = model.Query[tags.Tag]().WhereEq("title", "guest").Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the tags: %v", err)
	}
	if kept != 1 {
		t.Errorf("the database holds %d rows for the pre-existing tag, want 1", kept)
	}
	if guests != 0 {
		t.Errorf("the database holds %d guest tags, want 0", guests)
	}
}

// TestAdminRoutesWithoutAPermissionAreForbidden proves the permission
// checks the PHP policies carry: a user without the permission gets the 403
// the denied policy answers, on every admin route.
func TestAdminRoutesWithoutAPermissionAreForbidden(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")
	tag := createTag(t, client, a, "existing", "test", 1)

	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")

	unique := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/unique", tenancytest.HostA, other, nil))
	unique.AssertForbidden()
	unique.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	show := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/"+strconv.FormatInt(tag.ID, 10), tenancytest.HostA, other, nil))
	show.AssertForbidden()

	create := client.Do(apiRequest(http.MethodPost, "/api/admin/tags", tenancytest.HostA, other, map[string]any{
		"model_type": "test",
		"model_id":   1,
		"tags":       []map[string]any{{"title": "student"}},
	}))
	create.AssertForbidden()

	destroy := client.Do(apiRequest(http.MethodDelete, "/api/admin/tags", tenancytest.HostA, other, map[string]any{
		"tags": []int64{tag.ID},
	}))
	destroy.AssertForbidden()

	// The token-bearing user still reaches the handler.
	allowed := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/unique", tenancytest.HostA, token, nil))
	allowed.AssertOK()
}

// TestTagsInsertValidatesItsInput proves a failed validation answers the 422
// the PHP exception handler renders: the message and the errors keyed by
// field.
func TestTagsInsertValidatesItsInput(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	invalid := client.Do(apiRequest(http.MethodPost, "/api/admin/tags", tenancytest.HostA, token, map[string]any{
		"model_id": 1,
		"tags":     []map[string]any{{"title": "no model type"}},
	}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.model_type", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestDestroyAnswersNotFoundForAnUnknownId proves deleting an unknown id
// answers the 404 the PHP controller answers for a falsy delete result.
func TestDestroyAnswersNotFoundForAnUnknownId(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	destroyed := client.Do(apiRequest(http.MethodDelete, "/api/admin/tags", tenancytest.HostA, token, map[string]any{
		"tags": []int64{9999},
	}))
	destroyed.AssertNotFound()
	destroyed.AssertJSONPath("success", false)
	destroyed.AssertJSONPath("message", "Tag not found")
}

// TestShowAnswersNotFoundForAnUnknownId proves an unknown id answers 404:
// the route binding the PHP application performs first.
func TestShowAnswersNotFoundForAnUnknownId(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	show := client.Do(apiRequest(http.MethodGet, "/api/admin/tags/9999", tenancytest.HostA, token, nil))
	show.AssertNotFound()
}
