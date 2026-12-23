package tenancy_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"app/tenancy"
)

// The platform API's write endpoints (task 101116), proved over HTTP on the
// platform host: the creation queues the provisioning job and answers the
// 202 with the operation, the env patch applies the allow-listed overrides,
// and the deletion queues the delete job behind the confirm. The platform
// authenticates with its own Passport key pair (the helpers live in
// platform_tenants_test.go).

// installPlatformKeys writes the platform's Passport key pair into the
// client's application storage directory, the files EnsurePlatformApi reads,
// and removes them when the test finishes.
func installPlatformKeys(t *testing.T, client *laraveltest.Client, keys platformKeys) {
	t.Helper()

	storagePath := config.From(client.Context()).App.StoragePath()
	if err := os.MkdirAll(storagePath, 0o755); err != nil {
		t.Fatalf("creating the storage directory: %v", err)
	}

	privatePath := filepath.Join(storagePath, tenancy.PassportPrivateKeyFile)
	publicPath := filepath.Join(storagePath, tenancy.PassportPublicKeyFile)
	if err := os.WriteFile(privatePath, []byte(keys.privatePEM), 0o600); err != nil {
		t.Fatalf("writing the platform private key: %v", err)
	}
	if err := os.WriteFile(publicPath, []byte(keys.publicPEM), 0o640); err != nil {
		t.Fatalf("writing the platform public key: %v", err)
	}

	t.Cleanup(func() {
		_ = os.Remove(privatePath)
		_ = os.Remove(publicPath)
	})
}

// platformDo sends a request to path as the given host, carrying token as a
// bearer token when it is not empty and body as a JSON request body when it
// is not nil.
func platformDo(t *testing.T, client *laraveltest.Client, method, path, host, token string, body any) *webtest.Response {
	t.Helper()

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encoding the request body: %v", err)
		}

		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return client.Do(request)
}

// asMap narrows a decoded JSON value to an object, failing the test when it
// is not one.
func asMap(t *testing.T, value any, what string) map[string]any {
	t.Helper()

	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("the %s is %T, want an object", what, value)
	}

	return object
}

// asList narrows a decoded JSON value to an array, failing the test when it
// is not one.
func asList(t *testing.T, value any, what string) []any {
	t.Helper()

	list, ok := value.([]any)
	if !ok {
		t.Fatalf("the %s is %T, want an array", what, value)
	}

	return list
}

