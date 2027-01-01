package identity_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/identity"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the PHP AuditLogTest
// (api/packages/identity/tests/Feature/AuditLogTest.php, 7 methods): the
// hash-chained audit trail the IdentityAuditLog service writes — the chain
// verifies, only known actions are accepted, an edited, removed or truncated
// row breaks the chain, the PostgreSQL triggers refuse UPDATE, DELETE and
// TRUNCATE, and the row hash does not depend on the order of the data keys.
//
// The trigger tests run on the PostgreSQL test database; they skip on any
// other driver, the PHP skipUnlessPgsql (deviations.md).

// auditLogFill records the three rows the PHP AuditLogTest's fill() carries:
// a sign-in with nested data, a refused sign-in and a provider creation.
func auditLogFill(t *testing.T, ctx context.Context) {
	t.Helper()

	actorIdp := identity.ActorIdp
	subjectType := "user"
	subjectID := "7"

	if _, err := identity.Record(ctx, "sso.login", identity.AuditContext{
		Actor:       &actorIdp,
		SubjectType: &subjectType,
		SubjectID:   &subjectID,
		Data:        map[string]any{"b": 2, "a": map[string]any{"y": 1, "x": 2}},
	}); err != nil {
		t.Fatalf("recording sso.login: %v", err)
	}

	if _, err := identity.Record(ctx, "sso.login_failed", identity.AuditContext{
		Actor: &actorIdp,
		Data:  map[string]any{"reason": "expired"},
	}); err != nil {
		t.Fatalf("recording sso.login_failed: %v", err)
	}

	if _, err := identity.Record(ctx, "provider.created", identity.AuditContext{
		Actor: ptrAuditLog(identity.ActorSystem),
	}); err != nil {
		t.Fatalf("recording provider.created: %v", err)
	}
}

// ptrAuditLog answers a pointer to s, for the audit contexts.
func ptrAuditLog(s string) *string { return &s }

// auditLogRows reads the tenant's audit rows in id order.
func auditLogRows(t *testing.T, ctx context.Context) []identity.IdentityAudit {
	t.Helper()

	rows, err := model.Query[identity.IdentityAudit]().OrderBy("id").Get(ctx)
	if err != nil {
		t.Fatalf("reading the audit rows: %v", err)
	}

	return rows
}

// auditLogSkipUnlessPgsql skips the test on a driver without the append-only
// triggers, the PHP skipUnlessPgsql.
func auditLogSkipUnlessPgsql(t *testing.T, ctx context.Context) {
	t.Helper()

	if db.From(ctx).Dialect() != db.Postgres {
		t.Skip("The append-only trigger is PostgreSQL only (as in ADR 0034).")
	}
}

// TestAuditLogRowsAreChainedAndTheChainVerifies ports
// testRowsAreChainedAndTheChainVerifies: an empty trail verifies with zero
// checked rows; after three rows the first chains from the genesis hash, each
// row chains from the previous one's hash, and the trail verifies.
func TestAuditLogRowsAreChainedAndTheChainVerifies(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		empty, err := identity.Verify(ctx)
		if err != nil {
			return err
		}
		if !empty.OK || empty.Checked != 0 || empty.BrokenID != nil || empty.Reason != nil {
			t.Errorf("Verify on the empty trail = %+v, want ok with 0 checked and no broken id or reason", empty)
		}

		auditLogFill(t, ctx)

		rows := auditLogRows(t, ctx)
		if len(rows) != 3 {
			t.Fatalf("the trail carries %d rows, want 3", len(rows))
		}
		if rows[0].PrevHash != identity.Genesis {
			t.Errorf("the first row chains from %q, want the genesis hash", rows[0].PrevHash)
		}
		if rows[1].PrevHash != rows[0].Hash {
			t.Error("the second row does not chain from the first row's hash")
		}
		if rows[2].PrevHash != rows[1].Hash {
			t.Error("the third row does not chain from the second row's hash")
		}

		result, err := identity.Verify(ctx)
		if err != nil {
			return err
		}
		if !result.OK || result.Checked != 3 || result.BrokenID != nil || result.Reason != nil {
			t.Errorf("Verify = %+v, want ok with 3 checked and no broken id or reason", result)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("verifying the audit chain: %v", err)
	}
}

// TestAuditLogOnlyKnownActionsAreAccepted ports testOnlyKnownActionsAreAccepted:
// an action outside the known list is refused before anything is written.
func TestAuditLogOnlyKnownActionsAreAccepted(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if _, err := identity.Record(ctx, "sso.something_else", identity.AuditContext{}); err == nil {
			t.Error("Record with an unknown action succeeded, want an error")
		}

		count, err := model.Query[identity.IdentityAudit]().Count(ctx)
		if err != nil {
			return err
		}
		if count != 0 {
			t.Errorf("the refused action stored %d rows, want 0", count)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("recording the unknown action: %v", err)
	}
}

