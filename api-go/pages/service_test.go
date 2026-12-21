package pages_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/contracts"
	"app/models"
	"app/pages"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The service tests call the service functions directly with the test
// client's context inside tenancy.Run (the skill, section 4): the endpoints
// come with the handlers task, and the service is the package's surface
// until then. The last test proves the contracts.Pages interface the
// course-builder package will consume resolves to the provided
// implementation and its four methods work through it.

// createAuthor creates a user in tenant and returns it: the pages table's
// author_id is a foreign key to the users table, so every page needs a real
// author.
func createAuthor(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) models.User {
	t.Helper()

	var author models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		author = models.User{Name: "Alice", Email: strPtr("alice@a.test")}

		return model.Create(ctx, &author)
	}); err != nil {
		t.Fatalf("creating the author: %v", err)
	}

	return author
}

// createPage stores a page in tenant and returns it; the setup helper the
// tests build their fixtures with.
func createPage(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, author models.User, slug, title, content string, active bool) pages.Page {
	t.Helper()

	var page pages.Page
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		page = pages.Page{Slug: slug, Title: title, AuthorID: author.ID, Content: content, Active: active}

		return model.Create(ctx, &page)
	}); err != nil {
		t.Fatalf("creating the page %q: %v", slug, err)
	}

	return page
}

func TestSearchPagesReturnsEveryPageOrderedByIdPaginated(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	author := createAuthor(t, client, a)

	first := createPage(t, client, a, author, "about-us", "About us", "first", true)
	second := createPage(t, client, a, author, "imprint", "Imprint", "second", true)
	// The front list's active filter is dropped by core allQuery, so the
	// inactive page comes back too (the parity the task names).
	third := createPage(t, client, a, author, "draft", "Draft", "third", false)

	var result *pagination.Paginator[pages.Page]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = pages.SearchPages(ctx, pagination.Page{Number: 1, Size: 10})

		return err
	}); err != nil {
		t.Fatalf("SearchPages: %v", err)
	}

	if result.Total() != 3 {
		t.Errorf("SearchPages total = %d, want 3", result.Total())
	}
	items := result.Items()
	if len(items) != 3 {
		t.Fatalf("SearchPages answered %d items, want 3", len(items))
	}
	if items[0].ID != first.ID || items[1].ID != second.ID || items[2].ID != third.ID {
		t.Errorf("SearchPages order = %d/%d/%d, want %d/%d/%d (id ascending)", items[0].ID, items[1].ID, items[2].ID, first.ID, second.ID, third.ID)
	}
	if items[2].Active {
		t.Error("the inactive page came back active")
	}

	// The pagination holds: a page size of 2 answers two items of a total
	// of three.
	var small *pagination.Paginator[pages.Page]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		small, err = pages.SearchPages(ctx, pagination.Page{Number: 1, Size: 2})

		return err
	}); err != nil {
		t.Fatalf("SearchPages with size 2: %v", err)
	}
	if len(small.Items()) != 2 || small.Total() != 3 || small.LastPage() != 2 {
		t.Errorf("SearchPages with size 2 = %d items of %d (%d pages), want 2 of 3 (2 pages)", len(small.Items()), small.Total(), small.LastPage())
	}
}