// TestPlatformTenantStoreQueuesTheProvisionJobAndAnswersTheOperation proves
// the store endpoint's happy path: the 202 carries the queued operation in
// the TenantOperationResource's shape and the prepared tenant, the operation
// row is queued in the platform database with its steps pending, and
// ProvisionTenantJob is pushed onto the long-job connection.
func TestPlatformTenantStoreQueuesTheProvisionJobAndAnswersTheOperation(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)
	queues := queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	user, token := platformUser(ctx, t, client, keys, true)

	res := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug": "newco",
		"name": "New Co",
	})
	res.AssertStatus(http.StatusAccepted)

	body := res.JSON[map[string]any]()
	if body["success"] != true {
		t.Errorf("the envelope success is %v, want true", body["success"])
	}
	if body["message"] != "Tenant creation queued" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenant creation queued")
	}

	data := asMap(t, body["data"], "envelope data")

	operation := asMap(t, data["operation"], "the operation")
	if operation["id"] == nil || operation["id"] == "" {
		t.Error("the operation carries no id")
	}
	if operation["kind"] != "create" {
		t.Errorf("the operation kind is %v, want create", operation["kind"])
	}
	if operation["status"] != "queued" {
		t.Errorf("the operation status is %v, want queued", operation["status"])
	}
	if operation["tenant"] != "newco" {
		t.Errorf("the operation tenant is %v, want newco", operation["tenant"])
	}
	if operation["requested_by"] != float64(user.ID) {
		t.Errorf("the operation requested_by is %v, want %d", operation["requested_by"], user.ID)
	}
	if operation["error"] != nil {
		t.Errorf("the queued operation carries an error: %v", operation["error"])
	}
	if operation["started_at"] != nil || operation["finished_at"] != nil {
		t.Errorf("the queued operation carries run timestamps: %v / %v", operation["started_at"], operation["finished_at"])
	}
	if operation["created_at"] == nil {
		t.Error("the operation carries no created_at")
	}

	// Every provisioning step is listed, pending, in the PHP order.
	steps := asList(t, operation["steps"], "the operation steps")
	if len(steps) != len(tenancy.Steps) {
		t.Fatalf("the operation carries %d steps, want %d", len(steps), len(tenancy.Steps))
	}
	for i, step := range steps {
		object := asMap(t, step, "the step")
		if object["name"] != tenancy.Steps[i] {
			t.Errorf("the step %d is %v, want %v", i, object["name"], tenancy.Steps[i])
		}
		if object["status"] != "pending" {
			t.Errorf("the step %v is %v, want pending", object["name"], object["status"])
		}
	}

	// The prepared tenant rides along, in the provisioning state.
	tenant := asMap(t, data["tenant"], "the tenant")
	if tenant["slug"] != "newco" {
		t.Errorf("the tenant slug is %v, want newco", tenant["slug"])
	}
	if tenant["status"] != "provisioning" {
		t.Errorf("the tenant status is %v, want provisioning", tenant["status"])
	}
	assertNoSecrets(t, tenant)

	// The job is pushed onto the long-job queue with the operation id and
	// the default user count. The connection is not asserted: the queue's
	// testing mode routes every dispatch to the default connection, so the
	// recorded connection is the test default rather than long_job; the
	// long_job routing itself is proved by the job's registered connection
	// in jobs_test.go.
	opID, _ := operation["id"].(string)
	queues.AssertPushed(func(job queuetest.Job[tenancy.ProvisionTenantJob]) bool {
		return job.Job.OperationID == opID &&
			job.Job.Users == 5 &&
			job.Queue == tenancy.LongJobQueue
	})

	// The operation row is queued in the platform database and carries the
	// user count in its input.
	stored, err := model.Query[tenancy.TenantOperation]().
		WhereEq("id", opID).
		First(ctx)
	if err != nil {
		t.Fatalf("reloading the operation: %v", err)
	}
	if stored.Status != tenancy.StatusQueued {
		t.Errorf("the stored operation status is %q, want queued", stored.Status)
	}
	if stored.Input == nil || stored.Input.V["users"] != float64(5) {
		t.Errorf("the stored operation input is %+v, want users 5", stored.Input)
	}
	if stored.RequestedBy == nil || *stored.RequestedBy != user.ID {
		t.Errorf("the stored operation requested_by is %v, want %d", stored.RequestedBy, user.ID)
	}
}

// TestPlatformTenantStoreRefusesInvalidInput proves the store endpoint's
// validation: the PHP CreatePlatformTenantRequest's rules answer the 422 the
// exception handler renders, with the error under the offending field.
func TestPlatformTenantStoreRefusesInvalidInput(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	for _, tc := range []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"a missing slug", map[string]any{"name": "New Co"}, "slug"},
		{"an invalid slug", map[string]any{"slug": "New Co"}, "slug"},
		{"a reserved slug", map[string]any{"slug": "www"}, "slug"},
		{"an invalid theme", map[string]any{"slug": "newco", "theme": "bad theme!"}, "theme"},
		{"an invalid accent", map[string]any{"slug": "newco", "accent": "red"}, "accent"},
		{"an out-of-range user count", map[string]any{"slug": "newco", "users": 99}, "users"},
		// The PHP rules put required_with on derived_from (required_with:
		// purpose,reference) and on purpose and reference (required_with:
		// derived_from), so a lone purpose errors under derived_from and a
		// lone derivation errors under purpose.
		{"a purpose without a derivation", map[string]any{"slug": "newco", "purpose": "academy"}, "derived_from"},
		{"a derivation without a purpose", map[string]any{"slug": "newco", "derived_from": "policy", "reference": "ref-1"}, "purpose"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, tc.body)
			res.AssertStatus(http.StatusUnprocessableEntity)

			body := res.JSON[map[string]any]()
			errors := asMap(t, body["errors"], "the validation errors")
			if _, present := errors[tc.field]; !present {
				t.Errorf("the validation errors carry no %q key: %v", tc.field, errors)
			}
		})
	}
}

