package auth

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"app/tenancy"
)

// TokenScopes is the scope vocabulary and the route map of scoped personal
// access tokens (ADR 0074), the Go port of
// Ulams\Auth\Support\TokenScopes (api/packages/auth/src/Support/TokenScopes.php).
//
// A scope is `<area>:read` or `<area>:write` (write implies read) or `*`.
// Scopes only narrow what the user's own permissions allow; they never grant
// anything. The route → scope area map lives in token_scopes_data.go,
// generated from api/packages/auth/resources/token-scopes.php by
// api-go/auth/tokenscopesgen.

// TokenAreas are the PHP TokenScopes::AREAS values: the scope areas a scoped
// token can carry. The map's two pseudo areas, public (any valid scoped token
// may call it) and none (never callable with a scoped token), are not areas
// of their own.
var TokenAreas = []string{
	"courses", "users", "enrolments", "settings", "events", "certificates", "commerce",
	"reports", "lti", "builder", "living-course", "learner", "tokens", "webhooks", "platform", "identity", "scim",
}

// TokenPresetOrder is the PHP TokenScopes::PRESETS key order: the preset
// names a token request may carry with an `@` prefix.
var TokenPresetOrder = []string{"read-only", "author", "admin", "learner", "ci"}

// tokenPresets are the PHP TokenScopes::PRESETS values: the scope lists the
// `@<name>` presets expand to.
var tokenPresets = map[string][]string{
	"read-only": {
		"courses:read", "users:read", "enrolments:read", "settings:read", "events:read", "certificates:read",
		"commerce:read", "reports:read", "lti:read", "builder:read", "living-course:read", "learner:read", "tokens:read", "webhooks:read",
	},
	"author": {"courses:write", "builder:write", "living-course:write", "reports:read"},
	"admin":  {"*"},
	"learner": {"learner:write"},
	"ci":      {"courses:write", "builder:write", "living-course:write"},
}

// AllScopes returns every valid scope, `*` last, the PHP
// TokenScopes::all().
func AllScopes() []string {
	scopes := make([]string, 0, 2*len(TokenAreas)+1)
	for _, area := range TokenAreas {
		scopes = append(scopes, area+":read", area+":write")
	}
	scopes = append(scopes, "*")

	return scopes
}

// Presets returns the PHP TokenScopes::presets(): the preset name → scope
// list map.
func Presets() map[string][]string {
	presets := make(map[string][]string, len(tokenPresets))
	for name, scopes := range tokenPresets {
		presets[name] = slices.Clone(scopes)
	}

	return presets
}

// Normalize validates, de-duplicates and sorts a scope list, the PHP
// TokenScopes::normalize(): a preset name (`@author`) expands, an unknown
// scope or preset is an error, `*` absorbs everything else, and a token needs
// at least one scope. The error messages are the PHP ones.
func Normalize(scopes []string) ([]string, error) {
	var out []string

	for _, scope := range scopes {
		scope = strings.TrimSpace(scope)

		if strings.HasPrefix(scope, "@") {
			preset, ok := tokenPresets[scope[1:]]
			if !ok {
				return nil, fmt.Errorf("Unknown scope preset %s.", scope)
			}

			out = append(out, preset...)

			continue
		}

		if !slices.Contains(AllScopes(), scope) {
			return nil, fmt.Errorf("Unknown scope %s.", scope)
		}

		out = append(out, scope)
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("A token needs at least one scope.")
	}

	slices.Sort(out)
	out = slices.Compact(out)

	if slices.Contains(out, "*") {
		return []string{"*"}, nil
	}

	return out, nil
}

// Allows reports whether the granted scope list lets a request needing area
// at the given level through, the PHP TokenScopes::allows(): `*` or
// `<area>:write` passes a write, `<area>:read` passes a read.
func Allows(granted []string, area string, write bool) bool {
	if slices.Contains(granted, "*") || slices.Contains(granted, area+":write") {
		return true
	}

	return !write && slices.Contains(granted, area+":read")
}

// Covers reports whether every scope in requested is already covered by
// granted — no escalation, the PHP TokenScopes::covers().
func Covers(granted, requested []string) bool {
	for _, scope := range requested {
		if scope == "*" {
			if !slices.Contains(granted, "*") {
				return false
			}

			continue
		}

		area, level, _ := strings.Cut(scope, ":")
		if level == "" {
			level = "read"
		}

		if !Allows(granted, area, level == "write") {
			return false
		}
	}

	return true
}

// HasPlatformScope reports whether the list carries an explicit `platform:*`
// scope; `*` alone does not count, the PHP TokenScopes::hasPlatformScope().
func HasPlatformScope(scopes []string) bool {
	return slices.ContainsFunc(scopes, func(scope string) bool {
		return strings.HasPrefix(scope, "platform:")
	})
}

