package identity_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/identity"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the identity audit admin handler behaviour of the PHP
// AuditLogTest (api/packages/identity/tests/Feature/AuditLogTest.php): the
// audit trail list with its filters and the hash-chain verification, plus the
// permission denial, the invalid-query 422 and the two-tenant isolation proof.
// The full 1:1 port of AuditLogTest happens in task 101429; this file covers
// these routes' main behaviour.

// auditListEnvelope decodes the compat envelope around the audit list.
type auditListEnvelope struct {
	Success bool             `json:"success"`
	Message string           `json:"message"`
	Data    []map[string]any `json:"data"`
}

// auditVerifyEnvelope decodes the compat envelope around the verify result.
type auditVerifyEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		OK       bool    `json:"ok"`
		Checked  int     `json:"checked"`
		BrokenID *int64  `json:"broken_id"`
		Reason   *string `json:"reason"`
	} `json:"data"`
}

// seedAuditRows creates a SCIM token for the provider and revokes it, writing
// the scim.token_created and scim.token_revoked audit rows, and answers the
// provider id and the token id.
func seedAuditRows(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, host, token string) (providerID, tokenID string) {
	t.Helper()

	provider := createProvider(t, client, tenant, nil)
	base := scimTokenBase(provider.ID.String())

	created := client.Do(apiRequest(http.MethodPost, base, host, token, map[string]any{"name": "audit-token"}))
	created.AssertCreated()
	tokenID = created.JSON[scimEnvelope]().Data["id"].(string)

	revoked := client.Do(apiRequest(http.MethodDelete, base+"/"+tokenID, host, token, nil))
	revoked.AssertOK()

	return provider.ID.String(), tokenID
}

// TestAuditAdminListPortsTheIndexAction: an administrator holding
// identity_audit_read sees the tenant's audit trail, newest first, each row in
// the shape the PHP controller maps.
func TestAuditAdminListPortsTheIndexAction(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionAuditRead, identity.PermissionScimManage)

	providerID, createdID := seedAuditRows(t, client, a, tenancytest.HostA, token)

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("message", "")

	rows := list.JSON[auditListEnvelope]().Data
	if len(rows) != 2 {
		t.Fatalf("the audit list carries %d rows, want 2 (created and revoked)", len(rows))
	}

	// Newest first: the revocation row leads.
	if rows[0]["action"] != "scim.token_revoked" {
		t.Errorf("the newest row's action = %v, want scim.token_revoked", rows[0]["action"])
	}
	if rows[1]["action"] != "scim.token_created" {
		t.Errorf("the older row's action = %v, want scim.token_created", rows[1]["action"])
	}

	// The row carries the fields the PHP controller maps.
	row := rows[1]
	if row["actor"] != "user" {
		t.Errorf("the row's actor = %v, want user", row["actor"])
	}
	if row["provider_id"] != providerID {
		t.Errorf("the row's provider_id = %v, want %v", row["provider_id"], providerID)
	}
	if row["subject_type"] != "token" {
		t.Errorf("the row's subject_type = %v, want token", row["subject_type"])
	}
	if row["subject_id"] == nil || row["subject_id"] == "" {
		t.Errorf("the row's subject_id = %v, want the token's id", row["subject_id"])
	}
	if row["hash"] == nil || len(row["hash"].(string)) != 64 {
		t.Errorf("the row's hash = %v, want a 64-character hash", row["hash"])
	}
	if row["created_at"] == nil || row["created_at"] == "" {
		t.Errorf("the row's created_at = %v, want a timestamp", row["created_at"])
	}
	// The data carries the token id and the name, never the secret.
	data, ok := row["data"].(map[string]any)
	if !ok {
		t.Fatalf("the row's data = %v, want an object", row["data"])
	}
	if data["token_id"] != createdID {
		t.Errorf("the row's data.token_id = %v, want %v", data["token_id"], createdID)
	}
	if data["name"] != "audit-token" {
		t.Errorf("the row's data.name = %v, want audit-token", data["name"])
	}
	if _, hasSecret := data["token"]; hasSecret {
		t.Errorf("the row's data carries a secret: %v", data["token"])
	}

	// The user_agent, request_id and prev_hash columns stay out.
	for _, key := range []string{"user_agent", "request_id", "prev_hash"} {
		if _, present := row[key]; present {
			t.Errorf("the row carries %s, want it out of the API shape", key)
		}
	}
}

