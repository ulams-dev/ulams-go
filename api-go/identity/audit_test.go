package identity_test

import (
	"context"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/identity"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// recordAuditRows records one row per action through the audit log, the way
// the PHP services call IdentityAuditLog::record.
func recordAuditRows(t *testing.T, ctx context.Context, actions ...string) {
	t.Helper()

	for _, action := range actions {
		if _, err := identity.Record(ctx, action, identity.AuditContext{
			Data: map[string]any{"key": "value"},
		}); err != nil {
			t.Fatalf("recording %s: %v", action, err)
		}
	}
}

// auditRows reads the tenant's audit rows in id order.
func auditRows(t *testing.T, ctx context.Context) []identity.IdentityAudit {
	t.Helper()

	rows, err := model.Query[identity.IdentityAudit]().OrderBy("id").Get(ctx)
	if err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}

	return rows
}

// TestIdentityAuditChainVerifies records several rows and verifies the
// chain: the trail verifies end to end and the head row tracks its end.
func TestIdentityAuditChainVerifies(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// An unknown action is refused before anything is written.
		if _, err := identity.Record(ctx, "nope", identity.AuditContext{}); err == nil {
			t.Error("Record with an unknown action succeeded, want an error")
		}

		recordAuditRows(t, ctx, "sso.login", "provider.created", "scim.token_created")

		result, err := identity.Verify(ctx)
		if err != nil {
			return err
		}
		if !result.OK {
			t.Errorf("Verify = %+v, want ok", result)
		}
		if result.Checked != 3 {
			t.Errorf("Verify checked %d rows, want 3", result.Checked)
		}
		if result.BrokenID != nil || result.Reason != nil {
			t.Errorf("Verify = %+v, want no broken id and no reason", result)
		}

		// The head row tracks the end of the trail.
		rows := auditRows(t, ctx)
		lastID, err := db.Table("identity_audit_head").WhereEq("id", 1).Value[int64](ctx, "last_id")
		if err != nil {
			return err
		}
		lastHash, err := db.Table("identity_audit_head").WhereEq("id", 1).Value[string](ctx, "last_hash")
		if err != nil {
			return err
		}

		if lastID != rows[2].ID {
			t.Errorf("the head last_id = %d, want the last row's id %d", lastID, rows[2].ID)
		}
		if lastHash != rows[2].Hash {
			t.Errorf("the head last_hash = %q, want the last row's hash", lastHash)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("verifying the audit chain: %v", err)
	}
}

// TestIdentityAuditChainBreaksOnEdit records several rows, edits one and
// verifies the chain breaks at that row. The append-only trigger refuses
// UPDATE, so the test disables it for the edit and re-enables it after; the
// trigger-level refusal itself is covered by
// TestIdentityAuditIsAppendOnly (task 101429).
func TestIdentityAuditChainBreaksOnEdit(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		recordAuditRows(t, ctx, "sso.login", "provider.created", "scim.token_created")

		rows := auditRows(t, ctx)
		middle := rows[1].ID

		if _, err := db.Exec(ctx, "alter table identity_audit disable trigger identity_audit_no_change"); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "update identity_audit set actor = ? where id = ?", "scim", middle); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "alter table identity_audit enable trigger identity_audit_no_change"); err != nil {
			return err
		}

		result, err := identity.Verify(ctx)
		if err != nil {
			return err
		}
		if result.OK {
			t.Error("Verify = ok after the edit, want the chain broken")
		}
		if result.BrokenID == nil || *result.BrokenID != middle {
			t.Errorf("Verify broken_id = %v, want the edited row's id %d", result.BrokenID, middle)
		}
		if result.Reason == nil || *result.Reason != "The entry was changed after it was written." {
			t.Errorf("Verify reason = %v, want the changed-entry reason", result.Reason)
		}
		if result.Checked != 1 {
			t.Errorf("Verify checked %d rows, want 1", result.Checked)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("testing the edited audit chain: %v", err)
	}
}

// TestIdentityAuditChainBreaksOnRemoval records several rows, removes the
// middle one and verifies the link to the next row breaks.
func TestIdentityAuditChainBreaksOnRemoval(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		recordAuditRows(t, ctx, "sso.login", "provider.created", "scim.token_created")

		rows := auditRows(t, ctx)
		middle := rows[1].ID
		last := rows[2].ID

		if _, err := db.Exec(ctx, "alter table identity_audit disable trigger identity_audit_no_change"); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "delete from identity_audit where id = ?", middle); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "alter table identity_audit enable trigger identity_audit_no_change"); err != nil {
			return err
		}

		result, err := identity.Verify(ctx)
		if err != nil {
			return err
		}
		if result.OK {
			t.Error("Verify = ok after the removal, want the chain broken")
		}
		if result.BrokenID == nil || *result.BrokenID != last {
			t.Errorf("Verify broken_id = %v, want the row after the removed one, %d", result.BrokenID, last)
		}
		if result.Reason == nil || *result.Reason != "The link to the previous entry does not match (an entry was removed or reordered)." {
			t.Errorf("Verify reason = %v, want the removed-or-reordered reason", result.Reason)
		}
		if result.Checked != 1 {
			t.Errorf("Verify checked %d rows, want 1", result.Checked)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("testing the removed audit row: %v", err)
	}
}

// TestIdentityAuditChainBreaksOnMissingTail records several rows, removes
// the last one and verifies the head row reports the missing tail.
func TestIdentityAuditChainBreaksOnMissingTail(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		recordAuditRows(t, ctx, "sso.login", "provider.created", "scim.token_created")

		rows := auditRows(t, ctx)
		last := rows[2].ID

		if _, err := db.Exec(ctx, "alter table identity_audit disable trigger identity_audit_no_change"); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "delete from identity_audit where id = ?", last); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "alter table identity_audit enable trigger identity_audit_no_change"); err != nil {
			return err
		}

		result, err := identity.Verify(ctx)
		if err != nil {
			return err
		}
		if result.OK {
			t.Error("Verify = ok after the tail removal, want the chain broken")
		}
		if result.BrokenID == nil || *result.BrokenID != last {
			t.Errorf("Verify broken_id = %v, want the missing row's id %d", result.BrokenID, last)
		}
		if result.Reason == nil || *result.Reason != "Entries at the end of the trail are missing." {
			t.Errorf("Verify reason = %v, want the missing-tail reason", result.Reason)
		}
		if result.Checked != 2 {
			t.Errorf("Verify checked %d rows, want 2", result.Checked)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("testing the missing audit tail: %v", err)
	}
}

// TestIdentityAuditChainIsPerTenant is the isolation test: the audit rows
// recorded in tenant a's database are invisible to tenant b — b's trail is
// empty and verifies with zero checked rows.
func TestIdentityAuditChainIsPerTenant(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		recordAuditRows(t, ctx, "sso.login", "provider.created")

		return nil
	})
	if err != nil {
		t.Fatalf("recording the audit rows in tenant a: %v", err)
	}

	err = tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		rows := auditRows(t, ctx)
		if len(rows) != 0 {
			t.Errorf("tenant b sees %d audit rows, want 0", len(rows))
		}

		result, err := identity.Verify(ctx)
		if err != nil {
			return err
		}
		if !result.OK || result.Checked != 0 {
			t.Errorf("Verify on tenant b = %+v, want ok with 0 checked", result)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("verifying tenant b's empty trail: %v", err)
	}
}
