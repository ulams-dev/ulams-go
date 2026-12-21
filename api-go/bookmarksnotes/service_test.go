package bookmarksnotes_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/bookmarksnotes"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The service tests call the service functions directly with the test
// client's context inside tenancy.Run (the skill, section 4): the
// endpoints come with the handlers task, and the service is the package's
// surface until then. The PHP package has no service-level PHPUnit tests;
// these prove the service layer the task names.

// createUserNamed creates a user with the given name and email in tenant
// and returns it; the bookmarks table's user_id foreign key needs a real
// user, and the criteria tests need more than one.
func createUserNamed(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user %s: %v", email, err)
	}

	return user
}

// seedBookmark stores a bookmark in tenant through the service and returns
// it; the setup helper the list tests build their fixtures with.
func seedBookmark(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, owner models.User, value *string, bookmarkableType string, bookmarkableID int64) bookmarksnotes.Bookmark {
	t.Helper()

	var bookmark bookmarksnotes.Bookmark
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		bookmark, err = bookmarksnotes.StoreBookmark(ctx, owner.ID, value, bookmarkableType, bookmarkableID)

		return err
	}); err != nil {
		t.Fatalf("creating the bookmark %s %d: %v", bookmarkableType, bookmarkableID, err)
	}

	return bookmark
}

// idsOf returns the ids of the bookmark items, sorted, so a test can
// compare the rows a list answered as a set.
func idsOf(items []bookmarksnotes.Bookmark) []int64 {
	ids := idsInOrder(items)
	slices.Sort(ids)

	return ids
}

// idsInOrder returns the ids of the bookmark items in the order the list
// answered them, for the ordering tests.
func idsInOrder(items []bookmarksnotes.Bookmark) []int64 {
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}

	return ids
}

func TestCreateBookmarkStoresABookmark(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)

	value := "a useful lesson"
	created := seedBookmark(t, client, a, owner, &value, "topic", 7)
	if created.ID == 0 {
		t.Fatal("StoreBookmark did not set the bookmark id")
	}

	// The row reads back with the columns the service wrote: the value,
	// the owner and the bookmarkable pair.
	var found bookmarksnotes.Bookmark
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[bookmarksnotes.Bookmark]().Find(ctx, created.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the bookmark back: %v", err)
	}
	if found.Value == nil || *found.Value != value {
		t.Errorf("the bookmark's value = %v, want %q", found.Value, value)
	}
	if found.UserID != owner.ID {
		t.Errorf("the bookmark's user_id = %d, want %d", found.UserID, owner.ID)
	}
	if found.BookmarkableType != "topic" || found.BookmarkableID != 7 {
		t.Errorf("the bookmark's bookmarkable = %s %d, want topic 7", found.BookmarkableType, found.BookmarkableID)
	}

	// A class name is stored as its alias, the way the PHP model's
	// MorphType cast canonicalises on write, and a nil value round-trips
	// as null: a plain bookmark, not a note.
	classNamed := seedBookmark(t, client, a, owner, nil, `Ulams\Courses\Models\Topic`, 9)
	if classNamed.BookmarkableType != "topic" {
		t.Errorf("the class-named bookmark's type = %q, want the alias %q", classNamed.BookmarkableType, "topic")
	}
	if classNamed.Value != nil {
		t.Errorf("the valueless bookmark's value = %q, want null", *classNamed.Value)
	}
}

func TestUpdateBookmarkChangesValueAndUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)
	other := createUserNamed(t, client, a, "Bob", "bob@a.test")

	bookmark := seedBookmark(t, client, a, owner, strPtr("old value"), "topic", 7)

	// The update writes the value and resets the owner, the way the PHP
	// UpdateBookmarkDto does: the learner path resets user_id to the
	// current user, the admin path sets it from the request.
	newValue := "new value"
	var updated bookmarksnotes.Bookmark
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		updated, err = bookmarksnotes.ModifyBookmark(ctx, bookmark.ID, other.ID, &newValue, "course", 5)
		return err
	}); err != nil {
		t.Fatalf("ModifyBookmark: %v", err)
	}

	if updated.Value == nil || *updated.Value != newValue {
		t.Errorf("the updated bookmark's value = %v, want %q", updated.Value, newValue)
	}
	if updated.UserID != other.ID {
		t.Errorf("the updated bookmark's user_id = %d, want %d", updated.UserID, other.ID)
	}
	if updated.BookmarkableType != "course" || updated.BookmarkableID != 5 {
		t.Errorf("the updated bookmark's bookmarkable = %s %d, want course 5", updated.BookmarkableType, updated.BookmarkableID)
	}

	// The row in the database carries the change.
	var found bookmarksnotes.Bookmark
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[bookmarksnotes.Bookmark]().Find(ctx, bookmark.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the bookmark back: %v", err)
	}
	if found.Value == nil || *found.Value != newValue || found.UserID != other.ID {
		t.Errorf("the stored bookmark = %v of user %d, want %q of user %d", found.Value, found.UserID, newValue, other.ID)
	}
	if found.BookmarkableType != "course" || found.BookmarkableID != 5 {
		t.Errorf("the stored bookmark's bookmarkable = %s %d, want course 5", found.BookmarkableType, found.BookmarkableID)
	}

	// A missing id answers the 404 the PHP findOrFail raises.
	var missingErr error
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, missingErr = bookmarksnotes.ModifyBookmark(ctx, 999999, other.ID, &newValue, "course", 5)
		return nil
	}); err != nil {
		t.Fatalf("running the missing-id update: %v", err)
	}
	var notFound *db.NotFoundError
	if !errors.As(missingErr, &notFound) {
		t.Fatalf("ModifyBookmark with a missing id = %v, want *db.NotFoundError", missingErr)
	}
}

