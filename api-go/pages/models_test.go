package pages_test

import (
	"context"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/pages"
	pagesmigrations "app/pages/migrations"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// TestPagesMigrationCreatesThePHPTable proves the migrations create the
// pages table with the PHP columns: an id, a slug and a title, an author_id
// foreign key to the users table, a longText content, an active boolean
// defaulting to true and the nullable timestamps the 2023 migration adds.
// The table is read from a tenant database, so the test also proves the
// migrations run on the tenant databases the tenancytest helper provisions.
func TestPagesMigrationCreatesThePHPTable(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var columns []string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		columns, err = db.Select[string](ctx, "select column_name from information_schema.columns where table_name = 'pages' order by column_name")
		return err
	}); err != nil {
		t.Fatalf("reading the pages columns: %v", err)
	}

	want := []string{"active", "author_id", "content", "created_at", "id", "slug", "title", "updated_at"}
	if len(columns) != len(want) {
		t.Fatalf("the pages table holds %d columns (%v), want %d (%v)", len(columns), columns, len(want), want)
	}
	for i := range want {
		if columns[i] != want[i] {
			t.Errorf("the pages table column %d = %q, want %q", i, columns[i], want[i])
		}
	}

	// Nullability: the timestamps are nullable (the 2023 migration's
	// timestamps() creates nullable columns); every other column is not.
	nullable := map[string]string{
		"active":     "NO",
		"author_id":  "NO",
		"content":    "NO",
		"created_at": "YES",
		"id":         "NO",
		"slug":       "NO",
		"title":      "NO",
		"updated_at": "YES",
	}
	for column, wantNullable := range nullable {
		var got string
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			got, err = db.SelectOne[string](ctx, "select is_nullable from information_schema.columns where table_name = 'pages' and column_name = ?", column)
			return err
		}); err != nil {
			t.Fatalf("reading the nullability of pages.%s: %v", column, err)
		}
		if got != wantNullable {
			t.Errorf("pages.%s is_nullable = %q, want %q", column, got, wantNullable)
		}
	}

	// The active column defaults to true, as the PHP migration's
	// ->default(true) does.
	var activeDefault string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		activeDefault, err = db.SelectOne[string](ctx, "select column_default from information_schema.columns where table_name = 'pages' and column_name = 'active'")
		return err
	}); err != nil {
		t.Fatalf("reading the default of pages.active: %v", err)
	}
	if activeDefault != "true" {
		t.Errorf("pages.active column_default = %q, want %q", activeDefault, "true")
	}

	// The slug carries no unique index: the PHP schema has none, uniqueness
	// is enforced by the create and update validation only. The primary key
	// is a unique index of its own, so it does not count.
	var uniqueIndexes int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		uniqueIndexes, err = db.SelectOne[int](ctx, "select count(*) from pg_indexes where tablename = 'pages' and indexdef like '%UNIQUE%' and indexname <> 'pages_pkey'")
		return err
	}); err != nil {
		t.Fatalf("reading the unique indexes of pages: %v", err)
	}
	if uniqueIndexes != 0 {
		t.Errorf("the pages table holds %d unique indexes, want 0", uniqueIndexes)
	}
}

