package settings

import (
	"context"
	_ "embed"
	"encoding/json"
	"regexp"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
)

// This file ports the theme and language validation hooks of the settings
// package: Ulams\Settings\Support\ThemePresets (the generated theme preset
// manifest), Ulams\Settings\Support\ThemeSettings (the theme group) and
// Ulams\Settings\Support\DefaultLanguage (the global.language setting).
//
// The PHP hooks attach their rules to a Validator after the fact, from the
// FormRequest's withValidator (SettingsCreateRequest, SettingsUpdateRequest).
// The Go framework builds the rules from the bound form, so the hooks become
// helpers that return the rules they add to the value field; the create and
// update input structs' Rules methods fold them in. See
// port/packages/settings/deviations.md.

//go:embed themes.json
var themesManifest []byte

// AccentPattern is the Go port of ThemePresets::ACCENT_PATTERN: the value of
// theme.accent is a six digit hex colour.
const AccentPattern = `^#[0-9a-fA-F]{6}$`

var accentPattern = regexp.MustCompile(AccentPattern)

// themeManifestShape is the generated themes.json manifest: the presets in
// display order. The manifest's platform colours are not a preset and are
// ignored, the way ThemePresets::all iterates only manifest['presets'].
type themeManifestShape struct {
	Presets []map[string]any `json:"presets"`
}

// themePresetsData is the parsed manifest: the presets by name and their
// display order. The PHP ThemePresets caches the manifest in a static and
// throws when it is missing or unreadable; the Go port parses the embedded
// manifest once at package init and panics on a malformed manifest (the file
// is generated and committed, so it is always present).
type themePresetsData struct {
	byName map[string]map[string]any
	order  []string
}

var themePresets = parseThemePresets()

func parseThemePresets() themePresetsData {
	var manifest themeManifestShape
	if err := json.Unmarshal(themesManifest, &manifest); err != nil {
		panic("settings: the theme manifest is missing or unreadable: " + err.Error())
	}

	data := themePresetsData{
		byName: make(map[string]map[string]any, len(manifest.Presets)),
		order:  make([]string, 0, len(manifest.Presets)),
	}
	for _, preset := range manifest.Presets {
		name, _ := preset["name"].(string)
		data.byName[name] = preset
		data.order = append(data.order, name)
	}

	return data
}

// ThemePresets is the Go port of Ulams\Settings\Support\ThemePresets: the one
// list of tenant theme presets on the API side. It reads the embedded
// themes.json manifest, generated from front/ui/src/theme/presets.ts. The PHP
// class is static; the Go port is a stateless struct over the package's parsed
// manifest. The cross-repo CI check that compares the manifest against
// front/ui/catalogue/themes.json is not ported (see deviations.md).
type ThemePresets struct{}

// All is the Go port of ThemePresets::all: the presets by name. The display
// order is carried by Names.
func (ThemePresets) All() map[string]map[string]any {
	return themePresets.byName
}

// Names is the Go port of ThemePresets::names: the preset names in display
// order.
func (ThemePresets) Names() []string {
	return themePresets.order
}

// Has is the Go port of ThemePresets::has: whether name is a preset of the
// list. A name that is not a string is never a preset.
func (ThemePresets) Has(name any) bool {
	text, ok := name.(string)
	if !ok {
		return false
	}

	_, found := themePresets.byName[text]

	return found
}

// Background is the Go port of ThemePresets::background: the page background
// of a preset (what an accent has to contrast with), and false for an unknown
// name — the PHP answers null there.
func (ThemePresets) Background(name string) (string, bool) {
	preset, found := themePresets.byName[name]
	if !found {
		return "", false
	}

	bg, _ := preset["bg"].(string)

	return bg, bg != ""
}

// IsAccent is the Go port of ThemePresets::isAccent: whether value is a string
// matching AccentPattern, a six digit hex colour.
func (ThemePresets) IsAccent(value any) bool {
	text, ok := value.(string)
	if !ok {
		return false
	}

	return accentPattern.MatchString(text)
}

// The theme group constants: ThemeSettings::GROUP, LOGO_KEY and ALT_MAX, and
// the message the logo refusal carries.
const (
	themeSettingsGroup = "theme"
	themeLogoKey       = "logo"
	themeAltMax        = 120
	themeLogoMessage   = "The logo is set by uploading a file to /api/admin/theme/logo."
)

// themeSettingsRules is the Go port of ThemeSettings::validate: the rules the
// hook adds to the value field when the request writes a theme setting. It
// returns nil when the group/key is not a theme target. theme.theme must be a
// preset of the manifest, theme.accent a six digit hex colour, theme.logoAlt
// text of at most 120 characters, and theme.logo is refused — the logo is
// written only by the logo endpoint, which checks the file, so a setting
// cannot point the learner header at any address.
func themeSettingsRules(group, key string) []validation.Rule {
	if group != themeSettingsGroup {
		return nil
	}

	switch key {
	case "theme":
		return []validation.Rule{rule.Required, rule.String, rule.In(ThemePresets{}.Names()...)}
	case "accent":
		return []validation.Rule{rule.Required, rule.String, rule.Regex(AccentPattern)}
	case "logoAlt":
		// PHP: nullable, string, max:120. The framework skips the non-implicit
		// rules for a null value, so nullable needs no check of its own.
		return []validation.Rule{rule.String, rule.Max(themeAltMax)}
	case themeLogoKey:
		return []validation.Rule{rule.Func(func(_ context.Context, f validation.Field) error {
			return f.Fail(themeLogoMessage)
		})}
	}

	return nil
}

// The default language constants: DefaultLanguage::GROUP, KEY and VALUES.
const (
	defaultLanguageGroup = "global"
	defaultLanguageKey   = "language"
)

// defaultLanguageRules is the Go port of DefaultLanguage::validate: the rules
// the hook adds to the value field when the request writes the tenant default
// language (global.language, ADR 0106). It returns nil for any other group or
// key. The learner web app understands en, pl and zh; anything else would
// silently fall back to English there, so the settings API refuses it.
func defaultLanguageRules(group, key string) []validation.Rule {
	if group != defaultLanguageGroup || key != defaultLanguageKey {
		return nil
	}

	return []validation.Rule{rule.Required, rule.String, rule.In("en", "pl", "zh")}
}
