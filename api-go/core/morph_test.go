package core_test

import (
	"context"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"app/core"
	"app/models"
	"app/tests"
)

// These tests port api/packages/core/tests/Features/MorphMapTest.php. The
// PHP registry maps morph aliases to class names and Eloquent resolves them
// through casts and Relation::morphMap; the Go registry (app/core's
// morph.go) is the same alias ⇄ class map, but the framework has no model
// casts, so the alias normalisation is explicit calls: Canonical on write,
// ClassOf on read, QueryValue on filters. The tests prove the registry and
// those calls against real probe tables, the way the PHP test creates its
// own probe tables.

// probeTargetClass is the class name the probe alias resolves to, standing
// in for the PHP test's MorphProbeTarget::class.
const probeTargetClass = `CoreTest\ProbeTarget`

// probeOwnerClass stands in for the PHP test's MorphProbeOwner::class.
const probeOwnerClass = `CoreTest\ProbeOwner`

// probeTarget is the probe model the PHP test's MorphProbeTarget stands
// in for: a morph target stored under the "probe.target" alias.
type probeTarget struct {
	model.Model

	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TableName is the probe table name.
func (probeTarget) TableName() string { return "morph_probe_targets" }

// probeOwner is the probe model the PHP test's MorphProbeOwner stands in
// for: the owner of a polymorphic relation. Its thing_type column holds the
// morph alias; the Go port has no cast, so the owner stores Canonical of
// the class and resolves ClassOf on read.
type probeOwner struct {
	model.Model

	ID        int64   `json:"id"`
	ThingType *string `json:"thing_type"`
	ThingID   *int64  `json:"thing_id"`
}

// TableName is the probe table name.
func (probeOwner) TableName() string { return "morph_probe_owners" }

// ptr answers a pointer to v.
func ptr[T any](v T) *T { return &v }

// snapshotRegistry saves the morph registry and restores it when the test
// ends, the way MorphMapTest's setUp and tearDown save and restore the
// registered aliases.
func snapshotRegistry(t *testing.T) {
	t.Helper()

	saved := core.All()
	wasEnforced := core.Enforced()

	t.Cleanup(func() {
		core.Flush()
		if len(saved) > 0 {
			if err := core.Register(saved); err != nil {
				t.Errorf("restoring the morph registry: %v", err)
			}
		}
		if wasEnforced {
			core.Enforce()
		}
	})
}

// useProbeAliases registers the probe alias, the way the PHP test's
// useProbeAliases does, and restores the registry when the test ends.
func useProbeAliases(t *testing.T) {
	t.Helper()

	snapshotRegistry(t)

	if err := core.Register(map[string]string{"probe.target": probeTargetClass}); err != nil {
		t.Fatalf("registering the probe alias: %v", err)
	}
}

// createProbeTables creates the probe tables the PHP test's setUp creates,
// and drops them when the test ends.
func createProbeTables(t *testing.T, ctx context.Context) {
	t.Helper()

	if err := schema.Create(ctx, "morph_probe_targets", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
	}); err != nil {
		t.Fatalf("creating the morph_probe_targets table: %v", err)
	}

	if err := schema.Create(ctx, "morph_probe_owners", func(table *schema.Blueprint) {
		table.ID()
		table.String("thing_type").Nullable()
		table.BigInteger("thing_id").Nullable()
	}); err != nil {
		t.Fatalf("creating the morph_probe_owners table: %v", err)
	}

	// The test context is cancelled when the test ends, before the
	// cleanups run, so the drops run on an uncancelled copy of it.
	cleanupCtx := context.WithoutCancel(ctx)

	t.Cleanup(func() {
		if err := schema.DropIfExists(cleanupCtx, "morph_probe_owners"); err != nil {
			t.Errorf("dropping the morph_probe_owners table: %v", err)
		}
		if err := schema.DropIfExists(cleanupCtx, "morph_probe_targets"); err != nil {
			t.Errorf("dropping the morph_probe_targets table: %v", err)
		}
	})
}