// TestPlatformTenantStoreConflictsProveTheRefusals proves the store
// endpoint's two 409s: the raw operation_in_progress body when the tenant
// has an operation in flight, and the sendError body when an active tenant
// already carries the slug.
func TestPlatformTenantStoreConflictsProveTheRefusals(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "newco", "newco.localhost", nil, nil)
	operation, err := tenancy.StartOperation(ctx, tenancy.KindCreate, "newco", tenancy.Steps, nil, nil)
	if err != nil {
		t.Fatalf("starting the operation: %v", err)
	}

	_, token := platformUser(ctx, t, client, keys, true)

	// The queued operation refuses the request with the raw conflict body.
	res := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug": "newco",
	})
	res.AssertStatus(http.StatusConflict)

	body := res.JSON[map[string]any]()
	if body["success"] != false {
		t.Errorf("the conflict success is %v, want false", body["success"])
	}
	if body["message"] != "This tenant already has an operation in progress." {
		t.Errorf("the conflict message is %v", body["message"])
	}
	if body["code"] != "operation_in_progress" {
		t.Errorf("the conflict code is %v, want operation_in_progress", body["code"])
	}
	conflictOperation := asMap(t, asMap(t, body["data"], "the conflict data")["operation"], "the conflict operation")
	if conflictOperation["id"] != operation.ID {
		t.Errorf("the conflict operation is %v, want %s", conflictOperation["id"], operation.ID)
	}

	// An active tenant with the slug already exists: the sendError 409
	// without a code key.
	createPlatformTenant(ctx, t, client, "alpha", "alpha.localhost", nil, nil)
	exists := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug": "alpha",
	})
	exists.AssertStatus(http.StatusConflict)

	existsBody := exists.JSON[map[string]any]()
	if existsBody["success"] != false {
		t.Errorf("the exists success is %v, want false", existsBody["success"])
	}
	if existsBody["message"] != "Tenant 'alpha' already exists." {
		t.Errorf("the exists message is %v", existsBody["message"])
	}
	if _, present := existsBody["code"]; present {
		t.Errorf("the exists body carries a code key: %v", existsBody["code"])
	}
}

// TestPlatformTenantStoreResumesAfterAFailedOperation proves the resume
// path: a failed operation no longer blocks the tenant, so asking again
// creates a fresh queued operation while the failed row stays as the record.
func TestPlatformTenantStoreResumesAfterAFailedOperation(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)
	queues := queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	// The first request queues the creation.
	first := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug": "newco",
	})
	first.AssertStatus(http.StatusAccepted)
	firstID := first.JSON[map[string]any]()["data"].(map[string]any)["operation"].(map[string]any)["id"].(string)

	// The operation fails, the way a crashed provision leaves it.
	failed, err := model.Query[tenancy.TenantOperation]().WhereEq("id", firstID).First(ctx)
	if err != nil {
		t.Fatalf("reloading the operation: %v", err)
	}
	if err := failed.MarkFailed(ctx, "boom"); err != nil {
		t.Fatalf("marking the operation failed: %v", err)
	}

	// The second request is no longer refused: a failed operation is not
	// active, and the prepared tenant resumes at its first unfinished step.
	second := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug": "newco",
	})
	second.AssertStatus(http.StatusAccepted)
	secondBody := second.JSON[map[string]any]()
	secondOperation := secondBody["data"].(map[string]any)["operation"].(map[string]any)
	if secondOperation["status"] != "queued" {
		t.Errorf("the new operation status is %v, want queued", secondOperation["status"])
	}
	if secondOperation["id"] == firstID {
		t.Error("the new request reused the failed operation")
	}

	// Both operations are rows of the platform database: the failed one
	// stays as the record.
	count, err := model.Query[tenancy.TenantOperation]().
		WhereEq("tenant_slug", "newco").
		Count(ctx)
	if err != nil {
		t.Fatalf("counting the operations: %v", err)
	}
	if count != 2 {
		t.Errorf("the tenant carries %d operations, want 2", count)
	}

	// The second job is pushed.
	secondID, _ := secondOperation["id"].(string)
	queues.AssertPushed(func(job queuetest.Job[tenancy.ProvisionTenantJob]) bool {
		return job.Job.OperationID == secondID
	})
}

