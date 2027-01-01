package translations_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/compat"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
	"app/translations"
)

// The PHP package has no service-level PHPUnit tests (the services are
// exercised through the API tests); these tests prove the service functions
// directly: the admin and public list queries, the create/update/delete
// round-trip, the translation resolver, and that the service is tenant
// scoped. Queries run inside tenancy.Run so they hit the tenant's database.

// useTestLang points the translation lookup at a temporary language directory
// holding the given locales, and restores the previous directory when the
// test ends. The Retrieve resolver reads the converted language files from
// this directory.
func useTestLang(t *testing.T, locales map[string]map[string]string) {
	t.Helper()

	dir := t.TempDir()
	for locale, lines := range locales {
		data, err := json.Marshal(lines)
		if err != nil {
			t.Fatalf("marshalling the language file: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, locale+".json"), data, 0o644); err != nil {
			t.Fatalf("writing the language file: %v", err)
		}
	}

	previous := compat.LangDir()
	compat.SetLangDir(dir)
	t.Cleanup(func() { compat.SetLangDir(previous) })
}

// createLine stores a language line on tenant with an explicit created_at, so
// the ordering tests can control the timestamps. model.Create keeps a
// timestamp the field already holds, so the given times survive.
func createLine(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, group, key string, public bool, createdAt time.Time) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		line := translations.LanguageLine{
			Group:     group,
			Key:       key,
			Text:      db.NewJSON(map[string]string{"en": key + " line"}),
			Public:    public,
			CreatedAt: createdAt,
			UpdatedAt: createdAt,
		}

		return model.Create(ctx, &line)
	}); err != nil {
		t.Fatalf("creating the language line %s.%s: %v", group, key, err)
	}
}

// listKeys drains the admin list query and returns the lines as
// "group.key" strings, in the order the query answers them.
func listKeys(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, search map[string]string, orderBy, order string) []string {
	t.Helper()

	var keys []string
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		lines, err := translations.List(ctx, search, orderBy, order).Get(ctx)
		if err != nil {
			return err
		}
		for _, line := range lines {
			keys = append(keys, line.Group+"."+line.Key)
		}

		return nil
	}); err != nil {
		t.Fatalf("listing the language lines: %v", err)
	}

	return keys
}

// publicListKeys drains the public list query and returns the lines as
// "group.key" strings, in the order the query answers them.
func publicListKeys(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, key, group []string, orderBy, order string) []string {
	t.Helper()

	var keys []string
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		lines, err := translations.PublicList(ctx, key, group, orderBy, order, translations.PerPage).Get(ctx)
		if err != nil {
			return err
		}
		for _, line := range lines {
			keys = append(keys, line.Group+"."+line.Key)
		}

		return nil
	}); err != nil {
		t.Fatalf("listing the public language lines: %v", err)
	}

	return keys
}

func assertKeys(t *testing.T, got, want []string, what string) {
	t.Helper()

	if len(got) != len(want) {
		t.Errorf("%s = %v, want %v", what, got, want)

		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s = %v, want %v", what, got, want)

			return
		}
	}
}