func TestListPagesFiltersSortsAndPaginates(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	author := createAuthor(t, client, a)

	other := models.User{Name: "Bob", Email: strPtr("bob@a.test")}
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &other)
	}); err != nil {
		t.Fatalf("creating the other author: %v", err)
	}

	first := createPage(t, client, a, author, "about-us", "About us", "c1", true)
	second := createPage(t, client, a, author, "imprint", "The imprint", "c2", true)
	third := createPage(t, client, a, other, "about-the-school", "School", "c3", true)

	// Title LIKE %value%: the partial match answers the "About us" title.
	// The LIKE is case-sensitive, the way PHP's LIKE is on Postgres, so
	// the pattern carries the column's case.
	title := "About"
	var byTitle *pagination.Paginator[pages.Page]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		byTitle, err = pages.ListPages(ctx, pagination.Page{Number: 1, Size: 10}, &title, nil, nil, "", "")

		return err
	}); err != nil {
		t.Fatalf("ListPages by title: %v", err)
	}
	if byTitle.Total() != 1 {
		t.Errorf("ListPages by title = %d pages, want 1", byTitle.Total())
	}

	// Slug LIKE %value%: the partial match answers the two "about" slugs.
	slug := "about"
	var bySlug *pagination.Paginator[pages.Page]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		bySlug, err = pages.ListPages(ctx, pagination.Page{Number: 1, Size: 10}, nil, &slug, nil, "", "")

		return err
	}); err != nil {
		t.Fatalf("ListPages by slug: %v", err)
	}
	if bySlug.Total() != 2 {
		t.Errorf("ListPages by slug = %d pages, want 2", bySlug.Total())
	}

	// author_id equal: only the first author's pages.
	authorID := author.ID
	var byAuthor *pagination.Paginator[pages.Page]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		byAuthor, err = pages.ListPages(ctx, pagination.Page{Number: 1, Size: 10}, nil, nil, &authorID, "", "")

		return err
	}); err != nil {
		t.Fatalf("ListPages by author: %v", err)
	}
	if byAuthor.Total() != 2 {
		t.Errorf("ListPages by author = %d pages, want 2", byAuthor.Total())
	}
	for _, page := range byAuthor.Items() {
		if page.AuthorID != author.ID {
			t.Errorf("ListPages by author answered a page of author %d, want %d", page.AuthorID, author.ID)
		}
	}

	// Sorting by the given column and direction.
	var asc *pagination.Paginator[pages.Page]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		asc, err = pages.ListPages(ctx, pagination.Page{Number: 1, Size: 10}, nil, nil, nil, "title", "asc")

		return err
	}); err != nil {
		t.Fatalf("ListPages by title asc: %v", err)
	}
	titles := make([]string, 0, 3)
	for _, page := range asc.Items() {
		titles = append(titles, page.Title)
	}
	if !slices.IsSorted(titles) {
		t.Errorf("ListPages by title asc = %v, want sorted titles", titles)
	}

	var desc *pagination.Paginator[pages.Page]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		desc, err = pages.ListPages(ctx, pagination.Page{Number: 1, Size: 10}, nil, nil, nil, "title", "desc")

		return err
	}); err != nil {
		t.Fatalf("ListPages by title desc: %v", err)
	}
	descTitles := make([]string, 0, 3)
	for _, page := range desc.Items() {
		descTitles = append(descTitles, page.Title)
	}
	reversed := slices.Clone(titles)
	slices.Reverse(reversed)
	if !slices.Equal(descTitles, reversed) {
		t.Errorf("ListPages by title desc = %v, want the reversed titles %v", descTitles, reversed)
	}

	// An empty orderBy means no ORDER BY at all: every page still comes
	// back, as a set.
	var unsorted *pagination.Paginator[pages.Page]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		unsorted, err = pages.ListPages(ctx, pagination.Page{Number: 1, Size: 10}, nil, nil, nil, "", "")

		return err
	}); err != nil {
		t.Fatalf("ListPages without an order: %v", err)
	}
	if unsorted.Total() != 3 || len(unsorted.Items()) != 3 {
		t.Fatalf("ListPages without an order = %d of %d items, want all 3", len(unsorted.Items()), unsorted.Total())
	}
	unsortedIDs := make([]int64, 0, 3)
	for _, page := range unsorted.Items() {
		unsortedIDs = append(unsortedIDs, page.ID)
	}
	wantIDs := []int64{first.ID, second.ID, third.ID}
	slices.Sort(unsortedIDs)
	slices.Sort(wantIDs)
	if !slices.Equal(unsortedIDs, wantIDs) {
		t.Errorf("ListPages without an order answered %v, want every page %v", unsortedIDs, wantIDs)
	}
}

func TestGetBySlugAndGetByIDFindThePage(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	author := createAuthor(t, client, a)
	page := createPage(t, client, a, author, "about-us", "About us", "content", true)

	var bySlug pages.Page
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		bySlug, err = pages.GetBySlug(ctx, "about-us")

		return err
	}); err != nil {
		t.Fatalf("GetBySlug: %v", err)
	}
	if bySlug.ID != page.ID || bySlug.Title != "About us" {
		t.Errorf("GetBySlug = %d/%q, want %d/%q", bySlug.ID, bySlug.Title, page.ID, "About us")
	}

	var byID pages.Page
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		byID, err = pages.GetByID(ctx, page.ID)

		return err
	}); err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if byID.ID != page.ID || byID.Slug != "about-us" {
		t.Errorf("GetByID = %d/%q, want %d/%q", byID.ID, byID.Slug, page.ID, "about-us")
	}

	// A missing slug answers a *db.NotFoundError.
	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := pages.GetBySlug(ctx, "no-such-page")

		return err
	})
	var notFound *db.NotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("GetBySlug with a missing slug = %v, want *db.NotFoundError", err)
	}
}

