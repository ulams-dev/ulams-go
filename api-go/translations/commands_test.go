package translations_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"app/compat"
	"app/tests"
)

// TestMergeTranslationsOfPermissions is the port of
// MergeTranslationsOfPermissionsCommandTest
// (api/packages/translations/tests/Command/MergeTranslationsOfPermissionsCommandTest.php):
// run the command, then assert every configured language's lang file holds
// all six translation_* permission keys.
//
// The PHP command writes per-language PHP files under
// ulams_translations.lang_path; the Go command regenerates the converted
// JSON language files compat reads (compat.LangDir()), so the test points
// the lang directory at a temporary directory, runs the command into it and
// reads the generated files back.
func TestMergeTranslationsOfPermissions(t *testing.T) {
	client := tests.New(t)

	dir := t.TempDir()
	previous := compat.LangDir()
	compat.SetLangDir(dir)
	t.Cleanup(func() { compat.SetLangDir(previous) })

	client.Command("translations:merge-permissions").AssertSuccessful()

	// The six permission keys the PHP TranslationsPermissionsEnum declares,
	// each stored in the converted language files under its group prefix.
	keys := []string{
		"permissions.translation_list",
		"permissions.translation_create",
		"permissions.translation_read",
		"permissions.translation_update",
		"permissions.translation_delete",
		"permissions.translation_list_readonly",
	}

	for _, language := range []string{"en", "pl"} {
		data, err := os.ReadFile(filepath.Join(dir, language+".json"))
		if err != nil {
			t.Fatalf("reading the %s language file: %v", language, err)
		}

		var lines map[string]string
		if err := json.Unmarshal(data, &lines); err != nil {
			t.Fatalf("parsing the %s language file: %v", language, err)
		}

		for _, key := range keys {
			if _, ok := lines[key]; !ok {
				t.Errorf("the %s language file is missing %q", language, key)
			}
		}
	}
}