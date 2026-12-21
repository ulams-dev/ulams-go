package pages_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/models"
	"app/pages"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The feature tests port the five PHPUnit test files of
// api/packages/pages/tests/Api (21 test methods) over HTTP, plus the
// permission test the Go suite adds on top. The tenants run on separate
// databases the tenancytest helper provisions; the handlers carry no
// tenancy code, the Identify middleware binds the database. The fixture
// helpers the service tests use (createAuthor, createPage) live in
// service_test.go in this same package.

// createPageAt stores a page in tenant with an explicit created_at and
// returns it: the PHP list test sets created_at explicitly to sort by it,
// and the framework preserves an explicitly set timestamp.
func createPageAt(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, author models.User, slug, title, content string, active bool, createdAt time.Time) pages.Page {
	t.Helper()

	var page pages.Page
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		page = pages.Page{Slug: slug, Title: title, AuthorID: author.ID, Content: content, Active: active, CreatedAt: &createdAt}

		return model.Create(ctx, &page)
	}); err != nil {
		t.Fatalf("creating the page %q: %v", slug, err)
	}

	return page
}

// countPagesBySlug counts the tenant's pages carrying the slug.
func countPagesBySlug(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, slug string) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[pages.Page]().WhereEq("slug", slug).Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the pages: %v", err)
	}

	return count
}

// readPage reads a page back from tenant's database.
func readPage(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, id int64) pages.Page {
	t.Helper()

	var page pages.Page
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		page, err = pages.GetByID(ctx, id)

		return err
	}); err != nil {
		t.Fatalf("reading the page back: %v", err)
	}

	return page
}

// TestAdminCanCreateAPage ports PagesCreateTest::testAdminCanCreatePage: an
// admin holding page_create creates an inactive page and the answer carries
// it under data with the 201 the PHP sendResponseForResource uses; the
// inactive page's front read answers the 403 the readFront policy answers
// and the admin read by id answers 200.
func TestAdminCanCreateAPage(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/pages", tenancytest.HostA, token, map[string]any{
		"slug":    "about-us",
		"title":   "About us",
		"content": "# About us",
		"active":  false,
	}))
	created.AssertCreated()
	created.AssertJSONPath("success", true)
	created.AssertJSONPath("message", "page created successfully")
	created.AssertJSONPath("data.title", "About us")
	created.AssertJSONPath("data.slug", "about-us")
	created.AssertJSONPath("data.author_id", admin.ID)
	created.AssertJSONPath("data.active", false)

	pageID := created.JSON[pageEnvelope]().Data.ID

	// The inactive page's front read answers the 403 the readFront policy
	// answers.
	front := client.Do(apiRequest(http.MethodGet, "/api/pages/about-us", tenancytest.HostA, "", nil))
	front.AssertForbidden()
	front.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	// The admin read by id answers 200.
	read := client.Do(apiRequest(http.MethodGet, "/api/admin/pages/"+strconv.FormatInt(pageID, 10), tenancytest.HostA, token, nil))
	read.AssertOK()
	read.AssertJSONPath("data.id", pageID)
}

// TestCreateWithoutTitleAnswers422 ports
// PagesCreateTest::testAdminCannotCreatePageWithoutTitle: the create
// without a title answers the 422 the PHP exception handler renders, and
// the page was not created — the front read answers 404.
func TestCreateWithoutTitleAnswers422(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	invalid := client.Do(apiRequest(http.MethodPost, "/api/admin/pages", tenancytest.HostA, token, map[string]any{
		"slug":    "about-us",
		"content": "# About us",
	}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.title", func(messages []string) bool {
		return len(messages) > 0
	})

	front := client.Do(apiRequest(http.MethodGet, "/api/pages/about-us", tenancytest.HostA, "", nil))
	front.AssertNotFound()
}