// TestLanguageLineServiceCreateUpdateDelete walks a language line through the
// service's create, update and delete: the create stores the group, key, text
// and public flag, the update rewrites the text and the public flag, and the
// delete removes the row and reports it. Deleting a line that is already gone
// reports false rather than an error, the way the PHP delete returns false.
func TestLanguageLineServiceCreateUpdateDelete(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var line translations.LanguageLine
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		line, err = translations.Create(ctx, translations.LanguageLineInput{
			Group:  "validation",
			Key:    "attributes.last_name",
			Text:   map[string]string{"en": "last name", "pl": "nazwisko"},
			Public: true,
		})

		return err
	}); err != nil {
		t.Fatalf("creating the language line: %v", err)
	}
	if line.ID == 0 {
		t.Fatal("Create did not set the language line id")
	}
	if line.Group != "validation" || line.Key != "attributes.last_name" {
		t.Errorf("the created line's group and key = %q %q, want validation attributes.last_name", line.Group, line.Key)
	}
	if !line.Public {
		t.Error("the created line's public = false, want true")
	}
	if line.Text.V["en"] != "last name" || line.Text.V["pl"] != "nazwisko" {
		t.Errorf("the created line's text = %v, want {en:last name pl:nazwisko}", line.Text.V)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return translations.UpdateLine(ctx, &line, translations.LanguageLineInput{
			Group:  "validation",
			Key:    "attributes.last_name",
			Text:   map[string]string{"en": "surname", "pl": "nazwisko"},
			Public: false,
		})
	}); err != nil {
		t.Fatalf("updating the language line: %v", err)
	}

	var found translations.LanguageLine
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[translations.LanguageLine]().Find(ctx, line.ID)

		return err
	}); err != nil {
		t.Fatalf("reading the language line back: %v", err)
	}
	if found.Text.V["en"] != "surname" {
		t.Errorf("the updated line's text.en = %q, want %q", found.Text.V["en"], "surname")
	}
	if found.Public {
		t.Error("the updated line's public = true, want false")
	}

	var deleted bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		deleted, err = translations.Delete(ctx, &found)

		return err
	}); err != nil {
		t.Fatalf("deleting the language line: %v", err)
	}
	if !deleted {
		t.Error("Delete reported no row deleted, want true")
	}

	var deletedAgain bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		deletedAgain, err = translations.Delete(ctx, &found)

		return err
	}); err != nil {
		t.Fatalf("deleting the language line again: %v", err)
	}
	if deletedAgain {
		t.Error("the second Delete reported a row deleted, want false")
	}
}

// TestLanguageLineServiceListFiltersAndOrders proves the admin list query:
// the exact-match search filters on group, key and public, the order criterion
// orders by the given column and direction, and an empty search returns every
// line.
func TestLanguageLineServiceListFiltersAndOrders(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := time.Now()
	createLine(t, client, a, "auth", "k1", true, now)
	createLine(t, client, a, "auth", "k2", false, now)
	createLine(t, client, a, "validation", "k3", false, now)

	// An empty search returns every line, ordered by the given column.
	assertKeys(t, listKeys(t, client, a, nil, "key", "asc"),
		[]string{"auth.k1", "auth.k2", "validation.k3"}, "the empty search")

	// The group filter matches exactly.
	assertKeys(t, listKeys(t, client, a, map[string]string{"group": "auth"}, "key", "asc"),
		[]string{"auth.k1", "auth.k2"}, "the group filter")

	// The key filter matches exactly.
	assertKeys(t, listKeys(t, client, a, map[string]string{"key": "k2"}, "key", "asc"),
		[]string{"auth.k2"}, "the key filter")

	// The public filter matches exactly: "1" is the public lines, "0" the rest.
	assertKeys(t, listKeys(t, client, a, map[string]string{"public": "1"}, "key", "asc"),
		[]string{"auth.k1"}, "the public=1 filter")
	assertKeys(t, listKeys(t, client, a, map[string]string{"public": "0"}, "key", "asc"),
		[]string{"auth.k2", "validation.k3"}, "the public=0 filter")

	// The order direction reverses the order.
	assertKeys(t, listKeys(t, client, a, nil, "key", "desc"),
		[]string{"validation.k3", "auth.k2", "auth.k1"}, "the key desc order")
}

// TestLanguageLineServicePublicList proves the public list query: it returns
// only the public = true lines, honours the key and group filters, and
// defaults to created_at desc.
func TestLanguageLineServicePublicList(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := time.Now()
	createLine(t, client, a, "auth", "k1", true, now.Add(-48*time.Hour))
	createLine(t, client, a, "auth", "k2", true, now.Add(-24*time.Hour))
	createLine(t, client, a, "validation", "k3", false, now)

	// The public list answers only the public lines, newest first (the
	// default created_at desc): k2 was created after k1.
	assertKeys(t, publicListKeys(t, client, a, nil, nil, "", ""),
		[]string{"auth.k2", "auth.k1"}, "the public list")

	// The key filter narrows the public lines.
	assertKeys(t, publicListKeys(t, client, a, []string{"k1"}, nil, "", ""),
		[]string{"auth.k1"}, "the key filter")

	// The group filter narrows the public lines; the validation group holds
	// only a private line, so it answers nothing.
	assertKeys(t, publicListKeys(t, client, a, nil, []string{"auth"}, "", ""),
		[]string{"auth.k2", "auth.k1"}, "the group filter")
	assertKeys(t, publicListKeys(t, client, a, nil, []string{"validation"}, "", ""),
		nil, "the private group filter")
}

