package compat

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// fallbackLocale is the locale T falls back to when the request's locale
// holds no translation for a key: the PHP config's app.fallback_locale.
const fallbackLocale = "en"

var (
	// langDir is the directory T reads <locale>.json from. The Package sets
	// it from LANG_PATH at registration; tests set it with SetLangDir.
	langDirMu sync.RWMutex
	langDir   = "lang"

	// defaultLocale is the locale a context without one resolves to. The
	// Package sets it from APP_LOCALE at registration.
	defaultLocaleMu sync.RWMutex
	defaultLocale   = "en"

	// loadedLang caches the parsed language files, keyed by directory and
	// locale. The files are build artifacts (lang:convert writes them), so
	// the cache never invalidates.
	loadedLangMu sync.RWMutex
	loadedLang   = map[string]map[string]string{}
)

// SetLangDir sets the directory T reads <locale>.json from.
func SetLangDir(dir string) {
	langDirMu.Lock()
	langDir = dir
	langDirMu.Unlock()
}

// LangDir returns the directory T reads the language files from.
func LangDir() string {
	langDirMu.RLock()
	defer langDirMu.RUnlock()

	return langDir
}

// SetDefaultLocale sets the locale a context without one resolves to.
func SetDefaultLocale(locale string) {
	defaultLocaleMu.Lock()
	defaultLocale = locale
	defaultLocaleMu.Unlock()
}

// DefaultLocale returns the locale a context without one resolves to: the
// PHP config's app.locale, "en".
func DefaultLocale() string {
	defaultLocaleMu.RLock()
	defer defaultLocaleMu.RUnlock()

	return defaultLocale
}

// T translates key in the locale ctx carries, the way the PHP __() helper
// does: it looks the key up in the converted language files
// (api-go/lang/<locale>.json, written by the lang:convert command), falls
// back to the fallback locale "en", and returns the key itself when no file
// holds it. Replacements fill the ":name" placeholders of the line, plus
// their ":Name" and ":NAME" variants, the way Laravel's makeReplacements
// does.
//
//	ctx := r // a request carries the locale the middleware resolved
//	compat.T(ctx, "auth.failed", nil)
//	compat.T(ctx, "courses.enrolled", map[string]string{"course": $title})
func T(ctx context.Context, key string, replacements map[string]string) string {
	locale := Locale(ctx)

	if line, ok := lookup(key, locale); ok {
		return replacePlaceholders(line, replacements)
	}

	if locale != fallbackLocale {
		if line, ok := lookup(key, fallbackLocale); ok {
			return replacePlaceholders(line, replacements)
		}
	}

	// PHP returns the key itself when no language file holds it, with the
	// replacements applied.
	return replacePlaceholders(key, replacements)
}

// Load returns the parsed language file for locale, the way T reads it: the
// region of a locale never names a language file, so "pl-PL" reads the "pl"
// files, and a locale without a file yields an empty map. The result is
// cached; the files are build artifacts that lang:convert writes. Packages
// that merge file translations with database translations use it to read a
// whole locale at once, which T's single-key lookup cannot express.
func Load(locale string) map[string]string {
	return loadLang(locale)
}

// Replace fills the ":name" placeholders of line, the way T does: every
// replacement key also matches its ucfirst (":Name") and upper (":NAME")
// variants, and the longest placeholder wins at each position. Packages that
// translate values they did not read from a language file use it to apply
// the same replacements T applies.
func Replace(line string, replacements map[string]string) string {
	return replacePlaceholders(line, replacements)
}

// lookup returns the translation key holds in one locale's language file.
func lookup(key, locale string) (string, bool) {
	lines := loadLang(locale)
	line, ok := lines[key]

	return line, ok
}

// loadLang reads and caches langDir/<locale>.json. A locale without a file
// caches an empty map, so a missing file is read once.
//
// The region of a locale never names a language file: the PHP translation
// loader reads the base language's files, TranslationLoaderManager::load
// doing $fileLocale = Str::before($locale, '-'), so a request in "pl-PL"
// reads the "pl" files. Strip the region here the same way; a locale that
// carries no region is left alone.
func loadLang(locale string) map[string]string {
	if base, _, hasRegion := strings.Cut(locale, "-"); hasRegion {
		locale = base
	}

	dir := LangDir()
	cacheKey := dir + "\x00" + locale

	loadedLangMu.RLock()
	lines, ok := loadedLang[cacheKey]
	loadedLangMu.RUnlock()
	if ok {
		return lines
	}

	lines = readLangFile(filepath.Join(dir, locale+".json"))

	loadedLangMu.Lock()
	loadedLang[cacheKey] = lines
	loadedLangMu.Unlock()

	return lines
}

// readLangFile reads one converted language file. A missing or unreadable
// file yields an empty map: PHP's loader behaves the same, the locale then
// simply holds no lines.
func readLangFile(path string) map[string]string {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}
	}

	var lines map[string]string
	if err := json.Unmarshal(data, &lines); err != nil {
		return map[string]string{}
	}

	return lines
}

// hasLangFile reports whether the language directory holds locale's file.
func hasLangFile(locale string) bool {
	_, err := os.Stat(filepath.Join(LangDir(), locale+".json"))

	return err == nil
}

// replacePlaceholders fills the ":name" placeholders of line, the way
// Laravel's makeReplacements does: every replacement key also matches its
// ucfirst (":Name") and upper (":NAME") variants. It walks line once and
// replaces the longest placeholder at each position, the way PHP's strtr
// does, so a replaced value never feeds another placeholder.
func replacePlaceholders(line string, replacements map[string]string) string {
	if len(replacements) == 0 {
		return line
	}

	type pair struct{ from, to string }

	pairs := make([]pair, 0, len(replacements)*3)
	for key, value := range replacements {
		pairs = append(pairs,
			pair{":" + key, value},
			pair{":" + ucfirst(key), ucfirst(value)},
			pair{":" + strings.ToUpper(key), strings.ToUpper(value)},
		)
	}

	// Longest placeholders first, so ":firstName" wins over ":first".
	sort.SliceStable(pairs, func(i, j int) bool {
		return len(pairs[i].from) > len(pairs[j].from)
	})

	var out strings.Builder
	for i := 0; i < len(line); {
		replaced := false
		for _, p := range pairs {
			if p.from != "" && strings.HasPrefix(line[i:], p.from) {
				out.WriteString(p.to)
				i += len(p.from)
				replaced = true

				break
			}
		}
		if !replaced {
			_, size := utf8.DecodeRuneInString(line[i:])
			out.WriteString(line[i : i+size])
			i += size
		}
	}

	return out.String()
}

// ucfirst upper-cases the first rune of s, the way Laravel's Str::ucfirst
// does.
func ucfirst(s string) string {
	for i, r := range s {
		return string(unicode.ToUpper(r)) + s[i+utf8.RuneLen(r):]
	}

	return s
}
