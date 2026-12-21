// Package compat holds the small helpers the ported packages need for PHP
// Laravel features Laravel Go does not have, so that every ported package
// answers the same JSON as the PHP API:
//
//   - OK, Error and Paginated build the UlamsBaseController envelopes
//     ({"success", "message", "data"}, the sendError shape, and the
//     paginated {"success", "data", "meta", "message"} shape).
//   - NotDeleted, OnlyTrashed, WithTrashed, SoftDelete and Restore replace
//     Eloquent's SoftDeletes trait.
//   - T translates keys from the PHP language files converted to
//     api-go/lang/<locale>.json, in the locale the request carries.
//   - PerPage, Page and Order parse the per_page, page, order_by and order
//     query parameters the way the PHP endpoints read them.
//
// The PHP reference is api/packages/core/src/Http/Controllers/UlamsBaseController.php
// (the envelopes), api/packages/translations/src/Http/Middleware/AcceptLanguage.php
// (the locale) and api/resources/lang plus api/packages/*/resources/lang (the
// language files, converted by the lang:convert command).
package compat

import (
	"context"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/web"
)

// Package installs the compat helpers that need wiring: the AcceptLanguage
// middleware that sets the request's locale, and the language directory and
// default locale settings. Install it with laravel.Options.Packages.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the AcceptLanguage middleware and reads the language
// directory (LANG_PATH, default "lang") and the default locale (APP_LOCALE,
// default "en", the PHP config's app.locale). Laravel may call it more than
// once; every call produces the same registrations.
func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	SetLangDir(env.String("LANG_PATH", "lang"))
	SetDefaultLocale(env.String("APP_LOCALE", "en"))

	app.Middleware(func(m *laravel.Middleware) {
		m.Global.Append(AcceptLanguage{})
	})

	return nil
}

// localeKey is the private key the AcceptLanguage middleware stores the
// locale under; Locale reads it back.
type localeKey struct{}

// WithLocale returns ctx carrying locale, the way the PHP
// AcceptLanguage middleware sets the application locale with App::setLocale.
func WithLocale(ctx context.Context, locale string) context.Context {
	return context.WithValue(ctx, localeKey{}, locale)
}

// Locale returns the locale ctx carries: the one the AcceptLanguage
// middleware resolved for the request, or the default locale when ctx
// carries none (a job or a command context, which the PHP application also
// runs in the default locale).
func Locale(ctx context.Context) string {
	if locale, ok := ctx.Value(localeKey{}).(string); ok && locale != "" {
		return locale
	}

	return DefaultLocale()
}

// AcceptLanguage sets the request's locale the way the PHP
// Ulams\Translations\Http\Middleware\AcceptLanguage does: the X-Locale
// header wins, then the best match in the Accept-Language header, then the
// default locale. Handlers read it with Locale; T translates with it.
type AcceptLanguage struct{}

func (AcceptLanguage) Handle(r *web.Request, next web.Next) *web.Response {
	return next(r.WithContext(WithLocale(r.Context(), resolveLocale(r))))
}

// resolveLocale picks the locale a request asks for: the X-Locale header
// (the PHP middleware reads it first), then the best available match in
// Accept-Language, then the default locale.
func resolveLocale(r *web.Request) string {
	if locale := sanitizeLocale(r.Header.Get("X-Locale")); locale != "" {
		return locale
	}

	if locale := negotiate(r.Header.Get("Accept-Language")); locale != "" {
		return locale
	}

	return DefaultLocale()
}

// sanitizeLocale keeps the characters a locale may carry, so the value can
// never escape the language directory when it names a file.
func sanitizeLocale(locale string) string {
	locale = strings.TrimSpace(locale)

	var b strings.Builder
	for _, r := range locale {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}

	return b.String()
}

// negotiate returns the first locale the Accept-Language header prefers
// that the language directory holds, trying each tag as written and then
// its base language ("pl-PL" matches "pl"), the way Laravel's
// getPreferredLanguage does. It returns "" when none matches.
func negotiate(header string) string {
	type candidate struct {
		tag string
		q   float64
	}

	var candidates []candidate
	for _, part := range strings.Split(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		tag = sanitizeLocale(tag)
		if tag == "" {
			continue
		}

		q := 1.0
		for _, param := range strings.Split(params, ";") {
			if name, value, ok := strings.Cut(strings.TrimSpace(param), "="); ok && strings.EqualFold(strings.TrimSpace(name), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
					q = parsed
				}
			}
		}

		candidates = append(candidates, candidate{tag: tag, q: q})
	}

	// Highest quality first; ties keep the header's order.
	for i := 1; i < len(candidates); i++ {
		for j := i; j > 0 && candidates[j].q > candidates[j-1].q; j-- {
			candidates[j], candidates[j-1] = candidates[j-1], candidates[j]
		}
	}

	for _, c := range candidates {
		if hasLangFile(c.tag) {
			return c.tag
		}
		if base, _, hasBase := strings.Cut(c.tag, "-"); hasBase {
			base = sanitizeLocale(base)
			if base != "" && hasLangFile(base) {
				return base
			}
		}
	}

	return ""
}