// TestPlatformTenantEnvPatchesTheInheritableOverrides proves the env
// endpoint: the allow-listed overrides apply and drop, the overrides are
// encrypted at rest, the allow-list refuses unknown keys, a request that
// sends neither field is refused, and an unknown slug answers the 404.
func TestPlatformTenantEnvPatchesTheInheritableOverrides(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "newco", "newco.localhost", nil, nil)
	_, token := platformUser(ctx, t, client, keys, true)

	// The set applies an allow-listed override.
	set := platformDo(t, client, http.MethodPatch, "/api/platform/tenants/newco/env", platformHost, token, map[string]any{
		"set": map[string]string{"AI_MODEL_DEFAULT": "gpt-4o"},
	})
	set.AssertOK()

	body := set.JSON[map[string]any]()
	if body["success"] != true {
		t.Errorf("the envelope success is %v, want true", body["success"])
	}
	if body["message"] != "Tenant settings updated" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenant settings updated")
	}
	tenant := asMap(t, body["data"], "the tenant")
	envKeys := asList(t, tenant["env_override_keys"], "the env_override_keys")
	if len(envKeys) != 1 || envKeys[0] != "AI_MODEL_DEFAULT" {
		t.Errorf("the env_override_keys are %v, want [AI_MODEL_DEFAULT]", envKeys)
	}

	// The override is encrypted at rest: the raw column carries no
	// plaintext.
	var row struct {
		EnvOverrides *string `db:"env_overrides"`
	}
	if err := db.Table("tenants").WhereEq("slug", "newco").FirstInto(ctx, &row); err != nil {
		t.Fatalf("reading the raw tenant row: %v", err)
	}
	if row.EnvOverrides == nil {
		t.Fatal("the tenant row carries no env_overrides")
	}
	if strings.Contains(*row.EnvOverrides, "gpt-4o") {
		t.Error("the override is stored in plaintext")
	}

	// The unset drops it again.
	unset := platformDo(t, client, http.MethodPatch, "/api/platform/tenants/newco/env", platformHost, token, map[string]any{
		"unset": []string{"AI_MODEL_DEFAULT"},
	})
	unset.AssertOK()

	unsetKeys := asList(t, unset.JSON[map[string]any]()["data"].(map[string]any)["env_override_keys"], "the env_override_keys")
	if len(unsetKeys) != 0 {
		t.Errorf("the env_override_keys after the unset are %v, want empty", unsetKeys)
	}

	// A key outside the allow-list is refused, in set and in unset.
	unknownSet := platformDo(t, client, http.MethodPatch, "/api/platform/tenants/newco/env", platformHost, token, map[string]any{
		"set": map[string]string{"NOPE": "x"},
	})
	unknownSet.AssertStatus(http.StatusUnprocessableEntity)
	unknownSetErrors := asMap(t, unknownSet.JSON[map[string]any]()["errors"], "the validation errors")
	if _, present := unknownSetErrors["set"]; !present {
		t.Errorf("the unknown set key answers no error under set: %v", unknownSetErrors)
	}

	unknownUnset := platformDo(t, client, http.MethodPatch, "/api/platform/tenants/newco/env", platformHost, token, map[string]any{
		"unset": []string{"NOPE"},
	})
	unknownUnset.AssertStatus(http.StatusUnprocessableEntity)
	unknownUnsetErrors := asMap(t, unknownUnset.JSON[map[string]any]()["errors"], "the validation errors")
	if _, present := unknownUnsetErrors["unset"]; !present {
		t.Errorf("the unknown unset key answers no error under unset: %v", unknownUnsetErrors)
	}

	// A request that sends neither field is refused with the PHP message.
	empty := platformDo(t, client, http.MethodPatch, "/api/platform/tenants/newco/env", platformHost, token, map[string]any{})
	empty.AssertStatus(http.StatusUnprocessableEntity)
	emptyErrors := asMap(t, empty.JSON[map[string]any]()["errors"], "the validation errors")
	setErrors := asList(t, emptyErrors["set"], "the set errors")
	if len(setErrors) == 0 || setErrors[0] != "Send `set` (KEY: value) or `unset` (a list of keys)." {
		t.Errorf("the empty request's set errors are %v", setErrors)
	}

	// An unknown slug answers the 404 the PHP find() throws.
	missing := platformDo(t, client, http.MethodPatch, "/api/platform/tenants/ghost/env", platformHost, token, map[string]any{
		"set": map[string]string{"AI_MODEL_DEFAULT": "gpt-4o"},
	})
	missing.AssertStatus(http.StatusNotFound)
	missing.AssertExactJSON(map[string]any{
		"success": false,
		"message": "Tenant not found.",
	})
}