// IsPlatformHost reports whether host is one of the ulams_tenancy.platform_hosts
// the tenancy package registered, the PHP TokenScopes::isPlatformHost().
func IsPlatformHost(ctx context.Context, host string) bool {
	config := tenancy.ConfigFrom(ctx)

	return slices.Contains(config.PlatformHosts, strings.ToLower(host))
}

// MaxDays is the longest lifetime of a new token in days: 365, 30 on a
// platform host, the PHP TokenScopes::maxDays().
func MaxDays(ctx context.Context, host string) int {
	if IsPlatformHost(ctx, host) {
		return 30
	}

	return 365
}

// ScopeResource is the `resource` option of a scope map entry: the route
// parameter a resource-limited token names, with the optional prefix the id
// carries in the URL and the flag that lets the family's routes naming none
// through.
type ScopeResource struct {
	Param    string
	Prefix   string
	Optional bool
}

// ScopeEntry is one `[pattern, area, options?]` entry of the route → scope
// area map, the Go shape of a token-scopes.php entry.
type ScopeEntry struct {
	// Pattern is the route URI pattern; its `*` matches any run of
	// characters, `/` included.
	Pattern string
	// Area is the scope area the pattern needs: a TokenAreas value, or
	// the pseudo areas public and none.
	Area string
	// Methods restricts the entry to these HTTP methods; nil matches
	// every method.
	Methods []string
	// Level is the entry's `level` option, "read" or "write", for the
	// few endpoints whose HTTP method does not tell whether they
	// change data; empty derives it from the method.
	Level string
	// Resource is the entry's `resource` option; nil when the entry
	// names none.
	Resource *ScopeResource
}

// ScopeRequirement is what a route needs of a scoped token, the PHP
// TokenScopes::requirement()'s return value.
type ScopeRequirement struct {
	// Area is the scope area the route needs.
	Area string
	// Write reports whether the route needs `<area>:write` rather
	// than `<area>:read`.
	Write bool
	// Resource is the entry's resource option; nil when the route
	// names none.
	Resource *ScopeResource
}

// ScopeMap returns the route → scope area map, the PHP TokenScopes::map().
func ScopeMap() []ScopeEntry {
	return slices.Clone(tokenScopeMap)
}

// Requirement resolves what a scoped token needs to call the route at uri
// with the given HTTP method, the PHP TokenScopes::requirement(): the first
// map entry whose pattern matches the URI (and whose methods, when it names
// any, carry the method) wins; GET, HEAD and OPTIONS are reads unless the
// entry's level says otherwise. A nil answer means the route is not in the
// map and a scoped token is denied it (fail closed).
func Requirement(uri, method string) *ScopeRequirement {
	method = strings.ToUpper(method)
	uri = strings.TrimLeft(uri, "/")

	for _, entry := range tokenScopeMap {
		if !strIs(entry.Pattern, uri) {
			continue
		}

		if entry.Methods != nil && !slices.Contains(entry.Methods, method) {
			continue
		}

		write := !slices.Contains([]string{"GET", "HEAD", "OPTIONS"}, method)
		switch entry.Level {
		case "read":
			write = false
		case "write":
			write = true
		}

		return &ScopeRequirement{Area: entry.Area, Write: write, Resource: entry.Resource}
	}

	return nil
}

// PassportScopes returns every scope registered with Passport so personal
// access tokens can carry it, the PHP TokenScopes::passportScopes(): all
// scopes but `*`.
func PassportScopes() []string {
	scopes := AllScopes()

	return slices.Delete(scopes, len(scopes)-1, len(scopes))
}

// AuditsReads reports whether the area's reads are audited as data access
// (users, reports), the PHP TokenScopes::auditsReads().
func AuditsReads(area string) bool {
	return slices.Contains([]string{"users", "reports"}, area)
}

// strIs is the Go counterpart of Laravel's Str::is, the matcher the PHP
// TokenScopes::requirement() runs: the pattern's `*` matches any run of
// characters, `/` included, everything else is literal, the match is
// case-insensitive, and an empty value never matches. The data file's
// patterns carry `*` as their only wildcard.
func strIs(pattern, value string) bool {
	if pattern == "" || value == "" {
		return false
	}

	p := strings.ToLower(pattern)
	v := strings.ToLower(value)

	segments := strings.Split(p, "*")
	if len(segments) == 1 {
		return v == segments[0]
	}

	// The first segment must open the value and the last one close it,
	// without overlapping; the middle ones appear in order between them.
	pos := len(segments[0])
	end := len(v) - len(segments[len(segments)-1])

	if !strings.HasPrefix(v, segments[0]) || !strings.HasSuffix(v, segments[len(segments)-1]) || pos > end {
		return false
	}

	for _, segment := range segments[1 : len(segments)-1] {
		index := strings.Index(v[pos:end], segment)
		if index < 0 {
			return false
		}

		pos += index + len(segment)
	}

	return true
}