// TestLanguageLineServiceRetrieve proves the translation resolver: a full file
// key resolves to one Translation, a group key resolves to one Translation per
// leaf, and a database translation overrides a file translation for the same
// key.
func TestLanguageLineServiceRetrieve(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	useTestLang(t, map[string]map[string]string{
		"en": {
			"auth.failed":   "These credentials do not match our records.",
			"auth.password": "The provided password is incorrect.",
			"auth.throttle": "Too many login attempts.",
		},
	})

	// A full file key resolves to one Translation.
	var result []translations.Translation
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = translations.Retrieve(ctx, "auth.failed", nil)

		return err
	}); err != nil {
		t.Fatalf("retrieving auth.failed: %v", err)
	}
	if len(result) != 1 || result[0].Key != "auth.failed" || result[0].Value != "These credentials do not match our records." {
		t.Errorf("retrieving auth.failed = %+v, want one Translation with the file value", result)
	}

	// A group key resolves to one Translation per leaf, each Key the full
	// leaf key.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = translations.Retrieve(ctx, "auth", nil)

		return err
	}); err != nil {
		t.Fatalf("retrieving auth: %v", err)
	}
	if len(result) != 3 {
		t.Fatalf("retrieving auth = %d translations, want 3", len(result))
	}
	wantKeys := []string{"auth.failed", "auth.password", "auth.throttle"}
	for i, wantKey := range wantKeys {
		if result[i].Key != wantKey {
			t.Errorf("retrieving auth leaf %d key = %q, want %q", i, result[i].Key, wantKey)
		}
	}
	if result[0].Value != "These credentials do not match our records." {
		t.Errorf("retrieving auth.failed value = %q, want the file value", result[0].Value)
	}

	// A database translation overrides the file translation for the same key.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := translations.Create(ctx, translations.LanguageLineInput{
			Group: "auth",
			Key:   "failed",
			Text:  map[string]string{"en": "Database credentials line"},
		})

		return err
	}); err != nil {
		t.Fatalf("creating the database language line: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = translations.Retrieve(ctx, "auth.failed", nil)

		return err
	}); err != nil {
		t.Fatalf("retrieving auth.failed after the database line: %v", err)
	}
	if len(result) != 1 || result[0].Value != "Database credentials line" {
		t.Errorf("retrieving auth.failed = %+v, want the database value", result)
	}
}

// TestLanguageLineServiceRetrieveOfAMissingKey proves the resolver's
// missing-key behaviour: a dotted key that resolves to nothing answers the
// key itself, the way Laravel's __() returns the requested key and
// TranslationService::retrieve wraps it in one TranslationDto; a bare group
// key with no lines answers the empty list, the way the translator answers an
// empty or absent group.
func TestLanguageLineServiceRetrieveOfAMissingKey(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	useTestLang(t, map[string]map[string]string{
		"en": {"auth.failed": "These credentials do not match our records."},
	})

	// A dotted key that resolves to nothing answers the key itself.
	var result []translations.Translation
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = translations.Retrieve(ctx, "missing.key", nil)

		return err
	}); err != nil {
		t.Fatalf("retrieving missing.key: %v", err)
	}
	if len(result) != 1 || result[0].Key != "missing.key" || result[0].Value != "missing.key" {
		t.Errorf("retrieving missing.key = %+v, want one Translation with the key as its value", result)
	}

	// A bare group key with no lines answers the empty list.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = translations.Retrieve(ctx, "nogroup", nil)

		return err
	}); err != nil {
		t.Fatalf("retrieving nogroup: %v", err)
	}
	if len(result) != 0 {
		t.Errorf("retrieving nogroup = %+v, want an empty list", result)
	}
}

// TestLanguageLineServiceIsTenantScoped proves the service is tenant scoped: a
// language line stored on tenant a is invisible to tenant b.
func TestLanguageLineServiceIsTenantScoped(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	createLine(t, client, a, "auth", "only_on_a", true, time.Now())

	assertKeys(t, listKeys(t, client, a, nil, "key", "asc"),
		[]string{"auth.only_on_a"}, "tenant a's lines")
	assertKeys(t, listKeys(t, client, b, nil, "key", "asc"),
		nil, "tenant b's lines")
}