// TestAuditLogAnEditedRowBreaksTheChain ports testAnEditedRowBreaksTheChain:
// editing a row breaks the chain at that row — the trigger is disabled for the
// edit, the way the PHP withoutImmutabilityTrigger does inside its test
// transaction.
func TestAuditLogAnEditedRowBreaksTheChain(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		auditLogSkipUnlessPgsql(t, ctx)
		auditLogFill(t, ctx)

		middle := auditLogRows(t, ctx)[1].ID

		if _, err := db.Exec(ctx, "alter table identity_audit disable trigger identity_audit_no_change"); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "update identity_audit set data = '{\"reason\": \"nothing happened\"}'::jsonb where id = ?", middle); err != nil {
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
		if result.Checked != 1 {
			t.Errorf("Verify checked %d rows, want 1", result.Checked)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("testing the edited audit chain: %v", err)
	}
}

// TestAuditLogARemovedRowBreaksTheChain ports testARemovedRowBreaksTheChain:
// removing a row breaks the chain at the row after it.
func TestAuditLogARemovedRowBreaksTheChain(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		auditLogSkipUnlessPgsql(t, ctx)
		auditLogFill(t, ctx)

		middle := auditLogRows(t, ctx)[1].ID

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

		return nil
	})
	if err != nil {
		t.Fatalf("testing the removed audit row: %v", err)
	}
}

// TestAuditLogTruncatingTheTailIsDetectedByTheHead ports
// testTruncatingTheTailIsDetectedByTheHead: removing the last row leaves the
// head row pointing past the end of the trail, and the verification reports
// the missing entries.
func TestAuditLogTruncatingTheTailIsDetectedByTheHead(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		auditLogSkipUnlessPgsql(t, ctx)
		auditLogFill(t, ctx)

		last := auditLogRows(t, ctx)[2].ID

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
		if result.Reason == nil || !strings.Contains(*result.Reason, "missing") {
			t.Errorf("Verify reason = %v, want it to mention the missing entries", result.Reason)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("testing the missing audit tail: %v", err)
	}
}

// TestAuditLogTheDatabaseRefusesUpdatesAndDeletes ports
// testTheDatabaseRefusesUpdatesAndDeletes: the PostgreSQL triggers refuse
// UPDATE, DELETE and TRUNCATE on identity_audit, and the trail is untouched.
func TestAuditLogTheDatabaseRefusesUpdatesAndDeletes(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		auditLogSkipUnlessPgsql(t, ctx)
		auditLogFill(t, ctx)

		attempts := []struct {
			name string
			sql  string
		}{
			{"update", "update identity_audit set action = 'x'"},
			{"delete", "delete from identity_audit"},
			{"truncate", "truncate table identity_audit"},
		}

		for _, attempt := range attempts {
			_, err := db.Exec(ctx, attempt.sql)
			if err == nil {
				t.Errorf("the %s attempt succeeded, want the append-only trigger to refuse it", attempt.name)
				continue
			}
			if !strings.Contains(err.Error(), "append-only") {
				t.Errorf("the %s attempt failed with %q, want the append-only message", attempt.name, err.Error())
			}
		}

		count, err := model.Query[identity.IdentityAudit]().Count(ctx)
		if err != nil {
			return err
		}
		if count != 3 {
			t.Errorf("the trail carries %d rows after the refused attempts, want 3", count)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("testing the append-only triggers: %v", err)
	}
}

// TestAuditLogTheHashDoesNotDependOnTheOrderOfKeys ports
// testTheHashDoesNotDependOnTheOrderOfKeys: the canonical row hash sorts the
// data map's keys, so two rows that differ only in the key order hash the
// same, and a different previous hash gives a different hash.
func TestAuditLogTheHashDoesNotDependOnTheOrderOfKeys(t *testing.T) {
	row := identity.AuditRow{
		Actor:     "idp",
		Action:    "sso.login",
		CreatedAt: time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC),
	}

	first := row
	first.Data = map[string]any{"b": 1, "a": 2}

	second := row
	second.Data = map[string]any{"a": 2, "b": 1}

	a := identity.HashOf("p", first)
	b := identity.HashOf("p", second)

	if a != b {
		t.Errorf("the key order changed the hash: %q vs %q", a, b)
	}

	other := identity.HashOf("q", second)
	if a == other {
		t.Errorf("a different previous hash gave the same hash %q", a)
	}
}