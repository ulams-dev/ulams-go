package tenancy_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"app/tenancy"
	"app/tests"
)

// The tests in this file port the PHP package's
// tests/Unit/TenantModelTest.php and cover the registry models the task
// added: the tenant step recording and the storage credentials, the tenant
// operations state machine, the templates, the derivations and the upgrade
// steps.

// tenantSecrets is the raw secrets row of the tenants table, read without
// the model's decryption.
type tenantSecrets struct {
	DBPassword         string `db:"db_password"`
	AppKey             string `db:"app_key"`
	PassportPrivateKey string `db:"passport_private_key"`
}

// TestSecretsAreEncryptedAtRest ports TenantModelTest::testSecretsAreEncryptedAtRest:
// the secret columns hold ciphertext, the ciphertext decrypts back to the
// plain value, and the application key column holds ciphertext rather than
// the plain "base64:"-prefixed key.
func TestSecretsAreEncryptedAtRest(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	tenant := tenancy.Tenant{
		Slug:               "crypt",
		Name:               "crypt",
		APIHost:            "crypt.localhost",
		FrontHost:          "crypt.localhost",
		AdminHost:          "crypt.localhost",
		DBName:             "ulams_crypt",
		DBUser:             "ulams_crypt",
		DBPassword:         &crypt.Encrypted[string]{Value: "plain-db-password"},
		AppKey:             &crypt.Encrypted[string]{Value: "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="},
		PassportPrivateKey: &crypt.Encrypted[string]{Value: "PRIVATE KEY"},
		Bucket:             "ulams-crypt",
		RedisPrefix:        "ulams_crypt_",
		Status:             tenancy.StatusActive,
	}
	if err := model.Create(ctx, &tenant); err != nil {
		t.Fatalf("creating the tenant: %v", err)
	}

	var row tenantSecrets
	rows, err := db.Select[tenantSecrets](ctx, "select db_password, app_key, passport_private_key from tenants where id = ?", tenant.ID)
	if err != nil {
		t.Fatalf("reading the raw tenant row: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("the raw tenant row query answered %d rows, want 1", len(rows))
	}
	row = rows[0]

	if row.DBPassword == "plain-db-password" {
		t.Error("the db_password column holds the plain value, want ciphertext")
	}
	if decrypted, err := crypt.DecryptString(ctx, row.DBPassword); err != nil || decrypted != "plain-db-password" {
		t.Errorf("the db_password ciphertext decrypted to %q (%v), want %q", decrypted, err, "plain-db-password")
	}
	if strings.Contains(row.AppKey, "base64:") {
		t.Error("the app_key column holds the plain key, want ciphertext")
	}
	if row.PassportPrivateKey == "PRIVATE KEY" {
		t.Error("the passport_private_key column holds the plain value, want ciphertext")
	}

	fresh, err := model.Find[tenancy.Tenant](ctx, tenant.ID)
	if err != nil {
		t.Fatalf("reloading the tenant: %v", err)
	}
	if fresh.DBPassword == nil || fresh.DBPassword.Value != "plain-db-password" {
		t.Errorf("the reloaded tenant holds %v, want the decrypted db password", fresh.DBPassword)
	}
	if fresh.PassportPrivateKey == nil || fresh.PassportPrivateKey.Value != "PRIVATE KEY" {
		t.Errorf("the reloaded tenant holds %v, want the decrypted passport private key", fresh.PassportPrivateKey)
	}
}

// TestSecretsAreHiddenFromSerialisation ports
// TenantModelTest::testSecretsAreHiddenFromSerialisation: the secret columns
// never appear in the model's JSON, the way the PHP $hidden does.
func TestSecretsAreHiddenFromSerialisation(t *testing.T) {
	tenant := tenancy.Tenant{
		Slug:               "hidden",
		Name:               "hidden",
		APIHost:            "hidden.localhost",
		FrontHost:          "hidden.localhost",
		AdminHost:          "hidden.localhost",
		DBName:             "ulams_hidden",
		DBUser:             "ulams_hidden",
		DBPassword:         &crypt.Encrypted[string]{Value: "plain-db-password"},
		AppKey:             &crypt.Encrypted[string]{Value: "app-key"},
		PassportPrivateKey: &crypt.Encrypted[string]{Value: "PRIVATE KEY"},
		PassportPublicKey:  &crypt.Encrypted[string]{Value: "PUBLIC KEY"},
		Bucket:             "ulams-hidden",
		RedisPrefix:        "ulams_hidden_",
		Status:             tenancy.StatusActive,
	}

	encoded, err := json.Marshal(tenant)
	if err != nil {
		t.Fatalf("encoding the tenant: %v", err)
	}

	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("decoding the encoded tenant: %v", err)
	}

	for _, secret := range []string{"db_password", "app_key", "passport_private_key", "passport_public_key"} {
		if _, ok := fields[secret]; ok {
			t.Errorf("the encoded tenant carries the %s key, want it hidden", secret)
		}
	}
	if fields["api_host"] != "hidden.localhost" {
		t.Errorf("the encoded tenant's api_host is %v, want %q", fields["api_host"], "hidden.localhost")
	}
}

