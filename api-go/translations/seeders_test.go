package translations_test

import (
	"context"
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
	"app/translations"
)

// The PHP package has no seeder-level PHPUnit test (the seeder runs in
// TestCase::setUp); these tests prove the data layer: the migration's
// columns, the model's round-trip and the seeder's rows, and that running
// the seeder twice changes nothing.

// TestTranslationsMigrationCreatesThePHPTable proves the migrations create
// the language_lines table with the PHP columns and nullability: an
// auto-increment id, a not-null group, a not-null key, a not-null text and
// the timestamps; the public column is a not-null boolean defaulting to
// false. The table is read from a tenant database, so the test also proves
// the migrations run on the tenant databases the tenancytest helper
// provisions.
func TestTranslationsMigrationCreatesThePHPTable(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var columns []string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		columns, err = db.Select[string](ctx, "select column_name from information_schema.columns where table_name = 'language_lines' order by column_name")
		return err
	}); err != nil {
		t.Fatalf("reading the language_lines columns: %v", err)
	}

	want := []string{"created_at", "group", "id", "key", "public", "text", "updated_at"}
	if len(columns) != len(want) {
		t.Fatalf("the language_lines table holds %d columns (%v), want %d (%v)", len(columns), columns, len(want), want)
	}
	for i := range want {
		if columns[i] != want[i] {
			t.Errorf("the language_lines table column %d = %q, want %q", i, columns[i], want[i])
		}
	}

	// Nullability: the timestamps are nullable, the way Laravel's
	// timestamps() and the PHP schema declare them; every other column is
	// not null.
	nullable := map[string]string{
		"created_at": "YES",
		"group":      "NO",
		"id":         "NO",
		"key":        "NO",
		"public":     "NO",
		"text":       "NO",
		"updated_at": "YES",
	}
	for column, wantNullable := range nullable {
		var got string
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			got, err = db.SelectOne[string](ctx, "select is_nullable from information_schema.columns where table_name = 'language_lines' and column_name = ?", column)
			return err
		}); err != nil {
			t.Fatalf("reading the nullability of language_lines.%s: %v", column, err)
		}
		if got != wantNullable {
			t.Errorf("language_lines.%s is_nullable = %q, want %q", column, got, wantNullable)
		}
	}

	// The public column defaults to false, as the PHP migration's
	// ->default(false) does.
	var publicDefault string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		publicDefault, err = db.SelectOne[string](ctx, "select column_default from information_schema.columns where table_name = 'language_lines' and column_name = 'public'")
		return err
	}); err != nil {
		t.Fatalf("reading the default of language_lines.public: %v", err)
	}
	if publicDefault != "false" {
		t.Errorf("language_lines.public column_default = %q, want %q", publicDefault, "false")
	}
}

// TestALanguageLineRoundTripsThroughTheDatabase proves model.Create stores a
// language line and model.Query reads it back: the group and the key
// round-trip, the text JSON object round-trips with both locales, and the
// public column carries the PHP default when the insert leaves it out.
func TestALanguageLineRoundTripsThroughTheDatabase(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	line := translations.LanguageLine{
		Group: "validation",
		Key:   "attributes.last_name",
		Text:  db.NewJSON(map[string]string{"en": "last name", "pl": "nazwisko"}),
	}
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return model.Create(ctx, &line)
	}); err != nil {
		t.Fatalf("creating the language line: %v", err)
	}
	if line.ID == 0 {
		t.Fatal("model.Create did not set the language line id")
	}

	var found translations.LanguageLine
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[translations.LanguageLine]().Find(ctx, line.ID)
		return err
	}); err != nil {
		t.Fatalf("reading the language line back: %v", err)
	}
	if found.Group != "validation" || found.Key != "attributes.last_name" {
		t.Errorf("the language line's group and key = %q %q, want validation attributes.last_name", found.Group, found.Key)
	}
	if found.Text.V["en"] != "last name" || found.Text.V["pl"] != "nazwisko" {
		t.Errorf("the language line's text = %v, want {en:last name pl:nazwisko}", found.Text.V)
	}
	if found.Public {
		t.Error("the language line's public = true, want the database default false")
	}
	if found.CreatedAt.IsZero() || found.UpdatedAt.IsZero() {
		t.Errorf("the language line's timestamps = %v / %v, want both stamped", found.CreatedAt, found.UpdatedAt)
	}
}

// TestLanguageLinesAreInvisibleAcrossTenants proves the data layer is
// tenant-scoped: a language line stored on tenant a is invisible to tenant
// b — b's database holds no language lines at all.
func TestLanguageLinesAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		line := translations.LanguageLine{
			Group: "validation",
			Key:   "attributes.first_name",
			Text:  db.NewJSON(map[string]string{"en": "first name"}),
		}
		return model.Create(ctx, &line)
	}); err != nil {
		t.Fatalf("creating the language line: %v", err)
	}

	var countA int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		countA, err = model.Query[translations.LanguageLine]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the language lines on tenant a: %v", err)
	}
	if countA != 1 {
		t.Errorf("tenant a holds %d language lines, want 1", countA)
	}

	var countB int
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		countB, err = model.Query[translations.LanguageLine]().Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the language lines on tenant b: %v", err)
	}
	if countB != 0 {
		t.Errorf("tenant b holds %d language lines, want 0", countB)
	}
}

// TestTranslationsPermissionSeederCreatesTheRolesPermissionsAndGrants runs
// the translations:permissions seeder and asserts what it writes: the two
// role rows, the six permission rows and the seven role_has_permissions rows
// (six to admin, one to tutor), all on the api guard. Running it twice
// changes nothing, the way findOrCreate does.
func TestTranslationsPermissionSeederCreatesTheRolesPermissionsAndGrants(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	runSeeder := func() {
		t.Helper()

		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			return translations.SeedPermissions(ctx)
		}); err != nil {
			t.Fatalf("running the translations:permissions seeder: %v", err)
		}
	}

	assertSeeded := func() {
		t.Helper()

		var permNames, roleNames []string
		var grants int
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			permNames, err = model.Query[permissions.Permission]().
				WhereEq("guard_name", permissions.Guard).
				Pluck[string](ctx, "name")
			if err != nil {
				return err
			}

			roleNames, err = model.Query[permissions.Role]().
				WhereEq("guard_name", permissions.Guard).
				Pluck[string](ctx, "name")
			if err != nil {
				return err
			}

			grants, err = model.Query[permissions.RoleHasPermission]().Count(ctx)

			return err
		}); err != nil {
			t.Fatalf("reading the seeded rows: %v", err)
		}

		slices.Sort(permNames)
		if want := []string{
			"translation_create",
			"translation_delete",
			"translation_list",
			"translation_list_readonly",
			"translation_read",
			"translation_update",
		}; !slices.Equal(permNames, want) {
			t.Errorf("the permissions on the api guard = %v, want %v", permNames, want)
		}

		slices.Sort(roleNames)
		if want := []string{"admin", "tutor"}; !slices.Equal(roleNames, want) {
			t.Errorf("the roles on the api guard = %v, want %v", roleNames, want)
		}

		if grants != 7 {
			t.Errorf("role_has_permissions holds %d rows, want 7", grants)
		}
	}

	runSeeder()
	assertSeeded()

	// Running the seeder twice changes nothing.
	runSeeder()
	assertSeeded()
}