func TestDeleteBookmarkRemovesTheRow(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)

	bookmark := seedBookmark(t, client, a, owner, strPtr("doomed"), "topic", 7)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return bookmarksnotes.RemoveBookmark(ctx, bookmark.ID)
	}); err != nil {
		t.Fatalf("RemoveBookmark: %v", err)
	}

	// The row is gone: a read answers the 404 ...
	var readErr error
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, readErr = model.Query[bookmarksnotes.Bookmark]().Find(ctx, bookmark.ID)
		return nil
	}); err != nil {
		t.Fatalf("reading the deleted bookmark: %v", err)
	}
	var notFound *db.NotFoundError
	if !errors.As(readErr, &notFound) {
		t.Fatalf("reading the deleted bookmark = %v, want *db.NotFoundError", readErr)
	}

	// ... and so does deleting it a second time, the way the PHP
	// findOrFail does.
	var deleteErr error
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		deleteErr = bookmarksnotes.RemoveBookmark(ctx, bookmark.ID)
		return nil
	}); err != nil {
		t.Fatalf("running the second delete: %v", err)
	}
	if !errors.As(deleteErr, &notFound) {
		t.Fatalf("RemoveBookmark with a missing id = %v, want *db.NotFoundError", deleteErr)
	}
}

func TestListBookmarksAppliesCriteria(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)
	other := createUserNamed(t, client, a, "Bob", "bob@a.test")

	// Three bookmarks: a note of the owner, a valueless bookmark of the
	// owner on the same morph type, and a valued bookmark of the other
	// user on another morph type.
	note := seedBookmark(t, client, a, owner, strPtr("note one"), "topic", 11)
	plain := seedBookmark(t, client, a, owner, nil, "topic", 12)
	foreign := seedBookmark(t, client, a, other, strPtr("foreign note"), "course", 13)

	list := func(criteria bookmarksnotes.BookmarkCriteria) []int64 {
		t.Helper()

		var result *pagination.Paginator[bookmarksnotes.Bookmark]
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			result, err = bookmarksnotes.ListAllBookmarks(ctx, criteria, pagination.Page{Number: 1, Size: 15}, bookmarksnotes.BookmarkOrder{})
			return err
		}); err != nil {
			t.Fatalf("ListAllBookmarks with %+v: %v", criteria, err)
		}

		return idsOf(result.Items())
	}

	// has_value=true: only the rows with a non-null value, the
	// NotNullCriterion the PHP CriteriaDto builds.
	hasValue := true
	if got := list(bookmarksnotes.BookmarkCriteria{HasValue: &hasValue}); !slices.Equal(got, []int64{note.ID, foreign.ID}) {
		t.Errorf("has_value=true answered %v, want %v", got, []int64{note.ID, foreign.ID})
	}

	// has_value=false: only the null-value rows, the IsNullCriterion.
	hasValue = false
	if got := list(bookmarksnotes.BookmarkCriteria{HasValue: &hasValue}); !slices.Equal(got, []int64{plain.ID}) {
		t.Errorf("has_value=false answered %v, want %v", got, []int64{plain.ID})
	}

	// bookmarkable_type canonicalises a class name to its alias, the way
	// MorphMap::queryValue does: the query with the class name matches
	// the rows stored as the alias.
	if got := list(bookmarksnotes.BookmarkCriteria{BookmarkableType: `Ulams\Courses\Models\Topic`}); !slices.Equal(got, []int64{note.ID, plain.ID}) {
		t.Errorf("bookmarkable_type with a class name answered %v, want %v", got, []int64{note.ID, plain.ID})
	}

	// bookmarkable_type + bookmarkable_id: both filter. The criteria
	// compare the bookmarkable_id column, not the row's id.
	if got := list(bookmarksnotes.BookmarkCriteria{BookmarkableType: "topic", BookmarkableID: &note.BookmarkableID}); !slices.Equal(got, []int64{note.ID}) {
		t.Errorf("bookmarkable_type + bookmarkable_id answered %v, want %v", got, []int64{note.ID})
	}

	// bookmarkable_type + bookmarkable_ids: the type and the id set filter.
	if got := list(bookmarksnotes.BookmarkCriteria{BookmarkableType: "topic", BookmarkableIDs: []int64{note.BookmarkableID, plain.BookmarkableID}}); !slices.Equal(got, []int64{note.ID, plain.ID}) {
		t.Errorf("bookmarkable_type + bookmarkable_ids answered %v, want %v", got, []int64{note.ID, plain.ID})
	}

	// user_id: the filter the handler passes when the user may filter by
	// user (can bookmark_list, cannot bookmark_list-own).
	if got := list(bookmarksnotes.BookmarkCriteria{UserID: &owner.ID}); !slices.Equal(got, []int64{note.ID, plain.ID}) {
		t.Errorf("user_id answered %v, want %v", got, []int64{note.ID, plain.ID})
	}

	// The user relation is loaded, the way the PHP repository eager-loads
	// user (with(['user'])).
	var result *pagination.Paginator[bookmarksnotes.Bookmark]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = bookmarksnotes.ListAllBookmarks(ctx, bookmarksnotes.BookmarkCriteria{}, pagination.Page{Number: 1, Size: 15}, bookmarksnotes.BookmarkOrder{})
		return err
	}); err != nil {
		t.Fatalf("ListAllBookmarks: %v", err)
	}
	for _, item := range result.Items() {
		if item.User == nil {
			t.Fatalf("the bookmark %d came back without its user relation", item.ID)
		}
		if item.User.ID != item.UserID {
			t.Errorf("the bookmark %d loaded the user %d, want %d", item.ID, item.User.ID, item.UserID)
		}
	}
}

func TestListUserBookmarksScopesToTheUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)
	other := createUserNamed(t, client, a, "Bob", "bob@a.test")

	seedBookmark(t, client, a, owner, strPtr("mine"), "topic", 11)
	theirs := seedBookmark(t, client, a, other, strPtr("theirs"), "topic", 12)

	// The learner list carries a where user_id = ? on top of the
	// criteria: only the given user's bookmarks come back.
	var result *pagination.Paginator[bookmarksnotes.Bookmark]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = bookmarksnotes.ListUserBookmarks(ctx, other.ID, bookmarksnotes.BookmarkCriteria{}, pagination.Page{Number: 1, Size: 15}, bookmarksnotes.BookmarkOrder{})
		return err
	}); err != nil {
		t.Fatalf("ListUserBookmarks: %v", err)
	}

	items := result.Items()
	if len(items) != 1 || items[0].ID != theirs.ID {
		t.Errorf("ListUserBookmarks answered %d items (%v), want the single bookmark %d", len(items), idsOf(items), theirs.ID)
	}
}

func TestListBookmarksOrdersByIdDescendingByDefault(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)

	first := seedBookmark(t, client, a, owner, nil, "topic", 1)
	second := seedBookmark(t, client, a, owner, nil, "topic", 2)
	third := seedBookmark(t, client, a, owner, nil, "topic", 3)

	wantDesc := []int64{third.ID, second.ID, first.ID}

	// The default order is id descending, the PHP OrderDto's default.
	var result *pagination.Paginator[bookmarksnotes.Bookmark]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = bookmarksnotes.ListAllBookmarks(ctx, bookmarksnotes.BookmarkCriteria{}, pagination.Page{Number: 1, Size: 15}, bookmarksnotes.BookmarkOrder{})
		return err
	}); err != nil {
		t.Fatalf("ListAllBookmarks: %v", err)
	}
	if ids := idsInOrder(result.Items()); !slices.Equal(ids, wantDesc) {
		t.Errorf("the default order = %v, want id descending %v", ids, wantDesc)
	}

	// A custom order works: id ascending.
	var asc *pagination.Paginator[bookmarksnotes.Bookmark]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		asc, err = bookmarksnotes.ListAllBookmarks(ctx, bookmarksnotes.BookmarkCriteria{}, pagination.Page{Number: 1, Size: 15}, bookmarksnotes.BookmarkOrder{Column: "id", Direction: "asc"})
		return err
	}); err != nil {
		t.Fatalf("ListAllBookmarks by id asc: %v", err)
	}
	if ids := idsInOrder(asc.Items()); !slices.Equal(ids, []int64{first.ID, second.ID, third.ID}) {
		t.Errorf("the id asc order = %v, want %v", ids, []int64{first.ID, second.ID, third.ID})
	}

	// An unknown column falls back to the default instead of panicking
	// the way the framework's column validation would.
	var unknown *pagination.Paginator[bookmarksnotes.Bookmark]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		unknown, err = bookmarksnotes.ListAllBookmarks(ctx, bookmarksnotes.BookmarkCriteria{}, pagination.Page{Number: 1, Size: 15}, bookmarksnotes.BookmarkOrder{Column: "nonexistent"})
		return err
	}); err != nil {
		t.Fatalf("ListAllBookmarks by an unknown column: %v", err)
	}
	if ids := idsInOrder(unknown.Items()); !slices.Equal(ids, wantDesc) {
		t.Errorf("the unknown-column order = %v, want the id descending default %v", ids, wantDesc)
	}
}

