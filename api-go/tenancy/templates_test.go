package tenancy_test

import (
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/tenancy"
	"app/tests"
)

// intPtr returns a pointer to n.
func intPtr(n int) *int {
	return &n
}

// TestSaveTemplateCreatesWithTheHumanisedName covers the PHP
// TenantTemplates::save create path: a new template starts from the
// humanised slug as its name and the zero values for the rest.
func TestSaveTemplateCreatesWithTheHumanisedName(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	template, err := tenancy.SaveTemplate(ctx, "school-template", tenancy.TemplateAttributes{})
	if err != nil {
		t.Fatalf("saving the template: %v", err)
	}

	if template.Slug != "school-template" {
		t.Errorf("the template slug is %q", template.Slug)
	}
	if template.Name != "School template" {
		t.Errorf("the default name is %q, want %q", template.Name, "School template")
	}
	if template.Theme != nil || template.Accent != nil || template.EnvOverrides != nil {
		t.Errorf("the new template carries values for its nullable columns: %+v", template)
	}
	if template.Demo || template.Users != 0 {
		t.Errorf("the new template carries %+v, want the zero demo and users", template)
	}

	found, err := tenancy.FindTemplate(ctx, "school-template")
	if err != nil {
		t.Fatalf("finding the template: %v", err)
	}
	if found == nil || found.ID != template.ID {
		t.Fatalf("FindTemplate did not find the created template: %v", found)
	}
}

// TestSaveTemplateRejectsInvalidSlugs covers the PHP SLUG_PATTERN guard:
// 2-39 lowercase letters, digits and hyphens, starting with a letter.
func TestSaveTemplateRejectsInvalidSlugs(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	invalid := []string{
		"",
		"a",                   // one character
		"A-school",            // upper-case first letter
		"1school",             // starts with a digit
		"school template",     // space
		"school_template",     // underscore
		"-school",             // starts with a hyphen
		strings.Repeat("a", 40), // 40 characters
	}

	for _, slug := range invalid {
		if _, err := tenancy.SaveTemplate(ctx, slug, tenancy.TemplateAttributes{}); err == nil {
			t.Errorf("SaveTemplate(%q) answered no error, want the invalid-slug refusal", slug)
		}
	}

	// The boundary slugs pass: two characters and thirty-nine.
	for _, slug := range []string{"ab", strings.Repeat("a", 39), "a-b-c", "school-template-"} {
		if _, err := tenancy.SaveTemplate(ctx, slug, tenancy.TemplateAttributes{}); err != nil {
			t.Errorf("SaveTemplate(%q) = %v, want no error", slug, err)
		}
	}
}

// TestSaveTemplateValidatesTheName covers the PHP name guard: trimmed, 1 to
// 100 characters, without < or >.
func TestSaveTemplateValidatesTheName(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	for _, name := range []string{"", "   ", strings.Repeat("n", 101), "Bad <name>"} {
		if _, err := tenancy.SaveTemplate(ctx, "named", tenancy.TemplateAttributes{Name: strPtr(name)}); err == nil {
			t.Errorf("SaveTemplate with the name %q answered no error, want the name refusal", name)
		}
	}

	template, err := tenancy.SaveTemplate(ctx, "named", tenancy.TemplateAttributes{Name: strPtr("  School  ")})
	if err != nil {
		t.Fatalf("saving the named template: %v", err)
	}
	if template.Name != "School" {
		t.Errorf("the stored name is %q, want the trimmed %q", template.Name, "School")
	}

	// One hundred characters pass.
	if _, err := tenancy.SaveTemplate(ctx, "named-long", tenancy.TemplateAttributes{Name: strPtr(strings.Repeat("n", 100))}); err != nil {
		t.Errorf("SaveTemplate with a 100-character name = %v, want no error", err)
	}
}

