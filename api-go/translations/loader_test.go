package translations_test

import (
	"context"
	"testing"

	"app/compat"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
	"app/translations"
)

// The PHP package's translation loader is Spatie's TranslationLoaderManager,
// overridden by Ulams\Translations\Translations\TranslationLoaderManager: it
// strips the locale region (pl-PL → pl), loads the file translations, merges
// the database translations from language_lines (array_replace_recursive, the
// database wins) and falls back gracefully when the table is absent. The Go
// port replaces that loader with the Retrieve resolver's direct
// language_lines query (task 101602, entry 6); these tests port the package's
// two PHPUnit loader tests against it. See
// port/packages/translations/deviations.md.

// TestTranslationLoaderByKey is the port of TranslationLoaderTest
// (api/packages/translations/tests/TranslationLoader/TranslationLoaderTest.php):
// create a language_lines row (group validation, key attributes.last_name,
// text {en: "last name", pl: "nazwisko"}), resolve validation.attributes.last_name
// in en and in pl, and assert the database value comes back.
//
// The test also stores a conflicting file translation for the same key, so
// the assertion proves the database value overrides the file translation, the
// way array_replace_recursive does in TranslationLoaderManager::load.
func TestTranslationLoaderByKey(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// File translations that conflict with the database line.
	useTestLang(t, map[string]map[string]string{
		"en": {"validation.attributes.last_name": "File last name"},
		"pl": {"validation.attributes.last_name": "Plik nazwisko"},
	})

	// The database line the PHP test creates with LanguageLine::create.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := translations.Create(ctx, translations.LanguageLineInput{
			Group: "validation",
			Key:   "attributes.last_name",
			Text:  map[string]string{"en": "last name", "pl": "nazwisko"},
		})

		return err
	}); err != nil {
		t.Fatalf("creating the language line: %v", err)
	}

	for _, want := range []struct{ locale, value string }{
		{"en", "last name"},
		{"pl", "nazwisko"},
	} {
		var result []translations.Translation
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			ctx = compat.WithLocale(ctx, want.locale)

			var err error
			result, err = translations.Retrieve(ctx, "validation.attributes.last_name", nil)

			return err
		}); err != nil {
			t.Fatalf("retrieving validation.attributes.last_name in %s: %v", want.locale, err)
		}

		if len(result) != 1 || result[0].Value != want.value {
			t.Errorf("retrieving validation.attributes.last_name in %s = %+v, want %q",
				want.locale, result, want.value)
		}
	}
}

// TestTranslationManagerStripsRegion is the port of TranslationManagerTest
// (api/packages/translations/tests/TranslationManager/TranslationManagerTest.php):
// a file translation plus a pl-PL locale — the region is stripped and the
// file translation is used. The Go port resolves a pl-PL request through the
// Retrieve resolver against the pl language file.
func TestTranslationManagerStripsRegion(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// A file translation in the pl language file, the way the PHP test writes
	// lang/pl/validation.php.
	useTestLang(t, map[string]map[string]string{
		"pl": {"validation.unique": "Test unique translated"},
	})

	// A pl-PL request: the region is stripped and the pl file translation is
	// used.
	var result []translations.Translation
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		ctx = compat.WithLocale(ctx, "pl-PL")

		var err error
		result, err = translations.Retrieve(ctx, "validation.unique", nil)

		return err
	}); err != nil {
		t.Fatalf("retrieving validation.unique: %v", err)
	}

	if len(result) != 1 || result[0].Value != "Test unique translated" {
		t.Errorf("retrieving validation.unique in pl-PL = %+v, want the pl file translation", result)
	}
}