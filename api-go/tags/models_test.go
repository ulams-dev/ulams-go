package tags_test

import (
	"context"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/tags"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// TestTagsMigrationCreatesThePHPTable proves the migration creates the tags
// table with the PHP columns and nullability: an id, a nullable title, the
// not-null morphable morph pair and the nullable timestamps. The table is
// read from a tenant database, so the test also proves the migration runs on
// the tenant databases the tenancytest helper provisions.
func TestTagsMigrationCreatesThePHPTable(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var columns []string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		columns, err = db.Select[string](ctx, "select column_name from information_schema.columns where table_name = 'tags' order by column_name")
		return err
	}); err != nil {
		t.Fatalf("reading the tags columns: %v", err)
	}

	want := []string{"created_at", "id", "morphable_id", "morphable_type", "title", "updated_at"}
	if len(columns) != len(want) {
		t.Fatalf("the tags table holds %d columns (%v), want %d (%v)", len(columns), columns, len(want), want)
	}
	for i := range want {
		if columns[i] != want[i] {
			t.Errorf("the tags table column %d = %q, want %q", i, columns[i], want[i])
		}
	}

	// Nullability: the title and the timestamps are nullable; the id and the
	// morph pair are not.
	nullable := map[string]string{
		"created_at":     "YES",
		"id":             "NO",
		"morphable_id":   "NO",
		"morphable_type": "NO",
		"title":          "YES",
		"updated_at":     "YES",
	}
	for column, wantNullable := range nullable {
		var got string
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			got, err = db.SelectOne[string](ctx, "select is_nullable from information_schema.columns where table_name = 'tags' and column_name = ?", column)
			return err
		}); err != nil {
			t.Fatalf("reading the nullability of tags.%s: %v", column, err)
		}
		if got != wantNullable {
			t.Errorf("tags.%s is_nullable = %q, want %q", column, got, wantNullable)
		}
	}
}

// TestATagRoundTripsThroughTheDatabase proves model.Create stores a tag and
// model.Query reads it back: the title and the morphable pair round-trip,
// the timestamps are stamped, and a nil title round-trips as null.
func TestATagRoundTripsThroughTheDatabase(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	title := "advanced go"
	var created tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		created = tags.Tag{Title: &title, MorphableType: "course", MorphableID: 7}
		return model.Create(ctx, &created)
	}); err != nil {
		t.Fatalf("creating the tag: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("model.Create did not set the tag id")
	}

	// A tag without a title: the nullable column must round-trip as null.
	var untitled tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		untitled = tags.Tag{MorphableType: "user", MorphableID: 1}
		return model.Create(ctx, &untitled)
	}); err != nil {
		t.Fatalf("creating the untitled tag: %v", err)
	}

	var found tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[tags.Tag]().Find(ctx, created.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the tag back: %v", err)
	}
	if found.Title == nil || *found.Title != title {
		t.Errorf("the tag's title = %v, want %q", found.Title, title)
	}
	if found.MorphableType != "course" || found.MorphableID != 7 {
		t.Errorf("the tag's morphable = %s %d, want course 7", found.MorphableType, found.MorphableID)
	}
	if found.CreatedAt.IsZero() || found.UpdatedAt.IsZero() {
		t.Errorf("the tag's timestamps = %v / %v, want both stamped", found.CreatedAt, found.UpdatedAt)
	}

	var foundUntitled tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		foundUntitled, err = model.Query[tags.Tag]().Find(ctx, untitled.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the untitled tag back: %v", err)
	}
	if foundUntitled.Title != nil {
		t.Errorf("the untitled tag's title = %q, want null", *foundUntitled.Title)
	}
}

// TestTagsAreInvisibleAcrossTenants is the isolation test every new endpoint
// gets: a tag stored on tenant a is invisible to tenant b — b's database
// holds no tags at all. The two tenants run on separate databases the
// tenancytest helper provisions; the model code carries no tenancy code, the
// context binds the database.
func TestTagsAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	title := "a's tag"
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		tag := tags.Tag{Title: &title, MorphableType: "course", MorphableID: 1}
		return model.Create(ctx, &tag)
	}); err != nil {
		t.Fatalf("creating the tag: %v", err)
	}

	// Tenant a sees its tag...
	var countA int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		countA, err = model.Query[tags.Tag]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the tags on tenant a: %v", err)
	}
	if countA != 1 {
		t.Errorf("tenant a holds %d tags, want 1", countA)
	}

	// ...and tenant b sees none.
	var countB int
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		countB, err = model.Query[tags.Tag]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the tags on tenant b: %v", err)
	}
	if countB != 0 {
		t.Errorf("tenant b holds %d tags, want 0", countB)
	}
}