// TestClassIsFoundByItsAliasAndAnAliasByItsClass ports
// test_a_class_is_found_by_its_alias_and_an_alias_by_its_class.
func TestClassIsFoundByItsAliasAndAnAliasByItsClass(t *testing.T) {
	useProbeAliases(t)

	if alias, ok := core.AliasOf(probeTargetClass); !ok || alias != "probe.target" {
		t.Errorf("AliasOf(%q) = %q, %t; want %q, true", probeTargetClass, alias, ok, "probe.target")
	}
	if got := core.ClassOf("probe.target"); got != probeTargetClass {
		t.Errorf("ClassOf(probe.target) = %q; want %q", got, probeTargetClass)
	}
	if got := core.ClassOf(probeTargetClass); got != probeTargetClass {
		t.Errorf("ClassOf(%q) = %q; a class name passes through", probeTargetClass, got)
	}
	if got := core.Canonical(probeTargetClass); got != "probe.target" {
		t.Errorf("Canonical(%q) = %q; want probe.target", probeTargetClass, got)
	}
	if got := core.Canonical("probe.target"); got != "probe.target" {
		t.Errorf("Canonical(probe.target) = %q; want probe.target", got)
	}
	if got := core.Canonical(`Unknown\Thing`); got != `Unknown\Thing` {
		t.Errorf("Canonical(Unknown\\Thing) = %q; what is not mapped is left alone", got)
	}
	if got := core.ClassOf(""); got != "" {
		t.Errorf("ClassOf(\"\") = %q; want the empty string", got)
	}
}

// probeTargetMorph answers the morph name the way a model carrying the
// HasMorphAlias trait does: its alias.
type probeTargetMorph struct{}

func (probeTargetMorph) MorphName() string { return "probe.target" }

// probeTargetChildMorph embeds probeTargetMorph, the way an application
// model extends a package model.
type probeTargetChildMorph struct{ probeTargetMorph }

// TestASubclassUsesTheAliasOfItsNearestMappedAncestor ports
// test_a_subclass_uses_the_alias_of_its_nearest_mapped_ancestor. The PHP
// registry walks a class's parents; Go class names are plain strings with
// no hierarchy, and the ancestor case is covered by method embedding: a
// child struct inherits the ancestor's MorphName method, so the framework
// stores it under the ancestor's alias.
func TestASubclassUsesTheAliasOfItsNearestMappedAncestor(t *testing.T) {
	if got := model.MorphName[probeTargetMorph](); got != "probe.target" {
		t.Errorf("MorphName[probeTargetMorph]() = %q; want probe.target", got)
	}
	if got := model.MorphName[probeTargetChildMorph](); got != "probe.target" {
		t.Errorf("MorphName[probeTargetChildMorph]() = %q; the child uses the ancestor's alias", got)
	}
}

// TestTheUserAliasIsRegisteredByTheCorePackage ports
// test_the_user_alias_is_registered_by_the_core_provider: the core package
// registers the user alias when the application boots, and the user model
// answers the alias as its morph name.
func TestTheUserAliasIsRegisteredByTheCorePackage(t *testing.T) {
	tests.New(t) // boot the application: core.Register runs.

	if got := core.ClassOf(core.User); got != `Ulams\Core\Models\User` {
		t.Errorf("ClassOf(user) = %q; want Ulams\\Core\\Models\\User", got)
	}
	if got := model.MorphName[models.User](); got != core.User {
		t.Errorf("MorphName[models.User]() = %q; want %q", got, core.User)
	}
}

// TestAliasesMustBeLowerCaseWordsAndCannotBeReused ports
// test_aliases_must_be_lower_case_words_and_cannot_be_reused.
func TestAliasesMustBeLowerCaseWordsAndCannotBeReused(t *testing.T) {
	useProbeAliases(t)

	for _, alias := range []string{"Probe", "probe-target", "probe..target", "1probe", ""} {
		if err := core.Register(map[string]string{alias: probeOwnerClass}); err == nil {
			t.Errorf("alias [%s] should be refused", alias)
		}
	}

	// The alias already names the probe target class, so it cannot also
	// name the probe owner class.
	if err := core.Register(map[string]string{"probe.target": probeOwnerClass}); err == nil {
		t.Error("reusing probe.target for another class should be refused")
	}
}

// TestOneClassCannotHaveTwoAliases ports test_one_class_cannot_have_two_aliases.
func TestOneClassCannotHaveTwoAliases(t *testing.T) {
	useProbeAliases(t)

	if err := core.Register(map[string]string{"probe.second": probeTargetClass}); err == nil {
		t.Error("a second alias for the same class should be refused")
	}
}

// TestRegisteringTheSameAliasForTheSameClassAgainIsAllowed ports
// test_registering_the_same_alias_for_the_same_class_again_is_allowed.
func TestRegisteringTheSameAliasForTheSameClassAgainIsAllowed(t *testing.T) {
	useProbeAliases(t)
	useProbeAliases(t)

	if got := core.All()["probe.target"]; got != probeTargetClass {
		t.Errorf("All()[probe.target] = %q; want %q", got, probeTargetClass)
	}
}