// TestAuditAdminListFilters: the action, provider_id, before_id and limit
// filters narrow the trail the way the PHP when() clauses do.
func TestAuditAdminListFilters(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionAuditRead, identity.PermissionScimManage)

	providerID, _ := seedAuditRows(t, client, a, tenancytest.HostA, token)

	// The action filter narrows to one row.
	byAction := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?action=scim.token_created", tenancytest.HostA, token, nil))
	byAction.AssertOK()
	if rows := byAction.JSON[auditListEnvelope]().Data; len(rows) != 1 || rows[0]["action"] != "scim.token_created" {
		t.Errorf("the action filter = %+v, want the single created row", rows)
	}

	// The provider_id filter keeps the rows of this provider.
	byProvider := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?provider_id="+providerID, tenancytest.HostA, token, nil))
	byProvider.AssertOK()
	if rows := byProvider.JSON[auditListEnvelope]().Data; len(rows) != 2 {
		t.Errorf("the provider filter = %+v, want both rows", rows)
	}

	// The limit filter caps the page.
	limited := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?limit=1", tenancytest.HostA, token, nil))
	limited.AssertOK()
	if rows := limited.JSON[auditListEnvelope]().Data; len(rows) != 1 {
		t.Errorf("the limit filter = %+v, want 1 row", rows)
	}

	// The before_id filter answers the rows older than the cursor: the oldest
	// row's id, so nothing is older.
	all := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit", tenancytest.HostA, token, nil))
	allRows := all.JSON[auditListEnvelope]().Data
	oldestID := int64(allRows[len(allRows)-1]["id"].(float64))
	older := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?before_id="+strconv.FormatInt(oldestID, 10), tenancytest.HostA, token, nil))
	older.AssertOK()
	if rows := older.JSON[auditListEnvelope]().Data; len(rows) != 0 {
		t.Errorf("the before_id filter = %+v, want no older rows", rows)
	}
}

// TestAuditAdminVerifyPortsTheVerifyAction: the verification recomputes the
// hash chain and answers {ok, checked, broken_id, reason}.
func TestAuditAdminVerifyPortsTheVerifyAction(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionAuditRead, identity.PermissionScimManage)

	seedAuditRows(t, client, a, tenancytest.HostA, token)

	verify := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit/verify", tenancytest.HostA, token, nil))
	verify.AssertOK()
	verify.AssertJSONPath("success", true)
	verify.AssertJSONPath("message", "")
	verify.AssertJSONPath("data.ok", true)
	verify.AssertJSONPath("data.checked", 2)
	verify.AssertJSONPath("data.broken_id", nil)
	verify.AssertJSONPath("data.reason", nil)
}

// TestAuditAdminVerifyDetectsATamperedRow: editing a row breaks the chain from
// there on, and the verification reports the broken id and the reason. The
// append-only trigger refuses an UPDATE, so the test disables it for the edit
// and re-enables it after, the way the audit-chain test does.
func TestAuditAdminVerifyDetectsATamperedRow(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionAuditRead, identity.PermissionScimManage)

	seedAuditRows(t, client, a, tenancytest.HostA, token)

	// Tamper with the oldest (created) row: the chain breaks at it.
	var tamperedID int64
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		rows, err := model.Query[identity.IdentityAudit]().OrderBy("id").Get(ctx)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			t.Fatal("no audit rows to tamper with")
		}
		tamperedID = rows[0].ID

		if _, err := db.Exec(ctx, "alter table identity_audit disable trigger identity_audit_no_change"); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "update identity_audit set actor = ? where id = ?", "scim", tamperedID); err != nil {
			return err
		}
		_, err = db.Exec(ctx, "alter table identity_audit enable trigger identity_audit_no_change")

		return err
	}); err != nil {
		t.Fatalf("tampering with the audit row: %v", err)
	}

	verify := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit/verify", tenancytest.HostA, token, nil))
	verify.AssertOK()

	result := verify.JSON[auditVerifyEnvelope]().Data
	if result.OK {
		t.Error("the verify result ok = true, want false after the tamper")
	}
	if result.BrokenID == nil || *result.BrokenID != tamperedID {
		t.Errorf("the verify result broken_id = %v, want the tampered row's id %d", result.BrokenID, tamperedID)
	}
	if result.Reason == nil || *result.Reason != "The entry was changed after it was written." {
		t.Errorf("the verify result reason = %v, want the changed-entry reason", result.Reason)
	}
}

