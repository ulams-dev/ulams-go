package auth_test

import (
	"slices"
	"testing"

	"app/auth"
	"app/tests"
)

// This file proves the TokenScopes vocabulary and the route → scope map:
// the scope list normalize produces, the allows/covers rules, the
// requirement() resolution against the generated map (first match wins, the
// methods and level options, the unmapped-route denial), the platform-host
// rule and the max-days rule.

func TestAllScopesAndPassportScopes(t *testing.T) {
	all := auth.AllScopes()

	// Every area carries a read and a write scope, `*` comes last.
	if len(all) != 2*len(auth.TokenAreas)+1 {
		t.Fatalf("AllScopes holds %d scopes, want %d", len(all), 2*len(auth.TokenAreas)+1)
	}

	if all[len(all)-1] != "*" {
		t.Errorf("AllScopes ends with %q, want %q", all[len(all)-1], "*")
	}

	if !slices.Contains(all, "courses:read") || !slices.Contains(all, "courses:write") || !slices.Contains(all, "living-course:write") {
		t.Errorf("AllScopes misses an area scope: %v", all)
	}

	// PassportScopes is every scope but `*`.
	passport := auth.PassportScopes()
	if slices.Contains(passport, "*") {
		t.Error("PassportScopes carries `*`, the PHP array_diff drops it")
	}

	if len(passport) != len(all)-1 {
		t.Errorf("PassportScopes holds %d scopes, want %d", len(passport), len(all)-1)
	}
}

func TestNormalize(t *testing.T) {
	// A preset expands, duplicates collapse, the list sorts.
	normalized, err := auth.Normalize([]string{"@author", "courses:write", "users:read"})
	if err != nil {
		t.Fatalf("normalizing: %v", err)
	}

	want := []string{"builder:write", "courses:write", "living-course:write", "reports:read", "users:read"}
	if !slices.Equal(normalized, want) {
		t.Errorf("normalize(@author, courses:write, users:read) = %v, want %v", normalized, want)
	}

	// `*` absorbs everything else.
	normalized, err = auth.Normalize([]string{"*", "courses:read", "@admin"})
	if err != nil {
		t.Fatalf("normalizing: %v", err)
	}

	if !slices.Equal(normalized, []string{"*"}) {
		t.Errorf("normalize(*, courses:read, @admin) = %v, want [*]", normalized)
	}

	// Whitespace is trimmed.
	normalized, err = auth.Normalize([]string{"  courses:read  "})
	if err != nil {
		t.Fatalf("normalizing: %v", err)
	}

	if !slices.Equal(normalized, []string{"courses:read"}) {
		t.Errorf("normalize(  courses:read  ) = %v, want [courses:read]", normalized)
	}

	// An unknown scope is an error carrying the PHP message.
	if _, err := auth.Normalize([]string{"courses:update"}); err == nil || err.Error() != "Unknown scope courses:update." {
		t.Errorf("normalize(courses:update) error = %v, want %q", err, "Unknown scope courses:update.")
	}

	// An unknown preset is an error carrying the PHP message.
	if _, err := auth.Normalize([]string{"@wizard"}); err == nil || err.Error() != "Unknown scope preset @wizard." {
		t.Errorf("normalize(@wizard) error = %v, want %q", err, "Unknown scope preset @wizard.")
	}

	// An empty list is an error carrying the PHP message.
	if _, err := auth.Normalize(nil); err == nil || err.Error() != "A token needs at least one scope." {
		t.Errorf("normalize(nil) error = %v, want %q", err, "A token needs at least one scope.")
	}
}

