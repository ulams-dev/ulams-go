package tenancy_test

import (
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/tenancy"
	"app/tests"
)

// createParent writes the parent tenant row the derivation service checks
// against and returns it.
func createParent(t *testing.T, client *laraveltest.Client) tenancy.Tenant {
	t.Helper()

	return createTenant(t, client, "policy", "policy.localhost", tenancy.StatusActive)
}

// TestRegisterDerivationRecordsTheRow covers the PHP
// TenantDerivations::register happy path: an active ledger row with every
// field, the requester recorded.
func TestRegisterDerivationRecordsTheRow(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	derivation, err := tenancy.RegisterDerivation(ctx, "dept-academy", "policy", "academy", "ref-1", strPtr("school-template"), strPtr("admin"))
	if err != nil {
		t.Fatalf("registering the derivation: %v", err)
	}

	if derivation.TenantSlug != "dept-academy" || derivation.ParentSlug != "policy" {
		t.Errorf("the derivation is %+v", derivation)
	}
	if derivation.Purpose != "academy" || derivation.Reference != "ref-1" {
		t.Errorf("the derivation is %+v", derivation)
	}
	if derivation.TemplateSlug == nil || *derivation.TemplateSlug != "school-template" {
		t.Errorf("the derivation lost its template: %+v", derivation)
	}
	if derivation.RequestedBy == nil || *derivation.RequestedBy != "admin" {
		t.Errorf("the derivation lost its requester: %+v", derivation)
	}
	if derivation.Status != tenancy.DerivationActive {
		t.Errorf("the derivation status is %q, want active", derivation.Status)
	}
	if derivation.DeletedAt != nil {
		t.Errorf("the new derivation carries deleted_at: %v", derivation.DeletedAt)
	}

	// The row is in the database.
	stored, err := model.Find[tenancy.TenantDerivation](ctx, derivation.ID)
	if err != nil {
		t.Fatalf("reloading the derivation: %v", err)
	}
	if stored.Status != tenancy.DerivationActive || stored.TenantSlug != "dept-academy" {
		t.Errorf("the stored derivation is %+v", stored)
	}
}

// TestRegisterDerivationValidatesThePurpose covers the PHP
// PURPOSE_PATTERN guard: 2-32 lowercase letters, digits and underscores,
// starting with a letter.
func TestRegisterDerivationValidatesThePurpose(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	for _, purpose := range []string{
		"",
		"a",
		"Academy",
		"1academy",
		"a cademy",
		"a-cademy",
		strings.Repeat("a", 33),
	} {
		if _, err := tenancy.RegisterDerivation(ctx, "child", "policy", purpose, "ref-1", nil, nil); err == nil {
			t.Errorf("RegisterDerivation with the purpose %q answered no error, want the purpose refusal", purpose)
		}
	}

	// The boundary slugs pass: two characters and thirty-two.
	if _, err := tenancy.RegisterDerivation(ctx, "child", "policy", "ab", "ref-1", nil, nil); err != nil {
		t.Errorf("RegisterDerivation with the purpose %q = %v, want no error", "ab", err)
	}
	if _, err := tenancy.RegisterDerivation(ctx, "child2", "policy", strings.Repeat("a", 32), "ref-2", nil, nil); err != nil {
		t.Errorf("RegisterDerivation with the 32-character purpose = %v, want no error", err)
	}
}

// TestRegisterDerivationValidatesTheReference covers the PHP reference
// guard: trimmed, 1 to 128 characters.
func TestRegisterDerivationValidatesTheReference(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	for _, reference := range []string{"", "   ", strings.Repeat("r", 129)} {
		if _, err := tenancy.RegisterDerivation(ctx, "child", "policy", "academy", reference, nil, nil); err == nil {
			t.Errorf("RegisterDerivation with the reference %q answered no error, want the reference refusal", reference)
		}
	}

	derivation, err := tenancy.RegisterDerivation(ctx, "child", "policy", "academy", "  ref-1  ", nil, nil)
	if err != nil {
		t.Fatalf("registering the derivation: %v", err)
	}
	if derivation.Reference != "ref-1" {
		t.Errorf("the stored reference is %q, want the trimmed %q", derivation.Reference, "ref-1")
	}
}

// TestRegisterDerivationRequiresAnExistingParent covers the PHP parent
// existence check.
func TestRegisterDerivationRequiresAnExistingParent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	_, err := tenancy.RegisterDerivation(ctx, "child", "missing", "academy", "ref-1", nil, nil)
	if err == nil {
		t.Fatal("RegisterDerivation with the missing parent answered no error")
	}
	if !strings.Contains(err.Error(), "the parent tenant 'missing' does not exist.") {
		t.Errorf("the error is %q, want the PHP message", err)
	}
}

