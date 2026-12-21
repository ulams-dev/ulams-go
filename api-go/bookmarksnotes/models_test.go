package bookmarksnotes_test

import (
	"context"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bookmarksnotes"
	"app/bookmarksnotes/migrations"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// TestBookmarksMigrationCreatesThePHPTable proves the migrations create the
// bookmarks table with the PHP columns and nullability: an id, the value
// text column made nullable by the second migration, the not-null
// bookmarkable morph pair, the user_id foreign key to the users table and
// the timestamps. The table is read from a tenant database, so the test also
// proves the migrations run on the tenant databases the tenancytest helper
// provisions.
func TestBookmarksMigrationCreatesThePHPTable(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var columns []string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		columns, err = db.Select[string](ctx, "select column_name from information_schema.columns where table_name = 'bookmarks' order by column_name")
		return err
	}); err != nil {
		t.Fatalf("reading the bookmarks columns: %v", err)
	}

	want := []string{"bookmarkable_id", "bookmarkable_type", "created_at", "id", "updated_at", "user_id", "value"}
	if len(columns) != len(want) {
		t.Fatalf("the bookmarks table holds %d columns (%v), want %d (%v)", len(columns), columns, len(want), want)
	}
	for i := range want {
		if columns[i] != want[i] {
			t.Errorf("the bookmarks table column %d = %q, want %q", i, columns[i], want[i])
		}
	}

	// Nullability: the value column is nullable (the second PHP migration
	// changed it) and the timestamps are nullable; the id, the morph pair
	// and the user_id are not.
	nullable := map[string]string{
		"created_at":        "YES",
		"id":                "NO",
		"bookmarkable_id":   "NO",
		"bookmarkable_type": "NO",
		"updated_at":        "YES",
		"user_id":           "NO",
		"value":             "YES",
	}
	for column, wantNullable := range nullable {
		var got string
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			got, err = db.SelectOne[string](ctx, "select is_nullable from information_schema.columns where table_name = 'bookmarks' and column_name = ?", column)
			return err
		}); err != nil {
			t.Fatalf("reading the nullability of bookmarks.%s: %v", column, err)
		}
		if got != wantNullable {
			t.Errorf("bookmarks.%s is_nullable = %q, want %q", column, got, wantNullable)
		}
	}

	// The user_id foreign key is real: a user_id no user carries is
	// rejected by the database.
	orphan := bookmarksnotes.Bookmark{Value: strPtr("orphan"), BookmarkableType: "course", BookmarkableID: 1, UserID: 9223372036854775807}
	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &orphan)
	})
	if err == nil {
		t.Fatal("creating a bookmark with an unknown user_id succeeded, want the foreign key to reject it")
	}
}

// TestABookmarkRoundTripsThroughTheDatabase proves model.Create stores a
// bookmark and model.Query reads it back: the value and the bookmarkable
// pair round-trip, the timestamps are stamped, and a nil value round-trips
// as null.
func TestABookmarkRoundTripsThroughTheDatabase(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)

	value := "a useful lesson"
	var created bookmarksnotes.Bookmark
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		created = bookmarksnotes.Bookmark{Value: &value, BookmarkableType: "course", BookmarkableID: 7, UserID: owner.ID}
		return model.Create(ctx, &created)
	}); err != nil {
		t.Fatalf("creating the bookmark: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("model.Create did not set the bookmark id")
	}

	// A bookmark without a value — a plain bookmark, not a note: the
	// nullable column must round-trip as null.
	var valueless bookmarksnotes.Bookmark
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		valueless = bookmarksnotes.Bookmark{BookmarkableType: "user", BookmarkableID: 1, UserID: owner.ID}
		return model.Create(ctx, &valueless)
	}); err != nil {
		t.Fatalf("creating the valueless bookmark: %v", err)
	}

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
	if found.BookmarkableType != "course" || found.BookmarkableID != 7 {
		t.Errorf("the bookmark's bookmarkable = %s %d, want course 7", found.BookmarkableType, found.BookmarkableID)
	}
	if found.UserID != owner.ID {
		t.Errorf("the bookmark's user_id = %d, want %d", found.UserID, owner.ID)
	}
	if found.CreatedAt.IsZero() || found.UpdatedAt.IsZero() {
		t.Errorf("the bookmark's timestamps = %v / %v, want both stamped", found.CreatedAt, found.UpdatedAt)
	}

	var foundValueless bookmarksnotes.Bookmark
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundValueless, err = model.Query[bookmarksnotes.Bookmark]().Find(ctx, valueless.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the valueless bookmark back: %v", err)
	}
	if foundValueless.Value != nil {
		t.Errorf("the valueless bookmark's value = %q, want null", *foundValueless.Value)
	}
}

// TestBookmarksMigrationsAreIdempotent proves running the package's
// migrations again changes nothing: the guards skip the table that exists
// and the column that is already nullable, and the stored bookmark survives
// the second run untouched.
func TestBookmarksMigrationsAreIdempotent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	owner := createUser(t, client, a)

	value := "keep me"
	bookmark := bookmarksnotes.Bookmark{Value: &value, BookmarkableType: "topic", BookmarkableID: 3, UserID: owner.ID}
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &bookmark)
	}); err != nil {
		t.Fatalf("creating the bookmark: %v", err)
	}

	// Run every migration again on the tenant database.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		for _, migration := range migrations.All {
			if err := migration.Run(ctx); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("re-running the bookmarks migrations: %v", err)
	}

	// The table still holds exactly the PHP columns...
	var columnCount int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		columnCount, err = db.SelectOne[int](ctx, "select count(*) from information_schema.columns where table_name = 'bookmarks'")
		return err
	}); err != nil {
		t.Fatalf("counting the bookmarks columns: %v", err)
	}
	if columnCount != 7 {
		t.Errorf("the bookmarks table holds %d columns after the second run, want 7", columnCount)
	}

	// ...the value column is still nullable...
	var nullable string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		nullable, err = db.SelectOne[string](ctx, "select is_nullable from information_schema.columns where table_name = 'bookmarks' and column_name = 'value'")
		return err
	}); err != nil {
		t.Fatalf("reading the nullability of bookmarks.value: %v", err)
	}
	if nullable != "YES" {
		t.Errorf("bookmarks.value is_nullable = %q after the second run, want YES", nullable)
	}

	// ...and the stored bookmark survives untouched.
	var found bookmarksnotes.Bookmark
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[bookmarksnotes.Bookmark]().Find(ctx, bookmark.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the bookmark back: %v", err)
	}
	if found.Value == nil || *found.Value != value {
		t.Errorf("the bookmark's value = %v after the second run, want %q", found.Value, value)
	}
}

// createUser creates a user in tenant's database and returns it; the
// bookmarks table's user_id foreign key needs a real user.
func createUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: "Alice", Email: strPtr("alice@a.test")}
		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return user
}

func strPtr(s string) *string { return &s }