// TestTheMapIsEnforcedOnceTheApplicationHasBooted ports
// test_the_map_is_enforced_once_the_application_has_booted. The PHP version
// asserts Eloquent requires a morph map and an unmapped model's
// getMorphClass throws; the framework has no such hook, so the Go port
// asserts the registry records the enforcement the core package sets when
// the application boots, and that Flush stops it.
func TestTheMapIsEnforcedOnceTheApplicationHasBooted(t *testing.T) {
	tests.New(t) // boot the application: core.Register enforces the map.

	if !core.Enforced() {
		t.Error("the morph registry is not enforced after the application booted")
	}

	core.Flush()
	if core.Enforced() {
		t.Error("the morph registry is still enforced after Flush")
	}
}

// TestTheDatabaseStoresTheAliasWhileQueriesKeepUsingClassNames ports
// test_the_database_stores_the_alias_while_the_model_and_its_queries_keep_using_class_names.
// The PHP cast canonicalises on write and resolves on read; the Go port
// makes those explicit calls — Canonical on write, ClassOf on read,
// QueryValue on filters.
func TestTheDatabaseStoresTheAliasWhileQueriesKeepUsingClassNames(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	useProbeAliases(t)
	createProbeTables(t, ctx)

	// The owner is created with the class name; Canonical stores the alias.
	owner := probeOwner{
		ThingType: ptr(core.Canonical(probeTargetClass)),
		ThingID:   ptr(int64(7)),
	}
	if err := model.Create(ctx, &owner); err != nil {
		t.Fatalf("creating the owner: %v", err)
	}

	// The database stores the alias.
	fresh, err := model.Find[probeOwner](ctx, owner.ID)
	if err != nil {
		t.Fatalf("reading the owner back: %v", err)
	}
	if fresh.ThingType == nil || *fresh.ThingType != "probe.target" {
		t.Fatalf("the database stores %v, want the alias probe.target", fresh.ThingType)
	}

	// The model shows the class name: ClassOf resolves the stored alias.
	if got := core.ClassOf(*fresh.ThingType); got != probeTargetClass {
		t.Errorf("ClassOf(probe.target) = %q; want %q", got, probeTargetClass)
	}

	// A query with the class name finds the row: QueryValue canonicalises
	// it to the alias, the way the PHP MorphTypeBuilder does.
	count, err := model.Query[probeOwner]().
		WhereEq("thing_type", core.QueryValue("thing_type", probeTargetClass)).
		Count(ctx)
	if err != nil {
		t.Fatalf("counting by the class name: %v", err)
	}
	if count != 1 {
		t.Errorf("a query with the class name found %d rows; want 1", count)
	}

	// A query with the alias finds the row unchanged.
	count, err = model.Query[probeOwner]().WhereEq("thing_type", "probe.target").Count(ctx)
	if err != nil {
		t.Fatalf("counting by the alias: %v", err)
	}
	if count != 1 {
		t.Errorf("a query with the alias found %d rows; want 1", count)
	}

	// A WhereIn with the canonicalised class name finds the row.
	count, err = model.Query[probeOwner]().
		WhereIn("thing_type", []any{core.QueryValue("thing_type", probeTargetClass)}).
		Count(ctx)
	if err != nil {
		t.Fatalf("counting by WhereIn: %v", err)
	}
	if count != 1 {
		t.Errorf("a WhereIn with the class name found %d rows; want 1", count)
	}

	// An orWhere with the canonicalised class name finds the row.
	count, err = model.Query[probeOwner]().
		WhereEq("id", 0).
		OrWhere("thing_type", "=", core.QueryValue("thing_type", probeTargetClass)).
		Count(ctx)
	if err != nil {
		t.Fatalf("counting with orWhere: %v", err)
	}
	if count != 1 {
		t.Errorf("an orWhere with the class name found %d rows; want 1", count)
	}

	// The negated form finds nothing.
	count, err = model.Query[probeOwner]().
		Where("thing_type", "!=", core.QueryValue("thing_type", probeTargetClass)).
		Count(ctx)
	if err != nil {
		t.Fatalf("counting with !=: %v", err)
	}
	if count != 0 {
		t.Errorf("a != query found %d rows; want 0", count)
	}
}