// TestStepsAreRecorded ports TenantModelTest::testStepsAreRecorded:
// MarkCompleted writes an ISO-8601 timestamp into the steps column and
// saves, HasCompleted answers from the reloaded row, and Forget removes the
// step keys in memory without saving.
func TestStepsAreRecorded(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	tenant := createTenant(t, client, "steps", "steps.localhost", tenancy.StatusActive)

	if err := tenant.MarkCompleted(ctx, "database"); err != nil {
		t.Fatalf("marking the database step completed: %v", err)
	}

	fresh, err := model.Find[tenancy.Tenant](ctx, tenant.ID)
	if err != nil {
		t.Fatalf("reloading the tenant: %v", err)
	}
	if !fresh.HasCompleted("database") {
		t.Error("the reloaded tenant does not report the database step completed")
	}
	if fresh.HasCompleted("bucket") {
		t.Error("the reloaded tenant reports the bucket step completed")
	}
	if stamp := fresh.Steps.V["database"]; stamp == "" {
		t.Error("the database step carries no timestamp")
	} else if _, err := time.Parse(time.RFC3339, stamp); err != nil {
		t.Errorf("the database step timestamp %q is not ISO-8601: %v", stamp, err)
	}

	tenant.Forget("database")
	if tenant.HasCompleted("database") {
		t.Error("the tenant still reports the database step after forgetting it")
	}
}

// TestTenantStorageCredentials covers the PHP Tenant::storageCredentials:
// the tenant's own key pair becomes StorageCredentials, and a tenant without
// a key pair reports none.
func TestTenantStorageCredentials(t *testing.T) {
	client := tests.New(t)

	tenant := createTenant(t, client, "creds", "creds.localhost", tenancy.StatusActive)

	if credentials := tenant.StorageCredentials(); credentials != nil {
		t.Errorf("a tenant without a key pair reports %v, want none", credentials)
	}

	tenant.StorageKey = &crypt.Encrypted[string]{Value: "key-id"}
	tenant.StorageSecret = &crypt.Encrypted[string]{Value: "key-secret"}

	credentials := tenant.StorageCredentials()
	if credentials == nil {
		t.Fatal("the tenant reports no storage credentials")
	}
	if credentials.AccessKey != "key-id" {
		t.Errorf("the access key is %q, want %q", credentials.AccessKey, "key-id")
	}
	if credentials.Secret() != "key-secret" {
		t.Errorf("the secret is %q, want %q", credentials.Secret(), "key-secret")
	}
}

// TestStorageCredentialsRedactTheSecret covers the PHP
// StorageCredentials' __toString, __debugInfo, jsonSerialize and
// __serialize: every serialisation path shows the access key only.
func TestStorageCredentialsRedactTheSecret(t *testing.T) {
	credentials := tenancy.NewStorageCredentials("AKIAexample", "top-secret")

	if credentials.AccessKey != "AKIAexample" {
		t.Errorf("the access key is %q, want %q", credentials.AccessKey, "AKIAexample")
	}
	if credentials.Secret() != "top-secret" {
		t.Errorf("Secret() answers %q, want %q", credentials.Secret(), "top-secret")
	}

	if got := credentials.String(); got != "storage credentials for AKIAexample" {
		t.Errorf("String() answers %q", got)
	}
	if got := fmt.Sprintf("%v", credentials); strings.Contains(got, "top-secret") {
		t.Errorf("%%v reveals the secret: %q", got)
	}
	if got := fmt.Sprintf("%#v", credentials); strings.Contains(got, "top-secret") {
		t.Errorf("%%#v reveals the secret: %q", got)
	}

	encoded, err := json.Marshal(credentials)
	if err != nil {
		t.Fatalf("encoding the credentials: %v", err)
	}
	if want := `{"accessKey":"AKIAexample","secretKey":"[redacted]"}`; string(encoded) != want {
		t.Errorf("the encoded credentials are %s, want %s", encoded, want)
	}
}

