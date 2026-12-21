package compat_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"app/compat"
)

// The tests below pin the language-file converter: ParseLangPHP reads the
// simple array syntax the PHP language files use (comments, use statements,
// nested arrays, Enum::CONST keys), and ConvertLang turns the repository's
// PHP language files into the JSON files compat.T reads.

func TestParseLangPHPReadsTheSimpleArraySyntax(t *testing.T) {
	enums := map[string]string{"TestEnum::ONE": "one_value"}

	src := []byte(`<?php
// A comment.
/* Another comment. */
use App\Enums\TestEnum;

return [
    // Nested groups.
    'group' => [
        'failed' => 'These credentials do not match our records.',
        TestEnum::ONE => 'Resolved through the enum.',
    ],
    'throttle' => "Double \"quoted\" with \n newline.",
    'count' => 3,
    'flag' => true,
];`)

	parsed, err := compat.ParseLangPHP(src, enums)
	if err != nil {
		t.Fatalf("parsing the language file: %v", err)
	}

	group, ok := parsed["group"].(map[string]any)
	if !ok {
		t.Fatalf("the group key holds %T, want a nested array", parsed["group"])
	}
	if group["failed"] != "These credentials do not match our records." {
		t.Errorf("group.failed = %v", group["failed"])
	}
	if group["one_value"] != "Resolved through the enum." {
		t.Errorf("the enum key resolved to %v, want the constant's value", group["one_value"])
	}
	if parsed["throttle"] != "Double \"quoted\" with \n newline." {
		t.Errorf("throttle = %v", parsed["throttle"])
	}
	if parsed["count"] != int64(3) {
		t.Errorf("count = %v, want 3", parsed["count"])
	}
	if parsed["flag"] != true {
		t.Errorf("flag = %v, want true", parsed["flag"])
	}
}

func TestParseLangPHPRejectsWhatItCannotRead(t *testing.T) {
	// A file that reaches for anything but the simple array syntax fails.
	if _, err := compat.ParseLangPHP([]byte(`<?php return array_map('trim', $lines);`), nil); err == nil {
		t.Error("parsing a function call succeeded, want an error")
	}

	// An unknown enum constant fails.
	if _, err := compat.ParseLangPHP([]byte(`<?php return [Unknown::THING => 'x'];`), nil); err == nil {
		t.Error("parsing an unknown constant succeeded, want an error")
	}
}

func TestConvertLangConvertsThePHPFiles(t *testing.T) {
	apiRoot := filepath.Clean(filepath.Join("..", "..", "api"))
	if _, err := os.Stat(filepath.Join(apiRoot, "resources", "lang")); err != nil {
		t.Skipf("the PHP tree is not at %s: %v", apiRoot, err)
	}

	outDir := t.TempDir()
	written, unparseable, err := compat.ConvertLang(apiRoot, outDir)
	if err != nil {
		t.Fatalf("converting the language files: %v", err)
	}

	// Every locale the PHP tree holds converts, and nothing fails to parse.
	for _, locale := range []string{"en", "pl", "zh"} {
		if !contains(written, locale) {
			t.Errorf("the locale %s was not written; written: %v", locale, written)
		}
	}
	if len(unparseable) != 0 {
		t.Errorf("%d files could not be parsed: %v", len(unparseable), unparseable)
	}

	// The golden lines: the app's auth group, the pagination labels and the
	// cmi5 permission names whose keys are enum constants.
	lines := readLangJSON(t, outDir, "en")
	for key, want := range map[string]string{
		"auth.failed":             "These credentials do not match our records.",
		"pagination.previous":     "&laquo; Previous",
		"permissions.cmi5_upload": "Upload cmi5",
	} {
		if lines[key] != want {
			t.Errorf("en %q = %q, want %q", key, lines[key], want)
		}
	}

	lines = readLangJSON(t, outDir, "pl")
	if lines["auth.failed"] != "Błędny login lub hasło." {
		t.Errorf("pl auth.failed = %q", lines["auth.failed"])
	}

	// The JSON group file (resources/lang/pl/pl.json) converts with its
	// group prefix, the way Laravel loads it.
	if lines["pl.30 Days"] != "30 dni" {
		t.Errorf("pl \"pl.30 Days\" = %q, want the group file's line", lines["pl.30 Days"])
	}
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}

	return false
}

func readLangJSON(t *testing.T, dir, locale string) map[string]string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, locale+".json"))
	if err != nil {
		t.Fatalf("reading the converted %s file: %v", locale, err)
	}

	var lines map[string]string
	if err := json.Unmarshal(data, &lines); err != nil {
		t.Fatalf("decoding the converted %s file: %v", locale, err)
	}

	return lines
}