// TestRegisterDerivationRefusesADerivedParent covers the no-chains rule: a
// derived tenant cannot itself be a parent. The derived tenant carries a
// tenant row like the real flow does (ulams:tenant:create --derived-from
// creates both), so the parent existence check passes and the no-chains
// rule is what refuses.
func TestRegisterDerivationRefusesADerivedParent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)
	createTenant(t, client, "child", "child.localhost", tenancy.StatusActive)

	if _, err := tenancy.RegisterDerivation(ctx, "child", "policy", "academy", "ref-1", nil, nil); err != nil {
		t.Fatalf("registering the child: %v", err)
	}

	_, err := tenancy.RegisterDerivation(ctx, "grandchild", "child", "academy", "ref-2", nil, nil)
	if err == nil {
		t.Fatal("RegisterDerivation under the derived parent answered no error")
	}
	if !strings.Contains(err.Error(), "'child' was itself created for another tenant and cannot create tenants.") {
		t.Errorf("the error is %q, want the PHP message", err)
	}
}

// TestTheSameReferenceResumes covers the PHP resume rule: the same
// (parent, purpose, reference) for the same tenant answers the existing
// row; for another tenant it is refused.
func TestTheSameReferenceResumes(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	first, err := tenancy.RegisterDerivation(ctx, "child", "policy", "academy", "ref-1", nil, nil)
	if err != nil {
		t.Fatalf("registering the first derivation: %v", err)
	}

	again, err := tenancy.RegisterDerivation(ctx, "child", "policy", "academy", "ref-1", nil, nil)
	if err != nil {
		t.Fatalf("registering the same derivation again: %v", err)
	}
	if again.ID != first.ID {
		t.Errorf("the second registration answered a new row %d, want the existing %d", again.ID, first.ID)
	}

	// The same reference for another tenant is refused.
	_, err = tenancy.RegisterDerivation(ctx, "other", "policy", "academy", "ref-1", nil, nil)
	if err == nil {
		t.Fatal("RegisterDerivation with the taken reference answered no error")
	}
	if !strings.Contains(err.Error(), "this reference already has the tenant 'child'.") {
		t.Errorf("the error is %q, want the PHP message", err)
	}
}

// TestOnePurposePerTenant covers the PHP rule that a tenant serves one
// purpose: the slug of an active derivation cannot take another.
func TestOnePurposePerTenant(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	if _, err := tenancy.RegisterDerivation(ctx, "child", "policy", "academy", "ref-1", nil, nil); err != nil {
		t.Fatalf("registering the first derivation: %v", err)
	}

	_, err := tenancy.RegisterDerivation(ctx, "child", "policy", "demo", "ref-2", nil, nil)
	if err == nil {
		t.Fatal("RegisterDerivation with the second purpose answered no error")
	}
	if !strings.Contains(err.Error(), "the tenant 'child' was created for another purpose.") {
		t.Errorf("the error is %q, want the PHP message", err)
	}
}

// TestTheQuota covers the PHP quota: at most
// ulams_tenancy.derived.max_per_parent active derivations per parent, the
// TENANCY_MAX_DERIVED_PER_PARENT environment variable with the default 5.
func TestTheQuota(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	for i := range 5 {
		if _, err := tenancy.RegisterDerivation(ctx, "child"+string(rune('a'+i)), "policy", "academy", "ref-"+string(rune('0'+i)), nil, nil); err != nil {
			t.Fatalf("registering child %d: %v", i, err)
		}
	}

	_, err := tenancy.RegisterDerivation(ctx, "childf", "policy", "academy", "ref-5", nil, nil)
	if err == nil {
		t.Fatal("the sixth derivation answered no error, want the quota refusal")
	}
	if !strings.Contains(err.Error(), "'policy' already has 5 tenants created from it; the limit is 5 (TENANCY_MAX_DERIVED_PER_PARENT).") {
		t.Errorf("the error is %q, want the PHP message", err)
	}
}

// TestTheQuotaReadsTheEnvironment covers the
// TENANCY_MAX_DERIVED_PER_PARENT override: a lower limit refuses earlier.
func TestTheQuotaReadsTheEnvironment(t *testing.T) {
	t.Setenv("TENANCY_MAX_DERIVED_PER_PARENT", "2")

	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	if _, err := tenancy.RegisterDerivation(ctx, "childa", "policy", "academy", "ref-1", nil, nil); err != nil {
		t.Fatalf("registering the first child: %v", err)
	}
	if _, err := tenancy.RegisterDerivation(ctx, "childb", "policy", "academy", "ref-2", nil, nil); err != nil {
		t.Fatalf("registering the second child: %v", err)
	}

	_, err := tenancy.RegisterDerivation(ctx, "childc", "policy", "academy", "ref-3", nil, nil)
	if err == nil {
		t.Fatal("the third derivation answered no error, want the quota refusal")
	}
	if !strings.Contains(err.Error(), "the limit is 2 (TENANCY_MAX_DERIVED_PER_PARENT).") {
		t.Errorf("the error is %q, want the limit 2", err)
	}
}