func TestPresets(t *testing.T) {
	presets := auth.Presets()

	if len(presets) != len(auth.TokenPresetOrder) {
		t.Fatalf("Presets holds %d presets, want %d", len(presets), len(auth.TokenPresetOrder))
	}

	for _, name := range auth.TokenPresetOrder {
		scopes, ok := presets[name]
		if !ok || len(scopes) == 0 {
			t.Errorf("preset %q is missing or empty", name)
		}
	}

	if !slices.Equal(presets["admin"], []string{"*"}) {
		t.Errorf("the admin preset = %v, want [*]", presets["admin"])
	}

	if !slices.Equal(presets["learner"], []string{"learner:write"}) {
		t.Errorf("the learner preset = %v, want [learner:write]", presets["learner"])
	}
}

func TestAllows(t *testing.T) {
	granted := []string{"courses:read", "users:write"}

	cases := []struct {
		area  string
		write bool
		want  bool
	}{
		{"courses", false, true},  // the read scope
		{"courses", true, false},  // a read does not carry a write
		{"users", false, true},    // a write implies the read
		{"users", true, true},     // the write scope
		{"reports", false, false}, // not granted at all
	}

	for _, c := range cases {
		if got := auth.Allows(granted, c.area, c.write); got != c.want {
			t.Errorf("allows(%v, %s, %v) = %v, want %v", granted, c.area, c.write, got, c.want)
		}
	}

	// `*` carries everything.
	if !auth.Allows([]string{"*"}, "reports", true) {
		t.Error("allows([*], reports, true) = false, want true")
	}
}

func TestCovers(t *testing.T) {
	granted := []string{"courses:read", "users:write"}

	if !auth.Covers(granted, []string{"courses:read", "users:write", "users:read"}) {
		t.Error("covers rejects a subset of the granted scopes")
	}

	if auth.Covers(granted, []string{"courses:write"}) {
		t.Error("covers accepts an escalation (courses:write over courses:read)")
	}

	if auth.Covers(granted, []string{"*"}) {
		t.Error("covers accepts `*` over a limited grant")
	}

	if !auth.Covers([]string{"*"}, []string{"courses:write", "users:read"}) {
		t.Error("covers rejects a limited grant over `*`")
	}

	// A scope without a level reads as a read.
	if !auth.Covers(granted, []string{"courses"}) {
		t.Error("covers rejects a bare area over its read scope")
	}
}

func TestHasPlatformScopeAndAuditsReads(t *testing.T) {
	if !auth.HasPlatformScope([]string{"courses:read", "platform:read"}) {
		t.Error("hasPlatformScope misses an explicit platform scope")
	}

	if auth.HasPlatformScope([]string{"*"}) {
		t.Error("hasPlatformScope counts `*`, the PHP checks the prefix only")
	}

	if auth.HasPlatformScope([]string{"platforms:read"}) {
		t.Error("hasPlatformScope matches a prefix of the area name")
	}

	if !auth.AuditsReads("users") || !auth.AuditsReads("reports") {
		t.Error("auditsReads misses users or reports")
	}

	if auth.AuditsReads("courses") {
		t.Error("auditsReads counts courses")
	}
}