// TestPlatformTenantDestroyQueuesTheDeleteJobAndAnswersTheOperation proves
// the destroy endpoint: the wrong confirm is refused with the PHP message,
// the right confirm answers the 202 with the queued delete operation and
// pushes DeleteTenantJob onto the long-job connection, an operation in
// flight conflicts, and an unknown slug answers the 404.
func TestPlatformTenantDestroyQueuesTheDeleteJobAndAnswersTheOperation(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)
	queues := queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "doomed", "doomed.localhost", nil, nil)
	_, token := platformUser(ctx, t, client, keys, true)

	// The wrong confirm is refused with the PHP message.
	wrong := platformDo(t, client, http.MethodDelete, "/api/platform/tenants/doomed", platformHost, token, map[string]any{
		"confirm": "other",
	})
	wrong.AssertStatus(http.StatusUnprocessableEntity)
	wrongErrors := asMap(t, wrong.JSON[map[string]any]()["errors"], "the validation errors")
	confirmErrors := asList(t, wrongErrors["confirm"], "the confirm errors")
	if len(confirmErrors) == 0 || confirmErrors[0] != "Send the tenant slug in `confirm` to delete it. This removes its database, files and settings for good." {
		t.Errorf("the wrong confirm's errors are %v", confirmErrors)
	}

	// The right confirm queues the deletion.
	res := platformDo(t, client, http.MethodDelete, "/api/platform/tenants/doomed", platformHost, token, map[string]any{
		"confirm": "doomed",
	})
	res.AssertStatus(http.StatusAccepted)

	body := res.JSON[map[string]any]()
	if body["success"] != true {
		t.Errorf("the envelope success is %v, want true", body["success"])
	}
	if body["message"] != "Tenant deletion queued" {
		t.Errorf("the envelope message is %v, want %q", body["message"], "Tenant deletion queued")
	}

	operation := asMap(t, asMap(t, body["data"], "the envelope data")["operation"], "the operation")
	if operation["kind"] != "delete" {
		t.Errorf("the operation kind is %v, want delete", operation["kind"])
	}
	if operation["status"] != "queued" {
		t.Errorf("the operation status is %v, want queued", operation["status"])
	}
	if operation["tenant"] != "doomed" {
		t.Errorf("the operation tenant is %v, want doomed", operation["tenant"])
	}

	// The deletion steps are the PHP TenantLifecycle::DELETE_STEPS.
	steps := asList(t, operation["steps"], "the operation steps")
	if len(steps) != len(tenancy.DeleteSteps) {
		t.Fatalf("the operation carries %d steps, want %d", len(steps), len(tenancy.DeleteSteps))
	}
	for i, step := range steps {
		object := asMap(t, step, "the step")
		if object["name"] != tenancy.DeleteSteps[i] || object["status"] != "pending" {
			t.Errorf("the step %d is %v, want %s pending", i, object, tenancy.DeleteSteps[i])
		}
	}

	// The connection is not asserted for the reason given in the store
	// test: the queue's testing mode routes every dispatch to the default
	// connection.
	opID, _ := operation["id"].(string)
	queues.AssertPushed(func(job queuetest.Job[tenancy.DeleteTenantJob]) bool {
		return job.Job.OperationID == opID && job.Queue == tenancy.LongJobQueue
	})

	// An operation in flight refuses the deletion with the conflict body.
	if _, err := tenancy.StartOperation(ctx, tenancy.KindDelete, "doomed", tenancy.DeleteSteps, nil, nil); err != nil {
		t.Fatalf("starting the operation: %v", err)
	}
	conflict := platformDo(t, client, http.MethodDelete, "/api/platform/tenants/doomed", platformHost, token, map[string]any{
		"confirm": "doomed",
	})
	conflict.AssertStatus(http.StatusConflict)

	conflictBody := conflict.JSON[map[string]any]()
	if conflictBody["code"] != "operation_in_progress" {
		t.Errorf("the conflict code is %v, want operation_in_progress", conflictBody["code"])
	}

	// An unknown slug answers the 404 the PHP find() throws.
	missing := platformDo(t, client, http.MethodDelete, "/api/platform/tenants/ghost", platformHost, token, map[string]any{
		"confirm": "ghost",
	})
	missing.AssertStatus(http.StatusNotFound)
	missing.AssertExactJSON(map[string]any{
		"success": false,
		"message": "Tenant not found.",
	})
}