// reloadOperation reads an operation back from the database.
func reloadOperation(t *testing.T, ctx context.Context, id string) tenancy.TenantOperation {
	t.Helper()

	found, err := model.Find[tenancy.TenantOperation](ctx, id)
	if err != nil {
		t.Fatalf("reloading the operation: %v", err)
	}

	return found
}

// TestOperationStartsQueuedWithPendingStepsAndAUlid covers the PHP
// TenantOperation::start: the row carries a 26-character ULID id, the queued
// status, every named step pending, and it round-trips through the database.
func TestOperationStartsQueuedWithPendingStepsAndAUlid(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	requestedBy := int64(7)
	operation, err := tenancy.StartOperation(ctx, tenancy.KindCreate, "acme", []string{"database", "bucket"}, &requestedBy, map[string]any{"users": 2})
	if err != nil {
		t.Fatalf("starting the operation: %v", err)
	}

	if len(operation.ID) != 26 {
		t.Errorf("the operation id %q is not 26 characters", operation.ID)
	}
	for _, r := range operation.ID {
		if !strings.ContainsRune("0123456789abcdefghjkmnpqrstvwxyz", r) {
			t.Errorf("the operation id %q is not a lowercase ULID", operation.ID)
			break
		}
	}

	if operation.Status != tenancy.StatusQueued {
		t.Errorf("the operation status is %q, want %q", operation.Status, tenancy.StatusQueued)
	}
	if !operation.IsActive() {
		t.Error("a queued operation is not active")
	}
	if operation.RequestedBy == nil || *operation.RequestedBy != 7 {
		t.Errorf("the operation's requested_by is %v, want 7", operation.RequestedBy)
	}

	found := reloadOperation(t, ctx, operation.ID)
	if found.Kind != tenancy.KindCreate || found.TenantSlug != "acme" {
		t.Errorf("the reloaded operation is %q for %q, want %q for %q", found.Kind, found.TenantSlug, tenancy.KindCreate, "acme")
	}
	steps := found.Steps.V
	if len(steps) != 2 {
		t.Fatalf("the reloaded operation carries %d steps, want 2", len(steps))
	}
	for _, step := range steps {
		if step.Status != "pending" || step.StartedAt != nil || step.FinishedAt != nil || step.Error != nil {
			t.Errorf("the reloaded step %+v is not a fresh pending step", step)
		}
	}
	if found.Input == nil || found.Input.V["users"] == nil {
		t.Errorf("the reloaded operation lost its input: %+v", found.Input)
	}
}