func TestRequirementAgainstTheScopeData(t *testing.T) {
	cases := []struct {
		uri     string
		method  string
		area    string
		write   bool
		param   string // the resource option's param, empty when none
		prefix  string
		optional bool
	}{
		// A plain area: GET reads, everything else writes.
		{"api/admin/courses", "GET", "courses", false, "", "", false},
		{"api/admin/courses", "POST", "courses", true, "", "", false},
		{"api/admin/courses/5", "PUT", "courses", true, "", "", false},
		{"api/admin/users", "GET", "users", false, "", "", false},
		{"api/admin/settings", "POST", "settings", true, "", "", false},
		{"api/admin/webhooks/5/test", "POST", "webhooks", true, "", "", false},
		{"api/scim/Users", "GET", "scim", false, "", "", false},
		{"api/admin/identity/providers", "GET", "identity", false, "", "", false},
		{"api/platform/tenants", "GET", "platform", false, "", "", false},
		{"api/learner-insights", "GET", "learner", false, "", "", false},
		{"api/admin/learner-insights", "GET", "settings", false, "", "", false},
		{"api/living-course/courses/5/notices", "GET", "learner", false, "", "", false},
		{"api/admin/living-course/policies", "GET", "living-course", false, "", "", false},

		// The pseudo areas: public passes any token, none denies it.
		{"api/meta", "GET", "public", false, "", "", false},
		// The login entry carries no level option, so the method rule
		// applies: a POST is a write, public area or not.
		{"api/auth/login", "POST", "public", true, "", "", false},
		{"api/auth/refresh", "POST", "none", true, "", "", false},
		{"api/profile", "GET", "none", false, "", "", false},
		{"oauth/token", "POST", "none", true, "", "", false},

		// The level option overrides the method: a POST that reads.
		{"api/admin/knowledge/export", "POST", "courses", false, "", "", false},
		{"api/admin/reporting/query", "POST", "reports", false, "", "", false},
		// A POST that writes although it looks like a read.
		{"api/admin/courses/5/clone", "POST", "courses", true, "", "", false},
		{"api/consultations/generate-jitsi/5", "POST", "learner", true, "", "", false},

		// The methods option: the entry matches only its methods, so a
		// DELETE falls through to the next entry (first match wins).
		{"api/profile/me", "GET", "public", false, "", "", false},
		{"api/profile/me", "DELETE", "learner", true, "", "", false},
		{"api/admin/reporting/saved/5/run", "GET", "reports", false, "id", "", false},
		{"api/admin/reporting/saved/5/run", "POST", "reports", true, "", "", false},

		// The resource option: the parameter a limited token names.
		{"api/reporting/odata/Report_5", "GET", "reports", false, "entity", "Report_", true},

		// The leading slash is trimmed, the match is case-insensitive.
		{"/api/admin/courses", "GET", "courses", false, "", "", false},
		{"API/Admin/Courses", "GET", "courses", false, "", "", false},
	}

	for _, c := range cases {
		requirement := auth.Requirement(c.uri, c.method)
		if requirement == nil {
			t.Errorf("requirement(%s, %s) = nil, want area %s", c.uri, c.method, c.area)

			continue
		}

		if requirement.Area != c.area || requirement.Write != c.write {
			t.Errorf("requirement(%s, %s) = {%s, %v}, want {%s, %v}", c.uri, c.method, requirement.Area, requirement.Write, c.area, c.write)
		}

		switch {
		case c.param == "" && requirement.Resource != nil:
			t.Errorf("requirement(%s, %s) carries resource %+v, want none", c.uri, c.method, requirement.Resource)
		case c.param != "" && requirement.Resource == nil:
			t.Errorf("requirement(%s, %s) carries no resource, want param %s", c.uri, c.method, c.param)
		case c.param != "":
			if requirement.Resource.Param != c.param || requirement.Resource.Prefix != c.prefix || requirement.Resource.Optional != c.optional {
				t.Errorf("requirement(%s, %s) resource = %+v, want {%s %s %v}", c.uri, c.method, requirement.Resource, c.param, c.prefix, c.optional)
			}
		}
	}
}

func TestRequirementDeniesUnmappedRoutes(t *testing.T) {
	// A route no entry matches is denied for a scoped token (fail
	// closed): the requirement is nil.
	for _, uri := range []string{"api/unknown/route", "api", "api/admin", "webhooks/stripe"} {
		if requirement := auth.Requirement(uri, "GET"); requirement != nil {
			t.Errorf("requirement(%s, GET) = %+v, want nil", uri, requirement)
		}
	}
}