// TestCreateWithoutContentAnswers422 ports
// PagesCreateTest::testAdminCannotCreatePageWithoutContent.
func TestCreateWithoutContentAnswers422(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	invalid := client.Do(apiRequest(http.MethodPost, "/api/admin/pages", tenancytest.HostA, token, map[string]any{
		"slug":  "about-us",
		"title": "About us",
	}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.content", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestDuplicateSlugAnswers422 ports
// PagesCreateTest::testAdminCannotCreateDuplicatePage: the create contract
// documents a 409 for a duplicate slug, but the unique:pages validation
// rejects the duplicate first (parity).
func TestDuplicateSlugAnswers422(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	duplicate := client.Do(apiRequest(http.MethodPost, "/api/admin/pages", tenancytest.HostA, token, map[string]any{
		"slug":    "about-us",
		"title":   "About us",
		"content": "# About us",
	}))
	duplicate.AssertUnprocessable()
	duplicate.AssertJSONPathWhere("errors.slug", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestGuestCannotCreateAPage ports PagesCreateTest::testGuestCannotCreatePage.
func TestGuestCannotCreateAPage(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	guest := client.Do(apiRequest(http.MethodPost, "/api/admin/pages", tenancytest.HostA, "", map[string]any{
		"slug":    "about-us",
		"title":   "About us",
		"content": "# About us",
	}))
	guest.AssertUnauthorized()
}

// TestAdminCanDeleteAnExistingPage ports
// PagesDeleteTest::testAdminCanDeleteExistingPage: the admin delete answers
// 200 with data true and the copy-paste message "page updated successfully"
// the PHP controller carries, and the row is gone.
func TestAdminCanDeleteAnExistingPage(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	page := createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	deleted := client.Do(apiRequest(http.MethodDelete, "/api/admin/pages/"+strconv.FormatInt(page.ID, 10), tenancytest.HostA, token, nil))
	deleted.AssertOK()
	deleted.AssertJSONPath("success", true)
	deleted.AssertJSONPath("message", "page updated successfully")
	deleted.AssertJSONPath("data", true)

	if n := countPagesBySlug(t, client, a, "about-us"); n != 0 {
		t.Errorf("the database holds %d pages with the slug, want 0", n)
	}
}

// TestDeleteMissingPageAnswers404 ports
// PagesDeleteTest::testAdminCannotDeleteMissingPage: the PHP request's
// authorize() runs findOrFail first, so a missing id answers 404.
func TestDeleteMissingPageAnswers404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	deleted := client.Do(apiRequest(http.MethodDelete, "/api/admin/pages/999999", tenancytest.HostA, token, nil))
	deleted.AssertNotFound()
}

// TestGuestCannotDeleteAPage ports
// PagesDeleteTest::testGuestCannotDeleteExistingPage.
func TestGuestCannotDeleteAPage(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, _, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	page := createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	guest := client.Do(apiRequest(http.MethodDelete, "/api/admin/pages/"+strconv.FormatInt(page.ID, 10), tenancytest.HostA, "", nil))
	guest.AssertUnauthorized()
}

// TestAdminCanListEmpty ports PagesListTest::testAdminCanListEmpty: the
// admin empty list answers the envelope success/data/meta/message with
// count 0.
func TestAdminCanListEmpty(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/pages", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("message", "pages list retrieved successfully")
	list.AssertJSONCount("data", 0)

	envelope := list.JSON[listEnvelope]()
	if envelope.Meta.Total != 0 {
		t.Errorf("meta.total = %d, want 0", envelope.Meta.Total)
	}
}

// TestAdminCanList ports PagesListTest::testAdminCanList: the admin list of
// 10 pages answers every page under data.
func TestAdminCanList(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	for i := range 10 {
		createPage(t, client, a, admin, "page-"+strconv.Itoa(i), "Page "+strconv.Itoa(i), "# Page", true)
	}

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/pages", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONCount("data", 10)

	envelope := list.JSON[listEnvelope]()
	if envelope.Meta.Total != 10 {
		t.Errorf("meta.total = %d, want 10", envelope.Meta.Total)
	}

	// The first created page is among the items: the PHP test asserts the
	// fragment of pagesArr[0], and without an order_by the order is the
	// database's.
	found := false
	for _, item := range envelope.Data {
		if item.Slug == "page-0" && item.Title == "Page 0" {
			found = true
		}
	}
	if !found {
		t.Error("the first created page is not among the list items")
	}
}

// TestAdminListFiltersAndSorts ports
// PagesListTest::testListWithFiltersAndSorts: the title and slug LIKE
// filters and the sorting by title, created_at, author_id, slug and id,
// ASC and DESC.
func TestAdminListFiltersAndSorts(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	userOne := createUser(t, client, a, "User One", "one@a.test")
	userTwo := createUser(t, client, a, "User Two", "two@a.test")

	now := time.Now()
	pageOne := createPageAt(t, client, a, userOne, "one-page", "One Page", "c1", true, now.AddDate(0, 0, -1))
	pageTwo := createPageAt(t, client, a, userTwo, "two-page", "Two Page", "c2", true, now)

	// The title filter: LIKE %One% answers the "One Page" title.
	byTitle := client.Do(apiRequest(http.MethodGet, "/api/admin/pages?title=One", tenancytest.HostA, token, nil))
	byTitle.AssertOK()
	byTitle.AssertJSONCount("data", 1)
	byTitle.AssertJSONPath("data.0.id", pageOne.ID)

	// The slug filter: LIKE %one% answers the "one-page" slug.
	bySlug := client.Do(apiRequest(http.MethodGet, "/api/admin/pages?slug=one", tenancytest.HostA, token, nil))
	bySlug.AssertOK()
	bySlug.AssertJSONCount("data", 1)
	bySlug.AssertJSONPath("data.0.id", pageOne.ID)

	// The sorting: every column the PHP test sorts by, ASC and DESC.
	sortTests := []struct {
		orderBy string
		order   string
		first   int64
		second  int64
	}{
		{"title", "ASC", pageOne.ID, pageTwo.ID},
		{"created_at", "DESC", pageTwo.ID, pageOne.ID},
		{"created_at", "ASC", pageOne.ID, pageTwo.ID},
		{"title", "DESC", pageTwo.ID, pageOne.ID},
		{"author_id", "ASC", pageOne.ID, pageTwo.ID},
		{"author_id", "DESC", pageTwo.ID, pageOne.ID},
		{"slug", "ASC", pageOne.ID, pageTwo.ID},
		{"slug", "DESC", pageTwo.ID, pageOne.ID},
		{"id", "ASC", pageOne.ID, pageTwo.ID},
		{"id", "DESC", pageTwo.ID, pageOne.ID},
	}
	for _, sortTest := range sortTests {
		sorted := client.Do(apiRequest(http.MethodGet, "/api/admin/pages?order_by="+sortTest.orderBy+"&order="+sortTest.order, tenancytest.HostA, token, nil))
		sorted.AssertOK()
		sorted.AssertJSONCount("data", 2)
		sorted.AssertJSONPath("data.0.id", sortTest.first)
		sorted.AssertJSONPath("data.1.id", sortTest.second)
	}
}

// TestAnonymousFrontListEmpty ports
// PagesListTest::testAnonymousCanListEmpty: the anonymous front list of an
// empty tenant answers the envelope with count 0.
func TestAnonymousFrontListEmpty(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	list := client.Do(apiRequest(http.MethodGet, "/api/pages", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("message", "pages list retrieved successfully")
	list.AssertJSONCount("data", 0)
}

// TestAnonymousFrontList ports PagesListTest::testAnonymousCanList: the
// anonymous front list of 10 active pages answers every page, ordered by id
// ascending.
func TestAnonymousFrontList(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, _, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	for i := range 10 {
		createPage(t, client, a, admin, "page-"+strconv.Itoa(i), "Page "+strconv.Itoa(i), "# Page", true)
	}

	list := client.Do(apiRequest(http.MethodGet, "/api/pages", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONCount("data", 10)

	envelope := list.JSON[listEnvelope]()
	if envelope.Meta.Total != 10 {
		t.Errorf("meta.total = %d, want 10", envelope.Meta.Total)
	}
	if len(envelope.Data) == 0 || envelope.Data[0].Slug != "page-0" {
		t.Errorf("the first item = %v, want the first created page", envelope.Data)
	}
}

// TestFrontReadAnswersThePage ports
// PagesReadTest::testCanReadExisting: the front read by slug answers 200
// with the page under data.
func TestFrontReadAnswersThePage(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, _, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	page := createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	read := client.Do(apiRequest(http.MethodGet, "/api/pages/about-us", tenancytest.HostA, "", nil))
	read.AssertOK()
	read.AssertJSONPath("success", true)
	read.AssertJSONPath("message", "page fetched successfully")
	read.AssertJSONPath("data.id", page.ID)
	read.AssertJSONPath("data.title", "About us")
	read.AssertJSONPath("data.slug", "about-us")
	read.AssertJSONPath("data.author_id", admin.ID)
	read.AssertJSONPath("data.content", "# About us")
	read.AssertJSONPath("data.active", true)
}

// TestFrontReadMissingSlugAnswers404 ports
// PagesReadTest::testCannotFindMissing.
func TestFrontReadMissingSlugAnswers404(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	read := client.Do(apiRequest(http.MethodGet, "/api/pages/non-existing-page", tenancytest.HostA, "", nil))
	read.AssertNotFound()
}

// TestAdminReadAnswersThePage ports
// PagesReadTest::testAdminCanReadExistingById: the admin read by id answers
// 200 with the page under data.
func TestAdminReadAnswersThePage(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	page := createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	read := client.Do(apiRequest(http.MethodGet, "/api/admin/pages/"+strconv.FormatInt(page.ID, 10), tenancytest.HostA, token, nil))
	read.AssertOK()
	read.AssertJSONPath("success", true)
	read.AssertJSONPath("message", "page fetched successfully")
	read.AssertJSONPath("data.id", page.ID)
	read.AssertJSONPath("data.title", "About us")
	read.AssertJSONPath("data.slug", "about-us")
	read.AssertJSONPath("data.author_id", admin.ID)
	read.AssertJSONPath("data.content", "# About us")
	read.AssertJSONPath("data.active", true)
}

// TestAdminCanUpdateATitleAndContent ports
// PagesUpdateTest::testAdminCanUpdateExistingPage: the update writes the
// title and the content and the answer carries the updated page.
func TestAdminCanUpdateATitleAndContent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	page := createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/pages/"+strconv.FormatInt(page.ID, 10), tenancytest.HostA, token, map[string]any{
		"title":   "New title",
		"content": "# New content",
	}))
	updated.AssertOK()
	updated.AssertJSONPath("message", "page updated successfully")
	updated.AssertJSONPath("data.title", "New title")
	updated.AssertJSONPath("data.content", "# New content")

	found := readPage(t, client, a, page.ID)
	if found.Title != "New title" || found.Content != "# New content" {
		t.Errorf("the stored page = %q/%q, want New title/# New content", found.Title, found.Content)
	}
}

// TestUpdateContentOnlyLeavesTheTitle ports
// PagesUpdateTest::testAdminCanUpdateExistingPageWithMissingTitle: the
// update without a title writes the content and leaves the title alone.
func TestUpdateContentOnlyLeavesTheTitle(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	page := createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/pages/"+strconv.FormatInt(page.ID, 10), tenancytest.HostA, token, map[string]any{
		"content": "# New content",
	}))
	updated.AssertOK()

	found := readPage(t, client, a, page.ID)
	if found.Title != "About us" {
		t.Errorf("the stored page's title = %q, want About us", found.Title)
	}
	if found.Content != "# New content" {
		t.Errorf("the stored page's content = %q, want # New content", found.Content)
	}
}

// TestUpdateTitleOnlyLeavesTheContent ports
// PagesUpdateTest::testAdminCanUpdateExistingPageWithMissingContent: the
// update without content writes the title and leaves the content alone.
func TestUpdateTitleOnlyLeavesTheContent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	page := createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/pages/"+strconv.FormatInt(page.ID, 10), tenancytest.HostA, token, map[string]any{
		"title": "New title",
	}))
	updated.AssertOK()

	found := readPage(t, client, a, page.ID)
	if found.Title != "New title" {
		t.Errorf("the stored page's title = %q, want New title", found.Title)
	}
	if found.Content != "# About us" {
		t.Errorf("the stored page's content = %q, want # About us", found.Content)
	}
}