// TestOperationRecordStepStateMachine covers the PHP TenantOperation::
// recordStep: "running" opens a step and closes the previous running one,
// "done" closes it, "skipped" marks it, and an unknown step name is
// appended as a pending step first.
func TestOperationRecordStepStateMachine(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	operation, err := tenancy.StartOperation(ctx, tenancy.KindCreate, "acme", []string{"database", "bucket"}, nil, nil)
	if err != nil {
		t.Fatalf("starting the operation: %v", err)
	}

	// "running" opens the database step.
	if err := operation.RecordStep(ctx, "database", "running"); err != nil {
		t.Fatalf("recording the running step: %v", err)
	}
	found := reloadOperation(t, ctx, operation.ID)
	if found.Steps.V[0].Status != "running" || found.Steps.V[0].StartedAt == nil {
		t.Errorf("the database step is %+v, want running with a startedAt", found.Steps.V[0])
	}

	// "done" closes it.
	if err := operation.RecordStep(ctx, "database", "done"); err != nil {
		t.Fatalf("recording the done step: %v", err)
	}
	found = reloadOperation(t, ctx, operation.ID)
	if found.Steps.V[0].Status != "succeeded" || found.Steps.V[0].FinishedAt == nil {
		t.Errorf("the database step is %+v, want succeeded with a finishedAt", found.Steps.V[0])
	}

	// "running" on the bucket step opens it...
	if err := operation.RecordStep(ctx, "bucket", "running"); err != nil {
		t.Fatalf("recording the running step: %v", err)
	}
	// ...and "running" on a third step closes the bucket step.
	if err := operation.RecordStep(ctx, "extra", "running"); err != nil {
		t.Fatalf("recording the running step: %v", err)
	}
	found = reloadOperation(t, ctx, operation.ID)
	if len(found.Steps.V) != 3 {
		t.Fatalf("the operation carries %d steps, want 3", len(found.Steps.V))
	}
	if found.Steps.V[1].Status != "succeeded" || found.Steps.V[1].FinishedAt == nil {
		t.Errorf("the bucket step is %+v, want the closed previous running step", found.Steps.V[1])
	}
	if found.Steps.V[2].Name != "extra" || found.Steps.V[2].Status != "running" {
		t.Errorf("the appended step is %+v, want the running extra step", found.Steps.V[2])
	}

	// "skipped" marks a step that was already finished.
	if err := operation.RecordStep(ctx, "bucket", "skipped"); err != nil {
		t.Fatalf("recording the skipped step: %v", err)
	}
	found = reloadOperation(t, ctx, operation.ID)
	if found.Steps.V[1].Status != "skipped" || found.Steps.V[1].FinishedAt == nil {
		t.Errorf("the bucket step is %+v, want skipped with a finishedAt", found.Steps.V[1])
	}
}

// TestOperationMarkSucceeded covers the PHP TenantOperation::markSucceeded:
// running steps become succeeded with a finishedAt stamp, pending steps
// become skipped, the error is cleared, finished_at is stamped and the
// operation is no longer active.
func TestOperationMarkSucceeded(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	operation, err := tenancy.StartOperation(ctx, tenancy.KindCreate, "acme", []string{"database", "bucket", "views"}, nil, nil)
	if err != nil {
		t.Fatalf("starting the operation: %v", err)
	}
	if err := operation.RecordStep(ctx, "database", "running"); err != nil {
		t.Fatalf("recording the running step: %v", err)
	}
	if err := operation.RecordStep(ctx, "database", "done"); err != nil {
		t.Fatalf("recording the done step: %v", err)
	}
	if err := operation.RecordStep(ctx, "bucket", "running"); err != nil {
		t.Fatalf("recording the running step: %v", err)
	}

	if err := operation.MarkSucceeded(ctx); err != nil {
		t.Fatalf("marking the operation succeeded: %v", err)
	}

	found := reloadOperation(t, ctx, operation.ID)
	if found.Status != tenancy.StatusSucceeded {
		t.Errorf("the operation status is %q, want %q", found.Status, tenancy.StatusSucceeded)
	}
	if found.IsActive() {
		t.Error("a succeeded operation is still active")
	}
	if found.FinishedAt == nil {
		t.Error("the succeeded operation carries no finished_at")
	}
	if found.Error != nil {
		t.Errorf("the succeeded operation carries the error %q, want none", *found.Error)
	}

	steps := found.Steps.V
	if steps[0].Status != "succeeded" || steps[0].FinishedAt == nil {
		t.Errorf("the database step is %+v, want succeeded", steps[0])
	}
	if steps[1].Status != "succeeded" || steps[1].FinishedAt == nil {
		t.Errorf("the running bucket step is %+v, want succeeded with a finishedAt", steps[1])
	}
	if steps[2].Status != "skipped" {
		t.Errorf("the pending views step is %+v, want skipped", steps[2])
	}
}

