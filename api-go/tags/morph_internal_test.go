package tags

import (
	"testing"

	"app/core"
)

// TestMorphAliasesRegisterWithCore proves the package's morph aliases
// register with the core registry and the registry behaves like the PHP
// MorphMap: core.Canonical maps a known class name to its alias and leaves
// an alias or an unknown value unchanged; core.ClassOf resolves a known
// alias to its class name and leaves anything else unchanged. This file is
// an internal test because it reads the unexported morphAliases table; the
// database tests live in models_test.go.
func TestMorphAliasesRegisterWithCore(t *testing.T) {
	// The package's Register calls core.Register with the same table; the
	// registration is idempotent, so calling it here proves the table the
	// package registers behaves like the PHP MorphMap.
	if err := core.Register(morphAliases); err != nil {
		t.Fatalf("registering the morph aliases: %v", err)
	}

	// Every tag owner the PHP application maps canonicalises to its alias and
	// resolves back to its class name.
	for alias, class := range morphAliases {
		if got := core.Canonical(class); got != alias {
			t.Errorf("core.Canonical(%q) = %q, want %q", class, got, alias)
		}
		if got := core.ClassOf(alias); got != class {
			t.Errorf("core.ClassOf(%q) = %q, want %q", alias, got, class)
		}
	}

	// An alias stays an alias on write, the way MorphMap::canonical leaves it.
	for _, alias := range []string{"course", "lesson", "topic", "product", "order", "order_item", "webinar", "user"} {
		if got := core.Canonical(alias); got != alias {
			t.Errorf("core.Canonical(%q) = %q, want the alias unchanged", alias, got)
		}
	}

	// Unknown values pass through unchanged, the way PHP passes unmapped
	// values through: an empty value, the test alias the PHP package tests
	// use, a legacy class name and an alias outside the tags table.
	for _, value := range []string{"", "test", `App\Models\Course`, "topic.rich_text"} {
		if got := core.Canonical(value); got != value {
			t.Errorf("core.Canonical(%q) = %q, want it unchanged", value, got)
		}
		if got := core.ClassOf(value); got != value {
			t.Errorf("core.ClassOf(%q) = %q, want it unchanged", value, got)
		}
	}
}