// TestPlatformTenantDestroyRefusesATenantWithDerivedChildren proves the
// destroy endpoint's has_derived_tenants conflict: the raw 409 body the PHP
// builds by hand, carrying the slugs of the tenants created from it.
func TestPlatformTenantDestroyRefusesATenantWithDerivedChildren(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "policy", "policy.localhost", nil, nil)
	if _, err := tenancy.RegisterDerivation(ctx, "deptacademy", "policy", "academy", "ref-1", nil, nil); err != nil {
		t.Fatalf("registering the derivation: %v", err)
	}

	_, token := platformUser(ctx, t, client, keys, true)

	res := platformDo(t, client, http.MethodDelete, "/api/platform/tenants/policy", platformHost, token, map[string]any{
		"confirm": "policy",
	})
	res.AssertStatus(http.StatusConflict)

	body := res.JSON[map[string]any]()
	if body["success"] != false {
		t.Errorf("the conflict success is %v, want false", body["success"])
	}
	if body["message"] != "Tenant 'policy' has tenants created from it; delete them first." {
		t.Errorf("the conflict message is %v", body["message"])
	}
	if body["code"] != "has_derived_tenants" {
		t.Errorf("the conflict code is %v, want has_derived_tenants", body["code"])
	}

	derived := asList(t, asMap(t, body["data"], "the conflict data")["derived"], "the derived slugs")
	if len(derived) != 1 || derived[0] != "deptacademy" {
		t.Errorf("the derived slugs are %v, want [deptacademy]", derived)
	}
}