// TestAssigningTheAliasOrAnUnmappedValueIsKeptAsItIs ports
// test_assigning_the_alias_or_an_unmapped_value_is_kept_as_it_is.
func TestAssigningTheAliasOrAnUnmappedValueIsKeptAsItIs(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	useProbeAliases(t)
	createProbeTables(t, ctx)

	// The alias is kept; an unmapped value is kept.
	aliasOwner := probeOwner{ThingType: ptr(core.Canonical("probe.target")), ThingID: ptr(int64(1))}
	unknownOwner := probeOwner{ThingType: ptr(core.Canonical(`Unknown\Thing`)), ThingID: ptr(int64(2))}
	if err := model.Create(ctx, &aliasOwner); err != nil {
		t.Fatalf("creating the alias owner: %v", err)
	}
	if err := model.Create(ctx, &unknownOwner); err != nil {
		t.Fatalf("creating the unknown owner: %v", err)
	}

	owners, err := model.Query[probeOwner]().OrderBy("id").Get(ctx)
	if err != nil {
		t.Fatalf("reading the owners back: %v", err)
	}
	if len(owners) != 2 {
		t.Fatalf("read %d owners; want 2", len(owners))
	}
	if owners[0].ThingType == nil || *owners[0].ThingType != "probe.target" {
		t.Errorf("the alias owner stores %v; want probe.target", owners[0].ThingType)
	}
	if owners[1].ThingType == nil || *owners[1].ThingType != `Unknown\Thing` {
		t.Errorf("the unknown owner stores %v; want Unknown\\Thing", owners[1].ThingType)
	}

	// The stored alias resolves to the class; the unmapped value passes
	// through, the way the PHP cast shows it.
	if got := core.ClassOf(*owners[0].ThingType); got != probeTargetClass {
		t.Errorf("ClassOf(probe.target) = %q; want %q", got, probeTargetClass)
	}
	if got := core.ClassOf(*owners[1].ThingType); got != `Unknown\Thing` {
		t.Errorf("ClassOf(Unknown\\Thing) = %q; want Unknown\\Thing", got)
	}
}

// TestTheRelationResolvesTheStoredAliasInBothDirections ports
// test_the_relation_resolves_the_stored_alias_in_both_directions. The PHP
// test resolves the owner's morphTo relation through the stored alias; the
// Go port makes the resolution explicit: ClassOf the stored alias answers
// the class, and the target is found by its id.
func TestTheRelationResolvesTheStoredAliasInBothDirections(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	useProbeAliases(t)
	createProbeTables(t, ctx)

	// The target exists; the owner points at it through the alias.
	target := probeTarget{Name: "a"}
	if err := model.Create(ctx, &target); err != nil {
		t.Fatalf("creating the target: %v", err)
	}

	owner := probeOwner{
		ThingType: ptr(core.Canonical(probeTargetClass)),
		ThingID:   ptr(target.ID),
	}
	if err := model.Create(ctx, &owner); err != nil {
		t.Fatalf("creating the owner: %v", err)
	}

	// Reading the owner back: the stored alias resolves to the class, and
	// the target is the row the owner points at.
	fresh, err := model.Find[probeOwner](ctx, owner.ID)
	if err != nil {
		t.Fatalf("reading the owner back: %v", err)
	}
	if got := core.ClassOf(*fresh.ThingType); got != probeTargetClass {
		t.Fatalf("ClassOf(%q) = %q; want %q", *fresh.ThingType, got, probeTargetClass)
	}
	resolved, err := model.Find[probeTarget](ctx, *fresh.ThingID)
	if err != nil {
		t.Fatalf("finding the target: %v", err)
	}
	if resolved.Name != "a" {
		t.Errorf("the resolved target is %q; want a", resolved.Name)
	}

	// Re-associating the owner stores the alias again, the way the PHP
	// test's associate + save does.
	other := probeTarget{Name: "b"}
	if err := model.Create(ctx, &other); err != nil {
		t.Fatalf("creating the second target: %v", err)
	}
	if err := model.Update(ctx, &fresh, db.Values{
		"thing_type": core.Canonical(probeTargetClass),
		"thing_id":   other.ID,
	}); err != nil {
		t.Fatalf("re-associating the owner: %v", err)
	}

	stored, err := model.Find[probeOwner](ctx, owner.ID)
	if err != nil {
		t.Fatalf("reading the owner back: %v", err)
	}
	if stored.ThingType == nil || *stored.ThingType != "probe.target" {
		t.Errorf("the re-associated owner stores %v; want probe.target", stored.ThingType)
	}
}