// TestUpdateMissingPageAnswers404 ports
// PagesUpdateTest::testAdminCannotUpdateMissingPage.
func TestUpdateMissingPageAnswers404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/pages/99999999", tenancytest.HostA, token, map[string]any{
		"title":   "New title",
		"content": "# New content",
	}))
	updated.AssertNotFound()
}

// TestGuestCannotUpdateAPage ports
// PagesUpdateTest::testGuestCannotUpdateExistingPage: the guest answers 401
// and the page is unchanged.
func TestGuestCannotUpdateAPage(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, _, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	page := createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	guest := client.Do(apiRequest(http.MethodPatch, "/api/admin/pages/"+strconv.FormatInt(page.ID, 10), tenancytest.HostA, "", map[string]any{
		"title":   "New title",
		"content": "# New content",
	}))
	guest.AssertUnauthorized()

	found := readPage(t, client, a, page.ID)
	if found.Title != "About us" || found.Content != "# About us" {
		t.Errorf("the stored page = %q/%q, want About us/# About us", found.Title, found.Content)
	}
}

// TestAdminRoutesWithoutAPermissionAreForbidden proves the permission
// checks the PHP policies carry: a user without the permission gets the 403
// the denied policy answers on all five admin routes.
func TestAdminRoutesWithoutAPermissionAreForbidden(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	admin, token, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")
	page := createPage(t, client, a, admin, "about-us", "About us", "# About us", true)

	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	id := "/api/admin/pages/" + strconv.FormatInt(page.ID, 10)

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/pages", tenancytest.HostA, other, nil))
	list.AssertForbidden()
	list.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	read := client.Do(apiRequest(http.MethodGet, id, tenancytest.HostA, other, nil))
	read.AssertForbidden()

	create := client.Do(apiRequest(http.MethodPost, "/api/admin/pages", tenancytest.HostA, other, map[string]any{
		"slug":    "imprint",
		"title":   "Imprint",
		"content": "# Imprint",
	}))
	create.AssertForbidden()

	update := client.Do(apiRequest(http.MethodPatch, id, tenancytest.HostA, other, map[string]any{
		"title": "New title",
	}))
	update.AssertForbidden()

	destroy := client.Do(apiRequest(http.MethodDelete, id, tenancytest.HostA, other, nil))
	destroy.AssertForbidden()

	// The token-bearing user still reaches the handler.
	allowed := client.Do(apiRequest(http.MethodGet, "/api/admin/pages", tenancytest.HostA, token, nil))
	allowed.AssertOK()
}