// TestPlatformTenantWriteJobRunRecordsTheStepsOnTheOperation proves the
// write side's job: the operation the store endpoint queued, run through
// client.Attempt, records every provisioning step on the operation and ends
// it succeeded.
func TestPlatformTenantWriteJobRunRecordsTheStepsOnTheOperation(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newFakeClient(t, fakePackage{
		database:   &fakeDatabase{},
		buckets:    &fakeBucket{},
		domains:    &fakeDomain{base: t.TempDir()},
		identities: &fakeIdentities{keys: map[string][]string{}},
		commerce:   &fakeCommerce{on: true, channels: map[string]fakeChannel{}},
		commands: map[string]tenancy.TenantCommand{
			"ulams:lti:rotate-keys":  func(ctx context.Context, args []string) error { return nil },
			"ulams:tenant:seed-demo": func(ctx context.Context, args []string) error { return nil },
		},
	}, laraveltest.Env(map[string]string{
		"TENANCY_PLATFORM_API": "true",
	}))
	installPlatformKeys(t, client, keys)

	// Install the queue fake so the store's dispatch is recorded rather than
	// run inline. Run inline, the job would open the tenant's pool against
	// the generated database (ulams_newco) before the test points the tenant
	// at the migrated test database, and the pools service would keep that
	// stale connection.
	queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 120*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	res := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug": "newco",
	})
	res.AssertStatus(http.StatusAccepted)

	body := res.JSON[map[string]any]()
	opID := asMap(t, asMap(t, body["data"], "the envelope data")["operation"], "the operation")["id"].(string)

	// Point the tenant's database at the migrated test database, the way
	// createProvisionTenant does, so the provisioner's migrate, passport
	// and permissions steps run against a database that exists.
	dbName, dbUser, dbPassword := tenantDBConfig(t, ctx)
	tenant, err := model.Query[tenancy.Tenant]().WhereEq("slug", "newco").First(ctx)
	if err != nil {
		t.Fatalf("reloading the tenant: %v", err)
	}
	if err := model.Update(ctx, &tenant, db.Values{
		"db_name":     dbName,
		"db_user":     dbUser,
		"db_password": dbPassword.Value,
	}); err != nil {
		t.Fatalf("pointing the tenant at the test database: %v", err)
	}

	// The job runs the provisioning and records every step.
	client.Attempt(tenancy.ProvisionTenantJob{OperationID: opID, Users: 5}).AssertSucceeded()

	found := reloadOperation(t, ctx, opID)
	if found.Status != tenancy.StatusSucceeded {
		message := ""
		if found.Error != nil {
			message = *found.Error
		}
		t.Fatalf("the operation status is %q, want %q (error: %s)", found.Status, tenancy.StatusSucceeded, message)
	}

	steps := found.Steps.V
	if len(steps) != len(tenancy.Steps) {
		t.Fatalf("the operation carries %d steps, want %d", len(steps), len(tenancy.Steps))
	}
	for _, step := range steps {
		if step.Status != "succeeded" {
			t.Errorf("the step %q is %q, want succeeded", step.Name, step.Status)
		}
		if step.StartedAt == nil || step.FinishedAt == nil {
			t.Errorf("the step %q is missing its timestamps: %+v", step.Name, step)
		}
	}

	// The tenant ends active.
	tenantFound, err := model.Query[tenancy.Tenant]().WhereEq("slug", "newco").First(ctx)
	if err != nil {
		t.Fatalf("reloading the tenant: %v", err)
	}
	if tenantFound.Status != tenancy.StatusActive {
		t.Errorf("the tenant status is %q, want active", tenantFound.Status)
	}
}

// TestPlatformWriteApiAnswers404OnATenantHost proves the platform analogue
// of the two-tenant isolation test for the write endpoints: the same
// platform requests on a tenant host answer the EnsurePlatformApi 404
// before authentication, so a tenant never sees the platform API.
func TestPlatformWriteApiAnswers404OnATenantHost(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "acme", "acme.localhost", nil, nil)
	_, token := platformUser(ctx, t, client, keys, true)

	requests := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/api/platform/tenants", map[string]any{"slug": "acme2"}},
		{http.MethodPatch, "/api/platform/tenants/acme/env", map[string]any{"set": map[string]string{"AI_MODEL_DEFAULT": "x"}}},
		{http.MethodDelete, "/api/platform/tenants/acme", map[string]any{"confirm": "acme"}},
	}

	for _, request := range requests {
		// On the tenant host the request answers the 404 even with a valid
		// platform token: EnsurePlatformApi runs before passport.Auth.
		platformDo(t, client, request.method, request.path, "acme.localhost", token, request.body).
			AssertStatus(http.StatusNotFound).
			AssertExactJSON(map[string]any{
				"success": false,
				"message": "Not found.",
			})
	}
}