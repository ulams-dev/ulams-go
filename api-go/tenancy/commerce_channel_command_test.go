package tenancy_test

// The Go port of tests/Feature/CommerceChannelTest.php. The commerce channel
// is made at provisioning and by the ulams:tenant:commerce-channel command;
// the tests drive both through client.Command with the commerce fake of the
// provisioner tests. The PHP test's env-file bookkeeping (the domains mock's
// $envFiles) becomes the recordingDomain's recorded env writes.

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/tenancy"
)

// lastEnv answers the env values of the last write for host, the PHP test's
// $envFiles[host] (the domains mock overwrites on every add).
func lastEnv(t *testing.T, fakes *createFakes, host string) map[string]string {
	t.Helper()

	var last map[string]string
	for _, add := range fakes.domains.adds {
		if add.host == host {
			last = add.values
		}
	}
	if last == nil {
		t.Fatalf("the domain registry recorded no env write for %s", host)
	}

	return last
}

// TestChannelIsMadeAfterThePermissionsAndReachesTheTenantEnv ports the PHP
// testTheChannelIsMadeAfterThePermissionsAndItsCodeAndSecretReachTheTenantEnv:
// the commerce step follows the permissions step, and the channel code and the
// webhook secret reach the tenant's env file and the commerce provider.
func TestChannelIsMadeAfterThePermissionsAndReachesTheTenantEnv(t *testing.T) {
	client, fakes := newCreateClient(t)
	fakes.commerce.on = true
	ctx := boundedContext(t, client.Context())

	// The commerce step follows the permissions step, the PHP STEPS check.
	idx := slices.Index(tenancy.Steps, tenancy.StepPermissions)
	if idx < 0 || idx+2 >= len(tenancy.Steps) ||
		tenancy.Steps[idx+1] != tenancy.StepCommerceChannel ||
		tenancy.Steps[idx+2] != tenancy.StepLtiKeys {
		t.Errorf("the steps order is %v, want permissions, commerce_channel, lti_keys", tenancy.Steps)
	}

	client.Command("ulams:tenant:create acme --users=0").AssertSuccessful()

	tenant := createTenantRow(t, ctx, "acme")
	if tenant.CommerceChannel == nil || *tenant.CommerceChannel != "acme" {
		t.Errorf("the commerce channel is %v, want acme", tenant.CommerceChannel)
	}
	if !tenant.HasCompleted(tenancy.StepCommerceChannel) {
		t.Error("the commerce step is not recorded")
	}
	if tenant.CommerceWebhookSecret == nil || !strings.HasPrefix(tenant.CommerceWebhookSecret.Value, "whsec_") {
		t.Fatalf("the webhook secret is %v, want a whsec_ secret", tenant.CommerceWebhookSecret)
	}
	if len(tenant.CommerceWebhookSecret.Value) < 70 {
		t.Errorf("the webhook secret is %d characters, want at least 70", len(tenant.CommerceWebhookSecret.Value))
	}

	// The channel code and the secret reach the tenant's env file.
	env := lastEnv(t, fakes, "acme.localhost")
	if env["COMMERCE_CHANNEL"] != "acme" {
		t.Errorf("the env COMMERCE_CHANNEL is %q, want acme", env["COMMERCE_CHANNEL"])
	}
	if env["COMMERCE_WEBHOOK_SECRET"] != tenant.CommerceWebhookSecret.Value {
		t.Errorf("the env COMMERCE_WEBHOOK_SECRET is %q, want the tenant's secret", env["COMMERCE_WEBHOOK_SECRET"])
	}

	// The commerce provider was asked for the channel with the tenant's URL
	// and secret.
	channel, ok := fakes.commerce.channels["acme"]
	if !ok {
		t.Fatal("the commerce provider recorded no channel")
	}
	if channel.url != "http://acme.localhost/api/commerce/webhooks/sylius" {
		t.Errorf("the webhook url is %q, want http://acme.localhost/api/commerce/webhooks/sylius", channel.url)
	}
	if channel.secret != tenant.CommerceWebhookSecret.Value {
		t.Errorf("the webhook secret is %q, want the tenant's secret", channel.secret)
	}
}