func TestInsertPageStoresThePage(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	author := createAuthor(t, client, a)

	var created pages.Page
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		created, err = pages.InsertPage(ctx, "about-us", "About us", "# About us", author.ID, false)

		return err
	}); err != nil {
		t.Fatalf("InsertPage: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("InsertPage did not set the page id")
	}

	var found pages.Page
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = pages.GetByID(ctx, created.ID)

		return err
	}); err != nil {
		t.Fatalf("reading the page back: %v", err)
	}
	if found.Slug != "about-us" || found.Title != "About us" || found.Content != "# About us" {
		t.Errorf("the stored page = %q/%q/%q, want about-us/About us/# About us", found.Slug, found.Title, found.Content)
	}
	if found.AuthorID != author.ID {
		t.Errorf("the stored page's author_id = %d, want %d", found.AuthorID, author.ID)
	}
	if found.Active {
		t.Error("the stored page's active = true, want false")
	}
}

func TestUpdatePageWritesOnlyTheNotNilFields(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	author := createAuthor(t, client, a)
	page := createPage(t, client, a, author, "about-us", "About us", "content", true)

	title := "New title"
	updated, err := func() (pages.Page, error) {
		var out pages.Page
		err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			out, err = pages.UpdatePage(ctx, page.ID, contracts.PageUpdate{Title: &title})

			return err
		})

		return out, err
	}()
	if err != nil {
		t.Fatalf("UpdatePage: %v", err)
	}
	if updated.Title != "New title" {
		t.Errorf("the updated page's title = %q, want %q", updated.Title, "New title")
	}

	// Only the non-nil fields are written: slug, content, author_id and
	// active keep their values.
	var found pages.Page
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = pages.GetByID(ctx, page.ID)

		return err
	}); err != nil {
		t.Fatalf("reading the page back: %v", err)
	}
	if found.Slug != "about-us" || found.Content != "content" || found.AuthorID != author.ID || !found.Active {
		t.Errorf("the untouched fields = %q/%q/%d/%v, want about-us/content/%d/true", found.Slug, found.Content, found.AuthorID, found.Active, author.ID)
	}

	// A missing id answers a *db.NotFoundError.
	err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := pages.UpdatePage(ctx, 9223372036854775807, contracts.PageUpdate{Title: &title})

		return err
	})
	var notFound *db.NotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("UpdatePage with a missing id = %v, want *db.NotFoundError", err)
	}
}

func TestDeletePageDeletesTheRow(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	author := createAuthor(t, client, a)
	page := createPage(t, client, a, author, "about-us", "About us", "content", true)

	var deleted bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		deleted, err = pages.DeletePage(ctx, page.ID)

		return err
	}); err != nil {
		t.Fatalf("DeletePage: %v", err)
	}
	if !deleted {
		t.Error("DeletePage = false, want true")
	}

	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[pages.Page]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the pages: %v", err)
	}
	if count != 0 {
		t.Errorf("the database holds %d pages, want 0", count)
	}

	// A missing id answers false, not an error.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		deleted, err = pages.DeletePage(ctx, page.ID)

		return err
	}); err != nil {
		t.Fatalf("DeletePage with a missing id: %v", err)
	}
	if deleted {
		t.Error("DeletePage with a missing id = true, want false")
	}
}

func TestThePagesContractWorksThroughTheInterface(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	author := createAuthor(t, client, a)

	// The pages package provides the contracts.Pages implementation in its
	// Register; the course-builder package will read it back with
	// contracts.Use exactly like this test does.
	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		pagesContract, err := contracts.Use[contracts.Pages](ctx)
		if err != nil {
			return err
		}

		created, err := pagesContract.InsertPage(ctx, "about-us", "About us", "# About us", author.ID, true)
		if err != nil {
			return err
		}
		if created.ID == 0 || created.Slug != "about-us" || created.Title != "About us" || created.Content != "# About us" || !created.Active {
			t.Errorf("InsertPage through the contract = %+v, want the created page", created)
		}

		found, err := pagesContract.GetBySlug(ctx, "about-us")
		if err != nil {
			return err
		}
		if found.ID != created.ID {
			t.Errorf("GetBySlug through the contract = %d, want %d", found.ID, created.ID)
		}

		title := "New title"
		updated, err := pagesContract.UpdatePage(ctx, created.ID, contracts.PageUpdate{Title: &title})
		if err != nil {
			return err
		}
		if updated.Title != "New title" || updated.Slug != "about-us" {
			t.Errorf("UpdatePage through the contract = %+v, want the new title on the same page", updated)
		}

		deleted, err := pagesContract.DeletePage(ctx, created.ID)
		if err != nil {
			return err
		}
		if !deleted {
			t.Error("DeletePage through the contract = false, want true")
		}

		// A missing slug answers a not-found error through the contract.
		_, err = pagesContract.GetBySlug(ctx, "about-us")

		return err
	})
	var notFound *db.NotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("GetBySlug after the delete = %v, want *db.NotFoundError", err)
	}
}