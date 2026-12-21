package tags

import "testing"

// TestMorphHelpersProveTheAliasConvention proves the local morph-alias
// helpers behave like the PHP MorphMap: canonicalMorphType maps a known
// class name to its alias and leaves an alias or an unknown value unchanged;
// morphClassOf resolves a known alias to its class name and leaves anything
// else unchanged. This file is an internal test because the helpers are
// unexported; the database tests live in models_test.go.
func TestMorphHelpersProveTheAliasConvention(t *testing.T) {
	// Every tag owner the PHP application maps canonicalises to its alias and
	// resolves back to its class name.
	for class, alias := range map[string]string{
		`Ulams\Courses\Models\Course`:  "course",
		`Ulams\Courses\Models\Lesson`:  "lesson",
		`Ulams\Courses\Models\Topic`:   "topic",
		`Ulams\Cart\Models\Product`:    "product",
		`Ulams\Cart\Models\Order`:      "order",
		`Ulams\Cart\Models\OrderItem`:  "order_item",
		`Ulams\Webinar\Models\Webinar`: "webinar",
		`Ulams\Core\Models\User`:       "user",
	} {
		if got := canonicalMorphType(class); got != alias {
			t.Errorf("canonicalMorphType(%q) = %q, want %q", class, got, alias)
		}
		if got := morphClassOf(alias); got != class {
			t.Errorf("morphClassOf(%q) = %q, want %q", alias, got, class)
		}
	}

	// An alias stays an alias on write, the way MorphMap::canonical leaves it.
	for _, alias := range []string{"course", "lesson", "topic", "product", "order", "order_item", "webinar", "user"} {
		if got := canonicalMorphType(alias); got != alias {
			t.Errorf("canonicalMorphType(%q) = %q, want the alias unchanged", alias, got)
		}
	}

	// Unknown values pass through unchanged, the way PHP passes unmapped
	// values through: an empty value, the test alias the PHP package tests
	// use, a legacy class name and an alias outside the tags table.
	for _, value := range []string{"", "test", `App\Models\Course`, "topic.rich_text"} {
		if got := canonicalMorphType(value); got != value {
			t.Errorf("canonicalMorphType(%q) = %q, want it unchanged", value, got)
		}
		if got := morphClassOf(value); got != value {
			t.Errorf("morphClassOf(%q) = %q, want it unchanged", value, got)
		}
	}
}