// TestEveryTenantGetsItsOwnSecret ports the PHP testEveryTenantGetsItsOwnSecret.
func TestEveryTenantGetsItsOwnSecret(t *testing.T) {
	client, fakes := newCreateClient(t)
	fakes.commerce.on = true
	ctx := boundedContext(t, client.Context())

	client.Command("ulams:tenant:create acme --users=0").AssertSuccessful()
	client.Command("ulams:tenant:create beta --users=0").AssertSuccessful()

	acme := createTenantRow(t, ctx, "acme")
	beta := createTenantRow(t, ctx, "beta")
	if acme.CommerceWebhookSecret == nil || beta.CommerceWebhookSecret == nil {
		t.Fatal("a tenant has no commerce webhook secret")
	}
	if acme.CommerceWebhookSecret.Value == beta.CommerceWebhookSecret.Value {
		t.Error("the two tenants share a webhook secret")
	}
	if env := lastEnv(t, fakes, "beta.localhost"); env["COMMERCE_CHANNEL"] != "beta" {
		t.Errorf("the beta env COMMERCE_CHANNEL is %q, want beta", env["COMMERCE_CHANNEL"])
	}
	if lastEnv(t, fakes, "acme.localhost")["COMMERCE_WEBHOOK_SECRET"] == lastEnv(t, fakes, "beta.localhost")["COMMERCE_WEBHOOK_SECRET"] {
		t.Error("the two tenants share the webhook secret in their env files")
	}
}

// TestWithoutAProviderTheStepIsSkippedAndNotRecordedSoItCanRunLater ports the
// PHP testWithoutAProviderTheStepIsSkippedAndNotRecordedSoItCanRunLater: with
// the provider off the step is skipped and not recorded, the command answers
// "nothing to do", and once commerce is switched on the command gives the
// existing tenant its channel.
func TestWithoutAProviderTheStepIsSkippedAndNotRecordedSoItCanRunLater(t *testing.T) {
	client, fakes := newCreateClient(t)
	ctx := boundedContext(t, client.Context())

	// The commerce fake starts off, the PHP null provisioner.
	client.Command("ulams:tenant:create acme --users=0").AssertSuccessful()

	tenant := createTenantRow(t, ctx, "acme")
	if tenant.CommerceChannel != nil {
		t.Errorf("the commerce channel is %v, want none", *tenant.CommerceChannel)
	}
	if tenant.HasCompleted(tenancy.StepCommerceChannel) {
		t.Error("the commerce step was recorded, want it skipped without recording")
	}
	if _, ok := lastEnv(t, fakes, "acme.localhost")["COMMERCE_CHANNEL"]; ok {
		t.Error("the env file carries COMMERCE_CHANNEL, want it left out")
	}

	// The command without a provider answers "nothing to do".
	result := client.Command("ulams:tenant:commerce-channel").AssertSuccessful()
	if !strings.Contains(result.Stdout, "nothing to do") {
		t.Errorf("the command output is %q, want the nothing-to-do line", result.Stdout)
	}
	if len(fakes.commerce.channels) != 0 {
		t.Errorf("the commerce provider recorded %d channels, want none", len(fakes.commerce.channels))
	}

	// Commerce is switched on later: the command gives the tenant its channel.
	fakes.commerce.on = true
	client.Command("ulams:tenant:commerce-channel").AssertSuccessful()

	tenant = createTenantRow(t, ctx, "acme")
	if tenant.CommerceChannel == nil || *tenant.CommerceChannel != "acme" {
		t.Errorf("the commerce channel is %v, want acme", tenant.CommerceChannel)
	}
	if !tenant.HasCompleted(tenancy.StepCommerceChannel) {
		t.Error("the commerce step is not recorded")
	}
	if env := lastEnv(t, fakes, "acme.localhost"); env["COMMERCE_CHANNEL"] != "acme" {
		t.Errorf("the env COMMERCE_CHANNEL is %q, want acme", env["COMMERCE_CHANNEL"])
	}
}