// TestAPageRoundTripsThroughTheDatabase proves model.Create stores a page and
// model.Query reads it back: every column round-trips, the timestamps are
// stamped, and the author_id foreign key resolves against a created user —
// an author_id no user carries is rejected by the constraint.
func TestAPageRoundTripsThroughTheDatabase(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var author models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		author = models.User{Name: "Alice", Email: strPtr("alice@a.test")}
		return model.Create(ctx, &author)
	}); err != nil {
		t.Fatalf("creating the author: %v", err)
	}

	created := pages.Page{
		Slug:     "about-us",
		Title:    "About us",
		AuthorID: author.ID,
		Content:  "# About us\nWe are a school.",
		Active:   true,
	}
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &created)
	}); err != nil {
		t.Fatalf("creating the page: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("model.Create did not set the page id")
	}

	var found pages.Page
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[pages.Page]().Find(ctx, created.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the page back: %v", err)
	}
	if found.Slug != "about-us" || found.Title != "About us" || found.Content != "# About us\nWe are a school." {
		t.Errorf("the page's slug/title/content = %q/%q/%q, want about-us/About us/# About us\\nWe are a school.", found.Slug, found.Title, found.Content)
	}
	if found.AuthorID != author.ID {
		t.Errorf("the page's author_id = %d, want %d", found.AuthorID, author.ID)
	}
	if !found.Active {
		t.Error("the page's active = false, want true")
	}
	if found.CreatedAt == nil || found.UpdatedAt == nil {
		t.Errorf("the page's timestamps = %v / %v, want both stamped", found.CreatedAt, found.UpdatedAt)
	}

	// The author_id foreign key is real: an author_id no user carries is
	// rejected by the database.
	orphan := pages.Page{Slug: "orphan", Title: "Orphan", AuthorID: 9223372036854775807, Content: "x", Active: true}
	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &orphan)
	})
	if err == nil {
		t.Fatal("creating a page with an unknown author_id succeeded, want the foreign key to reject it")
	}
}

// TestPagesMigrationsAreIdempotent proves running the package's migrations
// again changes nothing: the guards skip the table and the columns that
// already exist, and the stored pages survive the second run untouched.
func TestPagesMigrationsAreIdempotent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var author models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		author = models.User{Name: "Alice", Email: strPtr("alice@a.test")}
		return model.Create(ctx, &author)
	}); err != nil {
		t.Fatalf("creating the author: %v", err)
	}

	page := pages.Page{Slug: "about-us", Title: "About us", AuthorID: author.ID, Content: "content", Active: true}
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &page)
	}); err != nil {
		t.Fatalf("creating the page: %v", err)
	}

	// Run every migration again on the tenant database.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		for _, migration := range pagesmigrations.All {
			if err := migration.Run(ctx); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("re-running the pages migrations: %v", err)
	}

	// The table still holds exactly the PHP columns...
	var columnCount int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		columnCount, err = db.SelectOne[int](ctx, "select count(*) from information_schema.columns where table_name = 'pages'")
		return err
	}); err != nil {
		t.Fatalf("counting the pages columns: %v", err)
	}
	if columnCount != 8 {
		t.Errorf("the pages table holds %d columns after the second run, want 8", columnCount)
	}

	// ...and the stored page survives untouched.
	var found pages.Page
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[pages.Page]().Find(ctx, page.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the page back after the second run: %v", err)
	}
	if found.Title != "About us" || found.Content != "content" || !found.Active {
		t.Errorf("the page after the second run = %q/%q/%v, want About us/content/true", found.Title, found.Content, found.Active)
	}
}

// TestPagesAreInvisibleAcrossTenants is the isolation test every new
// endpoint gets: a page stored on tenant a is invisible to tenant b — b's
// database holds no pages at all. The two tenants run on separate databases
// the tenancytest helper provisions; the model code carries no tenancy code,
// the context binds the database.
func TestPagesAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	var author models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		author = models.User{Name: "Alice", Email: strPtr("alice@a.test")}
		return model.Create(ctx, &author)
	}); err != nil {
		t.Fatalf("creating the author: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		page := pages.Page{Slug: "a's-page", Title: "A's page", AuthorID: author.ID, Content: "content", Active: true}
		return model.Create(ctx, &page)
	}); err != nil {
		t.Fatalf("creating the page: %v", err)
	}

	// Tenant a sees its page...
	var countA int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		countA, err = model.Query[pages.Page]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the pages on tenant a: %v", err)
	}
	if countA != 1 {
		t.Errorf("tenant a holds %d pages, want 1", countA)
	}

	// ...and tenant b sees none.
	var countB int
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		countB, err = model.Query[pages.Page]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the pages on tenant b: %v", err)
	}
	if countB != 0 {
		t.Errorf("tenant b holds %d pages, want 0", countB)
	}
}