// TestAuditAdminPermissionDenial: a user without the identity_audit_read
// permission is refused with the 403 the PHP AccessDeniedHttpException renders.
func TestAuditAdminPermissionDenial(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionProviderManage)

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit", tenancytest.HostA, token, nil))
	list.AssertStatus(http.StatusForbidden)
	list.AssertJSONPath("error", "This action is unauthorized.")

	verify := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit/verify", tenancytest.HostA, token, nil))
	verify.AssertStatus(http.StatusForbidden)
}

// TestAuditAdminInvalidQueryAnswers422: a query parameter outside its rules
// answers the 422 the PHP validation does.
func TestAuditAdminInvalidQueryAnswers422(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	token := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionAuditRead, identity.PermissionScimManage)

	// An unknown action.
	badAction := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?action=nope", tenancytest.HostA, token, nil))
	badAction.AssertUnprocessable()
	badAction.AssertJSONPath("errors.action.0", "The selected action is invalid.")

	// A non-uuid provider id.
	badProvider := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?provider_id=not-a-uuid", tenancytest.HostA, token, nil))
	badProvider.AssertUnprocessable()
	badProvider.AssertJSONPath("errors.provider_id.0", "The provider id must be a valid UUID.")

	// A limit above the cap.
	badLimit := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit?limit=999", tenancytest.HostA, token, nil))
	badLimit.AssertUnprocessable()
	badLimit.AssertJSONPath("errors.limit.0", "The limit must not be greater than 200.")
}

// TestAuditAdminTwoTenantIsolation proves the audit rows of tenant a are
// invisible to tenant b, and tenant b's audit list is empty.
func TestAuditAdminTwoTenantIsolation(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	tokenA := setupAdminUser(t, client, a, "Alice", "alice@a.test", identity.PermissionAuditRead, identity.PermissionScimManage)
	tokenB := setupAdminUser(t, client, b, "Bea", "bea@b.test", identity.PermissionAuditRead, identity.PermissionScimManage)

	seedAuditRows(t, client, a, tenancytest.HostA, tokenA)

	// Tenant b's audit list is empty.
	listB := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	if rows := listB.JSON[auditListEnvelope]().Data; len(rows) != 0 {
		t.Fatalf("tenant b's audit list = %+v, want it empty", rows)
	}

	// Tenant b's verify sees an empty, intact trail.
	verifyB := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit/verify", tenancytest.HostB, tokenB, nil))
	verifyB.AssertOK()
	if result := verifyB.JSON[auditVerifyEnvelope]().Data; !result.OK || result.Checked != 0 {
		t.Errorf("tenant b's verify = %+v, want an empty intact trail", result)
	}

	// Tenant a's verify sees its own two rows.
	verifyA := client.Do(apiRequest(http.MethodGet, "/api/admin/identity/audit/verify", tenancytest.HostA, tokenA, nil))
	verifyA.AssertOK()
	if result := verifyA.JSON[auditVerifyEnvelope]().Data; !result.OK || result.Checked != 2 {
		t.Errorf("tenant a's verify = %+v, want ok with 2 checked", result)
	}
}