// TestMarkDeletedFreesTheQuota covers the PHP TenantDerivations::markDeleted
// and the quota: the row stays as the record with the deleted status and the
// deleted_at stamp, and the freed slot takes a new tenant.
func TestMarkDeletedFreesTheQuota(t *testing.T) {
	t.Setenv("TENANCY_MAX_DERIVED_PER_PARENT", "2")

	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	first, err := tenancy.RegisterDerivation(ctx, "childa", "policy", "academy", "ref-1", nil, nil)
	if err != nil {
		t.Fatalf("registering the first child: %v", err)
	}
	if _, err := tenancy.RegisterDerivation(ctx, "childb", "policy", "academy", "ref-2", nil, nil); err != nil {
		t.Fatalf("registering the second child: %v", err)
	}

	if _, err := tenancy.RegisterDerivation(ctx, "childc", "policy", "academy", "ref-3", nil, nil); err == nil {
		t.Fatal("the third derivation answered no error, want the quota refusal")
	}

	if err := tenancy.MarkDerivationDeleted(ctx, "childa"); err != nil {
		t.Fatalf("marking the derivation deleted: %v", err)
	}

	stored, err := model.Find[tenancy.TenantDerivation](ctx, first.ID)
	if err != nil {
		t.Fatalf("reloading the derivation: %v", err)
	}
	if stored.Status != tenancy.DerivationDeleted {
		t.Errorf("the status is %q, want deleted", stored.Status)
	}
	if stored.DeletedAt == nil {
		t.Error("the deleted derivation carries no deleted_at")
	}

	// The quota freed: a new tenant fits.
	if _, err := tenancy.RegisterDerivation(ctx, "childc", "policy", "academy", "ref-3", nil, nil); err != nil {
		t.Fatalf("registering after the deletion: %v", err)
	}
}

// TestMarkDeletedFreesTheReference covers the PHP replacement rule: the
// same (parent, purpose, reference) starts a new derivation once the old
// row is deleted, and the deleted row is replaced — the new row is the live
// record.
func TestMarkDeletedFreesTheReference(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	first, err := tenancy.RegisterDerivation(ctx, "childa", "policy", "academy", "ref-1", nil, nil)
	if err != nil {
		t.Fatalf("registering the first child: %v", err)
	}

	if err := tenancy.MarkDerivationDeleted(ctx, "childa"); err != nil {
		t.Fatalf("marking the derivation deleted: %v", err)
	}

	resumed, err := tenancy.RegisterDerivation(ctx, "childa", "policy", "academy", "ref-1", nil, nil)
	if err != nil {
		t.Fatalf("registering the resumed derivation: %v", err)
	}
	if resumed.ID == first.ID {
		t.Errorf("the resumed derivation reused the deleted row %d, want a new one", resumed.ID)
	}
	if resumed.Status != tenancy.DerivationActive {
		t.Errorf("the resumed derivation status is %q, want active", resumed.Status)
	}

	// The deleted row is gone: the ledger holds only the new active row.
	rows, err := model.Query[tenancy.TenantDerivation]().
		WhereEq("tenant_slug", "childa").
		Get(ctx)
	if err != nil {
		t.Fatalf("reading the derivations: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != resumed.ID || rows[0].Status != tenancy.DerivationActive {
		t.Errorf("the ledger holds %+v, want only the new active row", rows)
	}
}

// TestActiveDerivationsOf covers the PHP activeOf: the active tenants of a
// parent, ordered by id; the deleted ones stay out.
func TestActiveDerivationsOf(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	if _, err := tenancy.RegisterDerivation(ctx, "childa", "policy", "academy", "ref-1", nil, nil); err != nil {
		t.Fatalf("registering the first child: %v", err)
	}
	if _, err := tenancy.RegisterDerivation(ctx, "childb", "policy", "academy", "ref-2", nil, nil); err != nil {
		t.Fatalf("registering the second child: %v", err)
	}
	if err := tenancy.MarkDerivationDeleted(ctx, "childa"); err != nil {
		t.Fatalf("marking the derivation deleted: %v", err)
	}

	// Another parent's derivation stays out.
	createTenant(t, client, "other", "other.localhost", tenancy.StatusActive)
	if _, err := tenancy.RegisterDerivation(ctx, "otherchild", "other", "academy", "ref-x", nil, nil); err != nil {
		t.Fatalf("registering the other parent's child: %v", err)
	}

	active, err := tenancy.ActiveDerivationsOf(ctx, "policy")
	if err != nil {
		t.Fatalf("reading the active derivations: %v", err)
	}
	if len(active) != 1 || active[0].TenantSlug != "childb" {
		t.Errorf("the active derivations are %+v, want only childb", active)
	}
}

// TestRegisterDerivationTruncatesTheRequester covers the PHP
// mb_substr($requestedBy, 0, 190).
func TestRegisterDerivationTruncatesTheRequester(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	createParent(t, client)

	derivation, err := tenancy.RegisterDerivation(ctx, "child", "policy", "academy", "ref-1", nil, strPtr(strings.Repeat("r", 200)))
	if err != nil {
		t.Fatalf("registering the derivation: %v", err)
	}
	if derivation.RequestedBy == nil || len([]rune(*derivation.RequestedBy)) != 190 {
		t.Errorf("the stored requester is %d characters, want 190", len([]rune(*derivation.RequestedBy)))
	}
}