func TestListBookmarksPaginates(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)

	for i := range 5 {
		seedBookmark(t, client, a, owner, nil, "topic", int64(i+1))
	}

	// Page 2 of 2: the id descending order puts the rows 5,4,3,2,1, so
	// page 2 carries the rows 3 and 2.
	var result *pagination.Paginator[bookmarksnotes.Bookmark]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = bookmarksnotes.ListAllBookmarks(ctx, bookmarksnotes.BookmarkCriteria{}, pagination.Page{Number: 2, Size: 2}, bookmarksnotes.BookmarkOrder{})
		return err
	}); err != nil {
		t.Fatalf("ListAllBookmarks page 2: %v", err)
	}

	items := result.Items()
	if len(items) != 2 {
		t.Fatalf("page 2 answered %d items, want 2", len(items))
	}
	if items[0].ID != 3 || items[1].ID != 2 {
		t.Errorf("page 2 ids = %d/%d, want 3/2", items[0].ID, items[1].ID)
	}
	if result.Total() != 5 || result.LastPage() != 3 || result.CurrentPage() != 2 || result.PerPage() != 2 {
		t.Errorf("the paginator state = %d items on %d pages (page %d, %d per page), want 5 items on 3 pages (page 2, 2 per page)",
			result.Total(), result.LastPage(), result.CurrentPage(), result.PerPage())
	}

	// The default per-page: a page without a size reads 15 rows, the
	// PHP PageDto's config('paginate.default.limit', 15) fallback.
	var full *pagination.Paginator[bookmarksnotes.Bookmark]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		full, err = bookmarksnotes.ListAllBookmarks(ctx, bookmarksnotes.BookmarkCriteria{}, pagination.Page{Number: 1, Size: 0}, bookmarksnotes.BookmarkOrder{})
		return err
	}); err != nil {
		t.Fatalf("ListAllBookmarks without a size: %v", err)
	}
	if full.PerPage() != 15 || len(full.Items()) != 5 {
		t.Errorf("the default per-page = %d with %d items, want 15 with 5", full.PerPage(), len(full.Items()))
	}
}

func TestBookmarkServicesStayPerTenant(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)

	seedBookmark(t, client, a, owner, strPtr("tenant a"), "topic", 1)

	// The bookmark is visible on tenant a ...
	var inA *pagination.Paginator[bookmarksnotes.Bookmark]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		inA, err = bookmarksnotes.ListAllBookmarks(ctx, bookmarksnotes.BookmarkCriteria{}, pagination.Page{Number: 1, Size: 15}, bookmarksnotes.BookmarkOrder{})
		return err
	}); err != nil {
		t.Fatalf("ListAllBookmarks on tenant a: %v", err)
	}
	if inA.Total() != 1 {
		t.Errorf("tenant a holds %d bookmarks, want 1", inA.Total())
	}

	// ... and invisible on tenant b, whose database never saw the row.
	var inB *pagination.Paginator[bookmarksnotes.Bookmark]
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		inB, err = bookmarksnotes.ListAllBookmarks(ctx, bookmarksnotes.BookmarkCriteria{}, pagination.Page{Number: 1, Size: 15}, bookmarksnotes.BookmarkOrder{})
		return err
	}); err != nil {
		t.Fatalf("ListAllBookmarks on tenant b: %v", err)
	}
	if inB.Total() != 0 {
		t.Errorf("tenant b holds %d bookmarks, want 0", inB.Total())
	}
}