// TestSaveTemplateValidatesThemeAndAccent covers the PHP theme and accent
// guards; the accent is stored upper-cased.
func TestSaveTemplateValidatesThemeAndAccent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	if _, err := tenancy.SaveTemplate(ctx, "themed", tenancy.TemplateAttributes{Theme: strPtr("school template")}); err == nil {
		t.Error("SaveTemplate with the invalid theme answered no error")
	}
	if _, err := tenancy.SaveTemplate(ctx, "themed", tenancy.TemplateAttributes{Theme: strPtr(strings.Repeat("t", 41))}); err == nil {
		t.Error("SaveTemplate with the 41-character theme answered no error")
	}
	if _, err := tenancy.SaveTemplate(ctx, "accented", tenancy.TemplateAttributes{Accent: strPtr("C2552D")}); err == nil {
		t.Error("SaveTemplate with the accent without # answered no error")
	}
	if _, err := tenancy.SaveTemplate(ctx, "accented", tenancy.TemplateAttributes{Accent: strPtr("#C2552Dx")}); err == nil {
		t.Error("SaveTemplate with the 7-digit accent answered no error")
	}

	template, err := tenancy.SaveTemplate(ctx, "accented", tenancy.TemplateAttributes{
		Theme:  strPtr("dark-theme_1"),
		Accent: strPtr("#c2552d"),
	})
	if err != nil {
		t.Fatalf("saving the themed template: %v", err)
	}
	if template.Theme == nil || *template.Theme != "dark-theme_1" {
		t.Errorf("the stored theme is %v", template.Theme)
	}
	if template.Accent == nil || *template.Accent != "#C2552D" {
		t.Errorf("the stored accent is %v, want the upper-cased #C2552D", template.Accent)
	}

	// An empty theme or accent leaves the column alone, the PHP
	// array_key_exists + null + '' checks.
	untouched, err := tenancy.SaveTemplate(ctx, "accented", tenancy.TemplateAttributes{Theme: strPtr(""), Accent: strPtr("")})
	if err != nil {
		t.Fatalf("saving the untouched template: %v", err)
	}
	if untouched.Theme == nil || *untouched.Theme != "dark-theme_1" {
		t.Errorf("the empty theme changed the column: %v", untouched.Theme)
	}
}

// TestSaveTemplateValidatesDemoAndUsers covers the PHP users guard: 0 to 50.
func TestSaveTemplateValidatesDemoAndUsers(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	if _, err := tenancy.SaveTemplate(ctx, "counted", tenancy.TemplateAttributes{Users: intPtr(-1)}); err == nil {
		t.Error("SaveTemplate with -1 users answered no error")
	}
	if _, err := tenancy.SaveTemplate(ctx, "counted", tenancy.TemplateAttributes{Users: intPtr(51)}); err == nil {
		t.Error("SaveTemplate with 51 users answered no error")
	}

	demo := true
	template, err := tenancy.SaveTemplate(ctx, "counted", tenancy.TemplateAttributes{Demo: &demo, Users: intPtr(50)})
	if err != nil {
		t.Fatalf("saving the counted template: %v", err)
	}
	if !template.Demo || template.Users != 50 {
		t.Errorf("the stored template is %+v, want demo and 50 users", template)
	}

	// Zero users pass.
	if _, err := tenancy.SaveTemplate(ctx, "counted", tenancy.TemplateAttributes{Users: intPtr(0)}); err != nil {
		t.Errorf("SaveTemplate with 0 users = %v, want no error", err)
	}
}

// TestSaveTemplateFiltersTheSettings covers the PHP env guard: the keys are
// trimmed and upper-cased, every key must be allow-listed with a non-empty
// value, and an empty map clears the column.
func TestSaveTemplateFiltersTheSettings(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	if _, err := tenancy.SaveTemplate(ctx, "settings", tenancy.TemplateAttributes{Env: map[string]string{"NOT_A_KEY": "x"}}); err == nil {
		t.Error("SaveTemplate with the unknown setting key answered no error")
	}
	if _, err := tenancy.SaveTemplate(ctx, "settings", tenancy.TemplateAttributes{Env: map[string]string{"AI_MODEL_DEFAULT": ""}}); err == nil {
		t.Error("SaveTemplate with the empty setting value answered no error")
	}

	template, err := tenancy.SaveTemplate(ctx, "settings", tenancy.TemplateAttributes{Env: map[string]string{" ai_model_default ": "School"}})
	if err != nil {
		t.Fatalf("saving the settings template: %v", err)
	}
	if template.EnvOverrides == nil || template.EnvOverrides.Value["AI_MODEL_DEFAULT"] != "School" {
		t.Fatalf("the stored settings are %v, want the upper-cased AI_MODEL_DEFAULT", template.EnvOverrides)
	}

	// An empty map clears the column, the PHP `?: null`.
	cleared, err := tenancy.SaveTemplate(ctx, "settings", tenancy.TemplateAttributes{Env: map[string]string{}})
	if err != nil {
		t.Fatalf("clearing the settings: %v", err)
	}
	if cleared.EnvOverrides != nil {
		t.Errorf("the empty settings map left %v, want NULL", cleared.EnvOverrides)
	}
}