// TestOperationMarkFailedTruncatesTheErrors covers the PHP
// TenantOperation::markFailed: running steps become failed with the message
// truncated to 1000 characters, the operation's own error carries the
// message truncated to 2000 characters, and finished_at is stamped.
func TestOperationMarkFailedTruncatesTheErrors(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	long := strings.Repeat("x", 2500)
	operation, err := tenancy.StartOperation(ctx, tenancy.KindCreate, "acme", []string{"database", "bucket"}, nil, nil)
	if err != nil {
		t.Fatalf("starting the operation: %v", err)
	}
	if err := operation.RecordStep(ctx, "database", "running"); err != nil {
		t.Fatalf("recording the running step: %v", err)
	}

	if err := operation.MarkFailed(ctx, long); err != nil {
		t.Fatalf("marking the operation failed: %v", err)
	}

	found := reloadOperation(t, ctx, operation.ID)
	if found.Status != tenancy.StatusFailed {
		t.Errorf("the operation status is %q, want %q", found.Status, tenancy.StatusFailed)
	}
	if found.IsActive() {
		t.Error("a failed operation is still active")
	}
	if found.FinishedAt == nil {
		t.Error("the failed operation carries no finished_at")
	}
	if found.Error == nil || len([]rune(*found.Error)) != 2000 {
		t.Errorf("the operation error is %d characters, want 2000", len([]rune(*found.Error)))
	}

	steps := found.Steps.V
	if steps[0].Status != "failed" || steps[0].FinishedAt == nil {
		t.Errorf("the running step is %+v, want failed with a finishedAt", steps[0])
	}
	if steps[0].Error == nil || len([]rune(*steps[0].Error)) != 1000 {
		t.Errorf("the step error is %d characters, want 1000", len([]rune(*steps[0].Error)))
	}
	if steps[1].Status != "pending" {
		t.Errorf("the untouched step is %+v, want pending", steps[1])
	}
}

// TestTemplateRoundTripsItsEncryptedAndNullableColumns covers the PHP
// TenantTemplate model: the env_overrides column is encrypted at rest and
// decrypts on load, and the nullable columns stay NULL.
func TestTemplateRoundTripsItsEncryptedAndNullableColumns(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	theme := "dark"
	accent := "#ff0000"
	template := tenancy.TenantTemplate{
		Slug:         "school",
		Name:         "School template",
		Theme:        &theme,
		Accent:       &accent,
		Demo:         true,
		Users:        3,
		EnvOverrides: &crypt.Encrypted[map[string]string]{Value: map[string]string{"APP_NAME": "School"}},
	}
	if err := model.Create(ctx, &template); err != nil {
		t.Fatalf("creating the template: %v", err)
	}

	// The underscore of APP_NAME cannot appear in base64 ciphertext, so its
	// absence proves the column holds ciphertext rather than plain JSON.
	raw, err := db.SelectOne[string](ctx, "select env_overrides from tenant_templates where id = ?", template.ID)
	if err != nil {
		t.Fatalf("reading the raw template row: %v", err)
	}
	if strings.Contains(raw, "APP_NAME") {
		t.Error("the env_overrides column holds the plain value, want ciphertext")
	}

	found, err := model.Find[tenancy.TenantTemplate](ctx, template.ID)
	if err != nil {
		t.Fatalf("reloading the template: %v", err)
	}
	if found.Slug != "school" || found.Name != "School template" || !found.Demo || found.Users != 3 {
		t.Errorf("the reloaded template is %+v", found)
	}
	if found.Theme == nil || *found.Theme != "dark" || found.Accent == nil || *found.Accent != "#ff0000" {
		t.Errorf("the reloaded template lost its theme or accent: %+v", found)
	}
	if found.EnvOverrides == nil || found.EnvOverrides.Value["APP_NAME"] != "School" {
		t.Errorf("the reloaded template's env_overrides are %v", found.EnvOverrides)
	}

	bare := tenancy.TenantTemplate{Slug: "bare", Name: "Bare template"}
	if err := model.Create(ctx, &bare); err != nil {
		t.Fatalf("creating the bare template: %v", err)
	}
	foundBare, err := model.Find[tenancy.TenantTemplate](ctx, bare.ID)
	if err != nil {
		t.Fatalf("reloading the bare template: %v", err)
	}
	if foundBare.Theme != nil || foundBare.Accent != nil || foundBare.EnvOverrides != nil {
		t.Errorf("the bare template carries values for its nullable columns: %+v", foundBare)
	}
	if foundBare.Demo || foundBare.Users != 0 {
		t.Errorf("the bare template carries %+v, want the zero demo and users", foundBare)
	}
}

