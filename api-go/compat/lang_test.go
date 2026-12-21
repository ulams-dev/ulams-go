package compat_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"go.laravel.com/web"

	"app/compat"
)

// The tests below pin compat.T to the PHP translation behaviour: the
// __() helper reads the converted language files, falls back to the
// fallback locale "en", returns the key itself when no file holds it, and
// fills the ":name" placeholders (plus their ":Name" and ":NAME" variants)
// the way Laravel's makeReplacements does. The locale comes from the
// AcceptLanguage middleware: the X-Locale header first, then the best match
// in Accept-Language, then the default locale.

// writeLangFile writes one locale's JSON into dir.
func writeLangFile(t *testing.T, dir, locale string, lines map[string]string) {
	t.Helper()

	data, err := json.Marshal(lines)
	if err != nil {
		t.Fatalf("marshalling the language file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, locale+".json"), data, 0o644); err != nil {
		t.Fatalf("writing the language file: %v", err)
	}
}

// useTestLang points the translation lookup at a temporary language
// directory holding the given locales, and restores the previous directory
// when the test ends.
func useTestLang(t *testing.T, locales map[string]map[string]string) {
	t.Helper()

	dir := t.TempDir()
	for locale, lines := range locales {
		writeLangFile(t, dir, locale, lines)
	}

	previous := compat.LangDir()
	compat.SetLangDir(dir)
	t.Cleanup(func() { compat.SetLangDir(previous) })
}

func TestTTranslatesInTheRequestLocale(t *testing.T) {
	useTestLang(t, map[string]map[string]string{
		"en": {"greeting": "Hello"},
		"pl": {"greeting": "Witaj"},
	})

	if got := compat.T(compat.WithLocale(context.Background(), "pl"), "greeting", nil); got != "Witaj" {
		t.Errorf("T in pl = %q, want %q", got, "Witaj")
	}
	if got := compat.T(compat.WithLocale(context.Background(), "en"), "greeting", nil); got != "Hello" {
		t.Errorf("T in en = %q, want %q", got, "Hello")
	}

	// A context without a locale resolves to the default locale, "en", the
	// way the PHP application runs in app.locale.
	if got := compat.T(context.Background(), "greeting", nil); got != "Hello" {
		t.Errorf("T without a locale = %q, want %q", got, "Hello")
	}
}

func TestTFallsBackToTheFallbackLocale(t *testing.T) {
	useTestLang(t, map[string]map[string]string{
		"en": {"only_in_en": "English line"},
		"pl": {"greeting": "Witaj"},
	})

	// The pl language file holds no "only_in_en"; PHP falls back to the
	// fallback locale and answers the English line.
	ctx := compat.WithLocale(context.Background(), "pl")
	if got := compat.T(ctx, "only_in_en", nil); got != "English line" {
		t.Errorf("T with the fallback = %q, want %q", got, "English line")
	}
}

func TestTReturnsTheKeyWhenNoFileHoldsIt(t *testing.T) {
	useTestLang(t, map[string]map[string]string{
		"en": {"greeting": "Hello"},
	})

	ctx := compat.WithLocale(context.Background(), "en")
	if got := compat.T(ctx, "missing.key", nil); got != "missing.key" {
		t.Errorf("T for a missing key = %q, want the key itself", got)
	}

	// The replacements apply to the returned key too, the way PHP's
	// Translator::get does.
	got := compat.T(ctx, "missing :name key", map[string]string{"name": "Alice"})
	if got != "missing Alice key" {
		t.Errorf("T for a missing key with replacements = %q, want %q", got, "missing Alice key")
	}
}

func TestTFillsPlaceholdersLikeMakeReplacements(t *testing.T) {
	useTestLang(t, map[string]map[string]string{
		"en": {
			"throttle": "Too many attempts. Try again in :seconds seconds.",
			"welcome":  "Hello :name, welcome to :place.",
			"caps":     "Hi :NAME!",
		},
	})

	ctx := compat.WithLocale(context.Background(), "en")

	got := compat.T(ctx, "throttle", map[string]string{"seconds": "5"})
	if want := "Too many attempts. Try again in 5 seconds."; got != want {
		t.Errorf("T with a placeholder = %q, want %q", got, want)
	}

	// Laravel's makeReplacements fills the ":name", ":Name" and ":NAME"
	// variants of every replacement key.
	got = compat.T(ctx, "welcome", map[string]string{"name": "Alice", "place": "ULAMS"})
	if want := "Hello Alice, welcome to ULAMS."; got != want {
		t.Errorf("T with two placeholders = %q, want %q", got, want)
	}

	// A line carrying the upper-case variant is filled by the lower-case
	// replacement key, with the value upper-cased.
	got = compat.T(ctx, "caps", map[string]string{"name": "alice"})
	if want := "Hi ALICE!"; got != want {
		t.Errorf("T with the :NAME variant = %q, want %q", got, want)
	}

	// A line carrying the ucfirst variant is filled too.
	useTestLang(t, map[string]map[string]string{
		"en": {"named": "Dear :Name"},
	})
	got = compat.T(compat.WithLocale(context.Background(), "en"), "named", map[string]string{"name": "alice"})
	if want := "Dear Alice"; got != want {
		t.Errorf("T with the :Name variant = %q, want %q", got, want)
	}
}

func TestTStripsTheLocaleRegionLikeThePHPLoader(t *testing.T) {
	useTestLang(t, map[string]map[string]string{
		"en": {"greeting": "Hello"},
		"pl": {"greeting": "Witaj"},
	})

	// The PHP TranslationLoaderManager::load reads Str::before($locale, '-'),
	// so a request in "pl-PL" answers the "pl" files.
	ctx := compat.WithLocale(context.Background(), "pl-PL")
	if got := compat.T(ctx, "greeting", nil); got != "Witaj" {
		t.Errorf("T in pl-PL = %q, want the pl line %q", got, "Witaj")
	}

	// A region the language directory does not hold falls through to the
	// fallback locale, the way PHP's localeArray does.
	ctx = compat.WithLocale(context.Background(), "xx-YY")
	if got := compat.T(ctx, "greeting", nil); got != "Hello" {
		t.Errorf("T in xx-YY = %q, want the en fallback %q", got, "Hello")
	}
}

func TestTReadsTheConvertedPHPFiles(t *testing.T) {
	// The repository's converted language files, written by lang:convert.
	compat.SetLangDir("../lang")

	if got := compat.T(compat.WithLocale(context.Background(), "en"), "auth.failed", nil); got != "These credentials do not match our records." {
		t.Errorf("T auth.failed in en = %q", got)
	}
	if got := compat.T(compat.WithLocale(context.Background(), "pl"), "auth.failed", nil); got != "Błędny login lub hasło." {
		t.Errorf("T auth.failed in pl = %q", got)
	}

	// The throttle line carries the :seconds placeholder.
	got := compat.T(compat.WithLocale(context.Background(), "en"), "auth.throttle", map[string]string{"seconds": "60"})
	if want := "Too many login attempts. Please try again in 60 seconds."; got != want {
		t.Errorf("T auth.throttle = %q, want %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// The AcceptLanguage middleware.
// ---------------------------------------------------------------------------

// localeOf runs the AcceptLanguage middleware over a request and returns the
// locale the request carries afterwards.
func localeOf(t *testing.T, headers map[string]string) string {
	t.Helper()

	r := web.NewRequest(httptest.NewRequest("GET", "/api/thing", nil))
	for name, value := range headers {
		r.Header.Set(name, value)
	}

	middleware := compat.AcceptLanguage{}
	response := middleware.Handle(r, func(next *web.Request) *web.Response {
		return web.JSON(map[string]string{"locale": compat.Locale(next)})
	})

	var body struct {
		Locale string `json:"locale"`
	}
	if err := json.Unmarshal(response.Body, &body); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}

	return body.Locale
}

func TestAcceptLanguageReadsTheHeaders(t *testing.T) {
	useTestLang(t, map[string]map[string]string{
		"en": {"greeting": "Hello"},
		"pl": {"greeting": "Witaj"},
	})

	// The X-Locale header wins, the way the PHP middleware reads it first.
	if got := localeOf(t, map[string]string{"X-Locale": "pl"}); got != "pl" {
		t.Errorf("X-Locale pl = %q, want pl", got)
	}

	// X-Locale wins over Accept-Language.
	if got := localeOf(t, map[string]string{"X-Locale": "pl", "Accept-Language": "en"}); got != "pl" {
		t.Errorf("X-Locale over Accept-Language = %q, want pl", got)
	}

	// Without X-Locale the best match in Accept-Language wins.
	if got := localeOf(t, map[string]string{"Accept-Language": "pl"}); got != "pl" {
		t.Errorf("Accept-Language pl = %q, want pl", got)
	}

	// Quality values order the candidates.
	if got := localeOf(t, map[string]string{"Accept-Language": "en;q=0.3, pl;q=0.9"}); got != "pl" {
		t.Errorf("Accept-Language with q values = %q, want pl", got)
	}

	// A region the language directory does not hold matches its base
	// language, the way the PHP loader strips the region.
	if got := localeOf(t, map[string]string{"Accept-Language": "pl-PL"}); got != "pl" {
		t.Errorf("Accept-Language pl-PL = %q, want pl", got)
	}

	// No usable header: the default locale.
	if got := localeOf(t, map[string]string{}); got != "en" {
		t.Errorf("no header = %q, want the default locale en", got)
	}
	if got := localeOf(t, map[string]string{"Accept-Language": "xx-YY"}); got != "en" {
		t.Errorf("unknown Accept-Language = %q, want the default locale en", got)
	}

	// A header value that cannot escape the language directory is kept as
	// the locale but holds no file, so the default answers.
	if got := localeOf(t, map[string]string{"X-Locale": "../../etc/passwd"}); got != "etcpasswd" {
		t.Errorf("X-Locale with a path = %q, want the sanitized value", got)
	}
}

func TestLocaleDefaultsToTheDefaultLocale(t *testing.T) {
	// A context without a locale — a job or a command context — resolves to
	// the default locale, the way the PHP application runs in app.locale.
	if got := compat.Locale(context.Background()); got != "en" {
		t.Errorf("Locale of a bare context = %q, want en", got)
	}

	// The default locale is configurable, the way APP_LOCALE configures it.
	compat.SetDefaultLocale("pl")
	t.Cleanup(func() { compat.SetDefaultLocale("en") })

	if got := compat.Locale(context.Background()); got != "pl" {
		t.Errorf("Locale after SetDefaultLocale = %q, want pl", got)
	}
}