// TestSaveTemplateUpdatesAnExistingTemplate covers the PHP save path on an
// existing row: the given fields change, the rest stay.
func TestSaveTemplateUpdatesAnExistingTemplate(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	if _, err := tenancy.SaveTemplate(ctx, "growing", tenancy.TemplateAttributes{
		Name:  strPtr("First"),
		Theme: strPtr("dark"),
		Users: intPtr(3),
	}); err != nil {
		t.Fatalf("creating the template: %v", err)
	}

	demo := true
	updated, err := tenancy.SaveTemplate(ctx, "growing", tenancy.TemplateAttributes{
		Name: strPtr("Second"),
		Demo: &demo,
	})
	if err != nil {
		t.Fatalf("updating the template: %v", err)
	}
	if updated.Name != "Second" || !updated.Demo {
		t.Errorf("the updated template is %+v", updated)
	}
	if updated.Theme == nil || *updated.Theme != "dark" || updated.Users != 3 {
		t.Errorf("the update changed the columns it did not name: %+v", updated)
	}

	found, err := tenancy.FindTemplate(ctx, "growing")
	if err != nil || found == nil {
		t.Fatalf("finding the template: %v %v", found, err)
	}
	if found.ID != updated.ID || found.Name != "Second" {
		t.Errorf("the stored template is %+v", found)
	}
}

// TestTemplateSettingsAreEncryptedAtRest proves the env_overrides column
// holds ciphertext, the PHP encrypted:array cast.
func TestTemplateSettingsAreEncryptedAtRest(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	template, err := tenancy.SaveTemplate(ctx, "secret-settings", tenancy.TemplateAttributes{
		Env: map[string]string{"AI_MODEL_DEFAULT": "Secret School"},
	})
	if err != nil {
		t.Fatalf("saving the template: %v", err)
	}

	raw, err := db.SelectOne[string](ctx, "select env_overrides from tenant_templates where id = ?", template.ID)
	if err != nil {
		t.Fatalf("reading the raw template row: %v", err)
	}
	// The underscore of the key and the space of the value cannot appear in
	// base64 ciphertext, so their absence proves the column holds ciphertext
	// rather than plain JSON.
	if strings.Contains(raw, "AI_MODEL_DEFAULT") || strings.Contains(raw, "Secret School") {
		t.Errorf("the env_overrides column holds the plain value, want ciphertext: %s", raw)
	}
}

// TestFindTemplateAnswersNilForAnUnknownSlug covers the PHP find's null.
func TestFindTemplateAnswersNilForAnUnknownSlug(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	found, err := tenancy.FindTemplate(ctx, "missing")
	if err != nil {
		t.Fatalf("finding the missing template: %v", err)
	}
	if found != nil {
		t.Errorf("FindTemplate answered %+v, want nil", found)
	}
}

// TestDeleteTemplateRemovesTheRow covers the PHP delete's bool: true when a
// row was removed, false when none carries the slug.
func TestDeleteTemplateRemovesTheRow(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	if _, err := tenancy.SaveTemplate(ctx, "doomed", tenancy.TemplateAttributes{Name: strPtr("Doomed")}); err != nil {
		t.Fatalf("creating the template: %v", err)
	}

	removed, err := tenancy.DeleteTemplate(ctx, "doomed")
	if err != nil {
		t.Fatalf("deleting the template: %v", err)
	}
	if !removed {
		t.Error("DeleteTemplate answered false for the existing template")
	}

	removed, err = tenancy.DeleteTemplate(ctx, "doomed")
	if err != nil {
		t.Fatalf("deleting the template again: %v", err)
	}
	if removed {
		t.Error("DeleteTemplate answered true for the missing template")
	}

	found, err := tenancy.FindTemplate(ctx, "doomed")
	if err != nil || found != nil {
		t.Errorf("the deleted template is still there: %v %v", found, err)
	}
}