// TestRunningItAgainKeepsTheSecretAndAsksTheProviderToRepairTheChannel ports
// the PHP testRunningItAgainKeepsTheSecretAndAsksTheProviderToRepairTheChannel.
func TestRunningItAgainKeepsTheSecretAndAsksTheProviderToRepairTheChannel(t *testing.T) {
	client, fakes := newCreateClient(t)
	fakes.commerce.on = true
	ctx := boundedContext(t, client.Context())

	client.Command("ulams:tenant:create acme --users=0").AssertSuccessful()

	tenant := createTenantRow(t, ctx, "acme")
	if tenant.CommerceWebhookSecret == nil {
		t.Fatal("the tenant has no commerce webhook secret")
	}
	secret := tenant.CommerceWebhookSecret.Value

	client.Command("ulams:tenant:commerce-channel acme").AssertSuccessful()

	tenant = createTenantRow(t, ctx, "acme")
	if tenant.CommerceWebhookSecret == nil || tenant.CommerceWebhookSecret.Value != secret {
		t.Errorf("the secret changed to %v, want it kept", tenant.CommerceWebhookSecret)
	}
	if fakes.commerce.channels["acme"].calls != 2 {
		t.Errorf("the provider was called %d times, want 2", fakes.commerce.channels["acme"].calls)
	}
	if env := lastEnv(t, fakes, "acme.localhost"); env["COMMERCE_WEBHOOK_SECRET"] != secret {
		t.Errorf("the env COMMERCE_WEBHOOK_SECRET is %q, want the kept secret", env["COMMERCE_WEBHOOK_SECRET"])
	}
}

// TestAnUnknownTenantIsAnError ports the PHP testAnUnknownTenantIsAnError.
func TestAnUnknownTenantIsAnError(t *testing.T) {
	client, fakes := newCreateClient(t)
	fakes.commerce.on = true

	client.Command("ulams:tenant:commerce-channel nope").AssertFailed()
}

// TestAProviderFailureMarksTheTenantFailedAndTheNextRunResumesAtTheChannel
// ports the PHP
// testAProviderFailureMarksTheTenantFailedAndTheNextRunResumesAtTheChannel.
func TestAProviderFailureMarksTheTenantFailedAndTheNextRunResumesAtTheChannel(t *testing.T) {
	client, fakes := newCreateClient(t)
	fakes.commerce.on = true
	fakes.commerce.fail = "Sylius is down"
	ctx := boundedContext(t, client.Context())

	client.Command("ulams:tenant:create acme --users=0").AssertFailed()

	tenant := createTenantRow(t, ctx, "acme")
	if tenant.Status != tenancy.StatusFailed {
		t.Errorf("the tenant status is %q, want failed", tenant.Status)
	}
	if tenant.LastError == nil || !strings.Contains(*tenant.LastError, "[commerce_channel] Sylius is down") {
		t.Errorf("the last error is %v, want it to name the commerce step", tenant.LastError)
	}
	if !tenant.HasCompleted(tenancy.StepPermissions) {
		t.Error("the permissions step is not recorded")
	}
	if tenant.HasCompleted(tenancy.StepCommerceChannel) {
		t.Error("the commerce step was recorded, want it failed")
	}
	if tenant.HasCompleted(tenancy.StepLtiKeys) {
		t.Error("the lti_keys step was recorded, want it not reached")
	}

	// The provider recovers: the next run resumes at the channel.
	fakes.commerce.fail = ""
	client.Command("ulams:tenant:create acme --users=0").AssertSuccessful()

	tenant = createTenantRow(t, ctx, "acme")
	if tenant.Status != tenancy.StatusActive {
		t.Errorf("the tenant status is %q, want active", tenant.Status)
	}
	if tenant.CommerceChannel == nil || *tenant.CommerceChannel != "acme" {
		t.Errorf("the commerce channel is %v, want acme", tenant.CommerceChannel)
	}
	if !tenant.HasCompleted(tenancy.StepLtiKeys) {
		t.Error("the lti_keys step is not recorded after the resume")
	}
}