// TestDerivationRoundTripsItsColumns covers the PHP TenantDerivation model:
// the nullable columns stay NULL, the status column defaults to active, and
// the manual deleted_at column round-trips.
func TestDerivationRoundTripsItsColumns(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	derivation := tenancy.TenantDerivation{
		TenantSlug:  "dept-academy",
		ParentSlug:  "policy",
		Purpose:     "academy",
		Reference:   "ref-1",
		RequestedBy: strPtr("admin"),
		Status:      tenancy.DerivationActive,
	}
	if err := model.Create(ctx, &derivation); err != nil {
		t.Fatalf("creating the derivation: %v", err)
	}

	found, err := model.Find[tenancy.TenantDerivation](ctx, derivation.ID)
	if err != nil {
		t.Fatalf("reloading the derivation: %v", err)
	}
	if found.TenantSlug != "dept-academy" || found.ParentSlug != "policy" || found.Purpose != "academy" || found.Reference != "ref-1" {
		t.Errorf("the reloaded derivation is %+v", found)
	}
	if found.RequestedBy == nil || *found.RequestedBy != "admin" {
		t.Errorf("the reloaded derivation's requested_by is %v", found.RequestedBy)
	}
	if found.TemplateSlug != nil || found.DeletedAt != nil {
		t.Errorf("the derivation carries values for its nullable columns: %+v", found)
	}
	if found.Status != tenancy.DerivationActive {
		t.Errorf("the derivation status is %q, want %q", found.Status, tenancy.DerivationActive)
	}

	// The status column defaults to active when the field is left zero, the
	// way the PHP migration's default does.
	bare := tenancy.TenantDerivation{TenantSlug: "other", ParentSlug: "policy", Purpose: "academy", Reference: "ref-2"}
	if err := model.Create(ctx, &bare); err != nil {
		t.Fatalf("creating the bare derivation: %v", err)
	}
	foundBare, err := model.Find[tenancy.TenantDerivation](ctx, bare.ID)
	if err != nil {
		t.Fatalf("reloading the bare derivation: %v", err)
	}
	if foundBare.Status != tenancy.DerivationActive {
		t.Errorf("the bare derivation status is %q, want the %q default", foundBare.Status, tenancy.DerivationActive)
	}

	// The manual deleted_at column round-trips; it is not the SoftDeletes
	// trait, so the row stays queryable.
	deletedAt := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	found.DeletedAt = &deletedAt
	found.Status = tenancy.DerivationDeleted
	if err := model.Save(ctx, &found); err != nil {
		t.Fatalf("saving the deleted derivation: %v", err)
	}
	reloaded, err := model.Find[tenancy.TenantDerivation](ctx, derivation.ID)
	if err != nil {
		t.Fatalf("reloading the deleted derivation: %v", err)
	}
	if reloaded.Status != tenancy.DerivationDeleted || reloaded.DeletedAt == nil || !reloaded.DeletedAt.Equal(deletedAt) {
		t.Errorf("the deleted derivation is %+v with deleted_at %v", reloaded, reloaded.DeletedAt)
	}
}

// TestUpgradeStepHasNoUpdatedAt covers the PHP TenantUpgradeStep model's
// $timestamps = false: the table carries no created_at or updated_at column,
// ran_at defaults to the current timestamp, and the model round-trips.
func TestUpgradeStepHasNoUpdatedAt(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	has, err := schema.HasColumns(ctx, "tenant_upgrade_steps", "created_at", "updated_at")
	if err != nil {
		t.Fatalf("inspecting the tenant_upgrade_steps columns: %v", err)
	}
	if has {
		t.Error("the tenant_upgrade_steps table carries timestamps, want none")
	}

	step := tenancy.TenantUpgradeStep{Target: tenancy.Platform, Step: "recreate_views"}
	if err := model.Create(ctx, &step); err != nil {
		t.Fatalf("creating the upgrade step: %v", err)
	}
	if step.RanAt.IsZero() {
		t.Error("the created step carries no ran_at, want the database default")
	}

	found, err := model.Find[tenancy.TenantUpgradeStep](ctx, step.ID)
	if err != nil {
		t.Fatalf("reloading the upgrade step: %v", err)
	}
	if found.Target != tenancy.Platform || found.Step != "recreate_views" {
		t.Errorf("the reloaded step is %+v", found)
	}
	if found.Since != nil {
		t.Errorf("the reloaded step carries since %q, want none", *found.Since)
	}
	if found.RanAt.IsZero() {
		t.Error("the reloaded step carries no ran_at")
	}
}

// strPtr returns a pointer to s.
func strPtr(s string) *string {
	return &s
}