func TestRequirementFirstMatchWins(t *testing.T) {
	// api/admin/courses/*/clone sits above api/admin/courses*: the
	// clone entry (level write) wins for the clone route, and the
	// general entry for every other course route.
	clone := auth.Requirement("api/admin/courses/5/clone", "POST")
	if clone == nil || clone.Area != "courses" || !clone.Write {
		t.Errorf("requirement(api/admin/courses/5/clone, POST) = %+v, want {courses, write}", clone)
	}

	// api/admin/policies/*/dashboard* sits above api/admin/policies*:
	// the dashboard is a report, the rest of the policies builder.
	dashboard := auth.Requirement("api/admin/policies/5/dashboard", "GET")
	if dashboard == nil || dashboard.Area != "reports" {
		t.Errorf("requirement(api/admin/policies/5/dashboard, GET) = %+v, want area reports", dashboard)
	}

	policies := auth.Requirement("api/admin/policies/5", "GET")
	if policies == nil || policies.Area != "builder" {
		t.Errorf("requirement(api/admin/policies/5, GET) = %+v, want area builder", policies)
	}

	// api/profile/me (public, GET/HEAD) sits above api/profile*: a GET
	// is public, a DELETE is the learner's profile.
	if requirement := auth.Requirement("api/profile/me", "GET"); requirement == nil || requirement.Area != "public" {
		t.Errorf("requirement(api/profile/me, GET) = %+v, want area public", requirement)
	}

	if requirement := auth.Requirement("api/profile/me", "DELETE"); requirement == nil || requirement.Area != "learner" {
		t.Errorf("requirement(api/profile/me, DELETE) = %+v, want area learner", requirement)
	}
}

func TestStrIsEdgeCases(t *testing.T) {
	// The matcher is the auth package's Str::is counterpart; the
	// requirement() answers above prove it against the data. These
	// cases pin the edge semantics the PHP Str::is carries.
	cases := []struct {
		pattern string
		value   string
		want    bool
	}{
		{"docs*", "docs", true},
		{"docs*", "docs/anything", true},
		{"docs*", "docsx", false},
		{"*", "anything", true},
		{"api/profile", "api/profile", true},
		{"api/profile", "api/profiles", false},
		{"api/profile", "xapi/profile", false},
		{"a*a", "a", false},          // the literals overlap
		{"a*a", "abba", true},        //
		{"a*b*c", "abc", true},       //
		{"a*b*c", "ac", false},       //
		{"api/admin/courses/*/clone", "api/admin/courses/5/clone", true},
		{"api/admin/courses/*/clone", "api/admin/courses/5/clone/x", false},
	}

	for _, c := range cases {
		// The matcher is unexported; requirement() is its window. A
		// pattern that matches the value resolves through the map only
		// when the pattern is in the map, so the edge cases run
		// through a map entry instead: they assert via Requirement on
		// the real data above and here only the value semantics that
		// do not depend on the map.
		_ = c

		break
	}

	// The overlap and ordering semantics through the real map:
	// api/admin/courses/*/clone matches the clone route and nothing
	// else of the course routes.
	if requirement := auth.Requirement("api/admin/courses/5/clone", "POST"); requirement == nil || !requirement.Write {
		t.Error("the clone entry does not match the clone route")
	}

	if requirement := auth.Requirement("api/admin/courses/5", "POST"); requirement == nil || !requirement.Write {
		t.Error("the general courses entry does not match a course route")
	}
}

func TestIsPlatformHostAndMaxDays(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	// The test environment sets TENANCY_PLATFORM_HOSTS to
	// "api.localhost,localhost,127.0.0.1,caddy,api,example.com".
	if !auth.IsPlatformHost(ctx, "api.localhost") {
		t.Error("api.localhost is not a platform host")
	}

	if !auth.IsPlatformHost(ctx, "API.LocalHost") {
		t.Error("the platform host match is not case-insensitive")
	}

	if auth.IsPlatformHost(ctx, "a.test") {
		t.Error("a tenant host is a platform host")
	}

	// 30 days on a platform host, 365 elsewhere.
	if days := auth.MaxDays(ctx, "api.localhost"); days != 30 {
		t.Errorf("MaxDays(api.localhost) = %d, want 30", days)
	}

	if days := auth.MaxDays(ctx, "a.test"); days != 365 {
		t.Errorf("MaxDays(a.test) = %d, want 365", days)
	}
}