// TestDeletingATenantTakesItsChannelOffSaleEvenWhenTheProviderIsDown ports the
// PHP testDeletingATenantTakesItsChannelOffSaleEvenWhenTheProviderIsDown.
func TestDeletingATenantTakesItsChannelOffSaleEvenWhenTheProviderIsDown(t *testing.T) {
	client, fakes := newCreateClient(t, deadRedisEnv())
	fakes.commerce.on = true
	ctx := boundedContext(t, client.Context())

	client.Command("ulams:tenant:create acme --users=0").AssertSuccessful()
	clearRedisPrefix(t, ctx, "acme")
	client.Command("ulams:tenant:delete acme --force").AssertSuccessful()
	if !slices.Contains(fakes.commerce.disabled, "acme") {
		t.Errorf("the commerce channel was not disabled: %v", fakes.commerce.disabled)
	}

	client.Command("ulams:tenant:create beta --users=0").AssertSuccessful()
	clearRedisPrefix(t, ctx, "beta")
	fakes.commerce.disableFails = true
	client.Command("ulams:tenant:delete beta --force").AssertSuccessful()

	// The tenant is gone even though the provider was down.
	assertTenantGone(t, ctx, "beta")
}

// TestASecretIsNeverPartOfAnArrayOrJsonOfATenant ports the PHP
// testASecretIsNeverPartOfAnArrayOrJsonOfATenant.
func TestASecretIsNeverPartOfAnArrayOrJsonOfATenant(t *testing.T) {
	client, fakes := newCreateClient(t)
	fakes.commerce.on = true
	ctx := boundedContext(t, client.Context())

	client.Command("ulams:tenant:create acme --users=0").AssertSuccessful()

	tenant := createTenantRow(t, ctx, "acme")
	if tenant.CommerceWebhookSecret == nil {
		t.Fatal("the tenant has no commerce webhook secret")
	}

	encoded, err := json.Marshal(tenant)
	if err != nil {
		t.Fatalf("encoding the tenant: %v", err)
	}
	if strings.Contains(string(encoded), "commerce_webhook_secret") {
		t.Error("the encoded tenant carries the commerce_webhook_secret key")
	}
	if strings.Contains(string(encoded), tenant.CommerceWebhookSecret.Value) {
		t.Error("the encoded tenant carries the secret value")
	}

	// The secret is encrypted at rest: the raw column is not the plain value.
	rows, err := db.Select[string](ctx, "select commerce_webhook_secret from tenants where slug = ?", "acme")
	if err != nil {
		t.Fatalf("reading the raw column: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("the raw column has %d rows, want 1", len(rows))
	}
	if rows[0] == tenant.CommerceWebhookSecret.Value {
		t.Error("the commerce_webhook_secret column holds the plain value, want ciphertext")
	}
}

// TestTheUpgradeStepIsRegisteredOnThePlatformAndRunsEveryTime ports the PHP
// testTheUpgradeStepIsRegisteredOnThePlatformAndRunsEveryTime.
func TestTheUpgradeStepIsRegisteredOnThePlatformAndRunsEveryTime(t *testing.T) {
	tenancy.RegisterDefaultUpgradeSteps()

	var found bool
	for _, step := range tenancy.All() {
		if step.Name != "commerce_channel" {
			continue
		}
		found = true
		if step.Scope != tenancy.ScopePlatform {
			t.Errorf("the commerce_channel step scope is %q, want platform", step.Scope)
		}
		if step.Once {
			t.Error("the commerce_channel step runs once, want every time")
		}
	}
	if !found {
		t.Error("the commerce_channel upgrade step is not registered")
	}
}