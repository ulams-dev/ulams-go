package core

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// User is the morph alias every user class is stored under: the Go port of
// Ulams\Core\Support\MorphMap::USER. Every user class is the same table, so
// all of them are stored under this one alias; the permissions package
// stores the same value in model_has_roles.model_type and
// model_has_permissions.model_type.
const User = "user"

// userClass is the class the User alias resolves to, the PHP class name the
// API shows: Ulams\Core\Models\User.
const userClass = `Ulams\Core\Models\User`

// The morph registry is process-wide, the way the PHP MorphMap's static
// properties are: every package registers its aliases once and every query
// and response site reads them. Register runs during package registration;
// the readers run on requests.
var (
	morphMu       sync.RWMutex
	morphAliases  = map[string]string{}
	morphEnforced bool
)

// morphAliasPattern is the alias shape MorphMap::register enforces:
// lower-case words separated by dots or underscores, each word starting
// with a letter.
var morphAliasPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

// Register adds alias → class entries to the morph registry, the Go port of
// MorphMap::register. An alias must be a lower-case word separated by dots
// or underscores; an alias already used by another class is refused; a class
// already carrying another alias is refused (a class has at most one alias).
// Registering the same alias for the same class again is allowed, so
// packages may register idempotently.
func Register(entries map[string]string) error {
	morphMu.Lock()
	defer morphMu.Unlock()

	for alias, class := range entries {
		if !morphAliasPattern.MatchString(alias) {
			return fmt.Errorf("morph alias [%s] must be lower-case words separated by dots or underscores", alias)
		}
		if existing, taken := morphAliases[alias]; taken && existing != class {
			return fmt.Errorf("morph alias [%s] is already used by %s, it cannot also name %s", alias, existing, class)
		}
		morphAliases[alias] = class
	}

	return guardMorphDuplicates()
}

// Replace swaps the class behind an alias, the Go port of MorphMap::replace.
// Only for a class that comes from configuration (the user model): the alias
// itself never changes, only which class it resolves to in this application.
func Replace(alias, class string) error {
	morphMu.Lock()
	defer morphMu.Unlock()

	morphAliases[alias] = class

	return guardMorphDuplicates()
}

// All answers a copy of the registry: alias → class.
func All() map[string]string {
	morphMu.RLock()
	defer morphMu.RUnlock()

	clone := make(map[string]string, len(morphAliases))
	for alias, class := range morphAliases {
		clone[alias] = class
	}

	return clone
}

// guardMorphDuplicates refuses a class that carries more than one alias,
// the Go port of MorphMap::guardDuplicates. The caller holds the write lock.
func guardMorphDuplicates() error {
	seen := make(map[string]string, len(morphAliases))
	for alias, class := range morphAliases {
		if other, duplicate := seen[class]; duplicate {
			return fmt.Errorf("a class has more than one morph alias: %s, %s", other, alias)
		}
		seen[class] = alias
	}

	return nil
}

// AliasOf answers the alias of a mapped class, the Go port of
// MorphMap::aliasOf. The PHP version also walks a class's parents (a
// subclass uses the alias of its nearest mapped ancestor) and maps every
// user class to User; Go class names are plain strings with no hierarchy,
// and the ancestor case is covered by embedding a model whose MorphName()
// method answers the alias — the method set carries it to the child.
func AliasOf(class string) (string, bool) {
	morphMu.RLock()
	defer morphMu.RUnlock()

	for alias, mapped := range morphAliases {
		if mapped == class {
			return alias, true
		}
	}

	return "", false
}

// AliasOrClass answers what getMorphClass() stores for a class: the alias,
// or the class name when the class is not mapped, the Go port of
// MorphMap::aliasOrClass.
func AliasOrClass(class string) string {
	if alias, mapped := AliasOf(class); mapped {
		return alias
	}

	return class
}

// ClassOf answers the class behind an alias, the Go port of
// MorphMap::classOf. A class name (or any string that is not an alias, the
// empty string included) is returned unchanged.
func ClassOf(value string) string {
	if value == "" {
		return value
	}

	morphMu.RLock()
	defer morphMu.RUnlock()

	if class, mapped := morphAliases[value]; mapped {
		return class
	}

	return value
}

// Canonical answers what to store for a value that is an alias or a class
// name: the alias when the class is mapped, otherwise the value unchanged,
// the Go port of MorphMap::canonical. Owners call it on write.
func Canonical(value string) string {
	if value == "" {
		return value
	}

	morphMu.RLock()
	_, isAlias := morphAliases[value]
	morphMu.RUnlock()
	if isAlias {
		return value
	}

	if alias, mapped := AliasOf(value); mapped {
		return alias
	}

	return value
}

// QueryValue answers the value to compare a column with in a query, the Go
// port of MorphMap::queryValue. The PHP version checks the model's MorphType
// cast; the framework has no model casts, so the column's name carries the
// check instead: a morph column is named after its relation and ends in
// "_type" (the Eloquent morph convention), so a string value on a "*_type"
// column is canonicalised and anything else passes through. Raw queries
// bypass the model, so filter sites call this with the column they compare.
func QueryValue(column string, value any) any {
	if i := strings.LastIndex(column, "."); i >= 0 {
		column = column[i+1:]
	}

	text, ok := value.(string)
	if !ok || !strings.HasSuffix(column, "_type") {
		return value
	}

	return Canonical(text)
}

// Enforce marks the registry enforced, the Go port of MorphMap::enforce.
// The PHP version hands the map to Eloquent, which makes a model whose class
// is not mapped fail loudly when it is stored polymorphically; the framework
// has no such hook, so enforcing records the state: the application's
// packages register during boot and the core package enforces once every
// package has registered, the way the PHP core provider does. See
// port/packages/core/deviations.md.
func Enforce() {
	morphMu.Lock()
	defer morphMu.Unlock()

	morphEnforced = true
}

// Enforced reports whether the registry is enforced.
func Enforced() bool {
	morphMu.RLock()
	defer morphMu.RUnlock()

	return morphEnforced
}

// Flush forgets the aliases and stops enforcing, the Go port of
// MorphMap::flush. For tests only.
func Flush() {
	morphMu.Lock()
	defer morphMu.Unlock()

	morphAliases = map[string]string{}
	morphEnforced = false
}