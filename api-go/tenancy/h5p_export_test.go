package tenancy_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/tenancy"
	"app/tests"
)

// The tests below port the PHP unit tests
// (api/packages/tenancy/tests/Unit/H5PServiceConfigExporterTest.php) against
// temp directories: the exporter is built from explicit paths, the way the
// PHP test builds it from a temp env directory, a temp storage directory and
// a temp export directory.

// h5pExportFixture is the temp directory layout of the PHP test's setUp: an
// API directory holding the platform `.env` and the tenant `.env.<host>`, a
// storage directory holding the Passport key pairs, and an export directory.
type h5pExportFixture struct {
	root    string
	envDir  string
	storage string
	export  string
}

func setupH5PExport(t *testing.T) h5pExportFixture {
	t.Helper()

	root := t.TempDir()
	fx := h5pExportFixture{
		root:    root,
		envDir:  filepath.Join(root, "api"),
		storage: filepath.Join(root, "api", "storage"),
		export:  filepath.Join(root, "h5p-config"),
	}

	if err := os.MkdirAll(filepath.Join(fx.storage, "acme_localhost"), 0o777); err != nil {
		t.Fatalf("creating the tenant storage directory: %v", err)
	}

	writeH5PFile(t, filepath.Join(fx.envDir, ".env"), strings.Join([]string{
		"APP_KEY=base64:platformsecret",
		"APP_URL=http://api.localhost",
		"DB_HOST=postgres",
		"DB_DATABASE=default",
		`DB_PASSWORD="pa ss$word"`,
		"AWS_BUCKET=ulams",
		"MAIL_PASSWORD=mailsecret",
	}, "\n")+"\n")

	writeH5PFile(t, filepath.Join(fx.envDir, ".env.acme.localhost"), strings.Join([]string{
		"APP_KEY=base64:acmesecret",
		"APP_URL=http://acme.localhost",
		"TENANT_SLUG=acme",
		"FRONTEND_URL=http://acme.app.localhost",
		"DB_DATABASE=ulams_acme",
		"DB_USERNAME=ulams_acme",
		"DB_PASSWORD=acme-db",
		"AWS_BUCKET=ulams-acme",
		"H5P_INTERNAL_TOKEN=acme-internal",
		"STRIPE_SECRET=sk_live_x",
	}, "\n")+"\n")

	writeH5PFile(t, filepath.Join(fx.storage, "oauth-public.key"), "PLATFORM PUBLIC")
	writeH5PFile(t, filepath.Join(fx.storage, "oauth-private.key"), "PLATFORM PRIVATE")
	writeH5PFile(t, filepath.Join(fx.storage, "acme_localhost", "oauth-public.key"), "ACME PUBLIC")
	writeH5PFile(t, filepath.Join(fx.storage, "acme_localhost", "oauth-private.key"), "ACME PRIVATE")

	return fx
}

func writeH5PFile(t *testing.T, path, contents string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

func readH5PFile(t *testing.T, path string) string {
	t.Helper()

	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}

	return string(contents)
}

// TestH5PExportWritesOnlyWhatTheServiceReads ports
// H5PServiceConfigExporterTest::testExportsOnlyWhatTheH5PServiceReads: the
// platform and the tenant exports keep the service's keys and drop every
// other secret, the public keys are copied and the private ones are not, and
// no temp file is left behind.
func TestH5PExportWritesOnlyWhatTheServiceReads(t *testing.T) {
	fx := setupH5PExport(t)
	exporter := tenancy.NewH5PServiceConfigExporter(fx.envDir, fx.storage, fx.export)

	if err := exporter.ExportPlatform(context.Background()); err != nil {
		t.Fatalf("exporting the platform: %v", err)
	}
	if err := exporter.ExportTenant(context.Background(), "acme.localhost", filepath.Join(fx.storage, "acme_localhost")); err != nil {
		t.Fatalf("exporting the tenant: %v", err)
	}

	platform := readH5PFile(t, filepath.Join(fx.export, ".env"))
	tenant := readH5PFile(t, filepath.Join(fx.export, ".env.acme.localhost"))

	if !strings.Contains(platform, "DB_DATABASE=default") {
		t.Errorf("the platform export drops DB_DATABASE:\n%s", platform)
	}
	if !strings.Contains(platform, `DB_PASSWORD="pa ss\$word"`) {
		t.Errorf("the platform export does not quote the password the way the PHP does:\n%s", platform)
	}
	if strings.Contains(platform, "APP_KEY") {
		t.Errorf("the platform export keeps APP_KEY:\n%s", platform)
	}
	if strings.Contains(platform, "mailsecret") {
		t.Errorf("the platform export keeps the mail secret:\n%s", platform)
	}

	// The tenant filter keeps exactly the eight keys the file carries of the
	// seventeen the service reads.
	want := map[string]string{
		"APP_URL":            "http://acme.localhost",
		"FRONTEND_URL":       "http://acme.app.localhost",
		"TENANT_SLUG":        "acme",
		"DB_DATABASE":        "ulams_acme",
		"DB_USERNAME":        "ulams_acme",
		"DB_PASSWORD":        "acme-db",
		"AWS_BUCKET":         "ulams-acme",
		"H5P_INTERNAL_TOKEN": "acme-internal",
	}
	if filtered := tenancy.H5PEnvFilter(tenant); !maps.Equal(filtered, want) {
		t.Errorf("the tenant filter kept %v, want %v", filtered, want)
	}

	if strings.Contains(tenant, "acmesecret") {
		t.Errorf("the tenant export keeps the tenant APP_KEY:\n%s", tenant)
	}
	if strings.Contains(tenant, "sk_live_x") {
		t.Errorf("the tenant export keeps STRIPE_SECRET:\n%s", tenant)
	}

	if got := readH5PFile(t, filepath.Join(fx.export, "keys", "oauth-public.key")); got != "PLATFORM PUBLIC" {
		t.Errorf("the platform public key is %q, want %q", got, "PLATFORM PUBLIC")
	}
	if got := readH5PFile(t, filepath.Join(fx.export, "keys", "acme_localhost", "oauth-public.key")); got != "ACME PUBLIC" {
		t.Errorf("the tenant public key is %q, want %q", got, "ACME PUBLIC")
	}
	for _, path := range []string{
		filepath.Join(fx.export, "keys", "oauth-private.key"),
		filepath.Join(fx.export, "keys", "acme_localhost", "oauth-private.key"),
	} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s exists, want the private key not exported", path)
		}
	}

	entries, err := os.ReadDir(fx.export)
	if err != nil {
		t.Fatalf("reading the export directory: %v", err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Errorf("the export left the temp file %s behind", entry.Name())
		}
	}
}

// TestH5PExportRemoveDeletesTheTenantFiles ports
// H5PServiceConfigExporterTest::testRemoveDeletesTheTenantFiles.
func TestH5PExportRemoveDeletesTheTenantFiles(t *testing.T) {
	fx := setupH5PExport(t)
	exporter := tenancy.NewH5PServiceConfigExporter(fx.envDir, fx.storage, fx.export)

	if err := exporter.ExportTenant(context.Background(), "acme.localhost", filepath.Join(fx.storage, "acme_localhost")); err != nil {
		t.Fatalf("exporting the tenant: %v", err)
	}
	if err := exporter.Remove(context.Background(), "acme.localhost"); err != nil {
		t.Fatalf("removing the tenant: %v", err)
	}

	if _, err := os.Stat(filepath.Join(fx.export, ".env.acme.localhost")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the tenant env file still exists after remove")
	}
	if _, err := os.Stat(filepath.Join(fx.export, "keys", "acme_localhost")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the tenant key directory still exists after remove")
	}
}

// TestH5PExportRootHandsTheFilesToTheStorageOwner ports
// H5PServiceConfigExporterTest::testRootHandsTheFilesToTheStorageOwnerSoTheServiceCanReadThem:
// as root, the exported files and their directories up to the export root
// belong to the owner of the platform storage directory.
func TestH5PExportRootHandsTheFilesToTheStorageOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("Needs root to chown.")
	}

	fx := setupH5PExport(t)
	if err := os.Chown(fx.storage, 4321, 8765); err != nil {
		t.Fatalf("chowning the storage directory: %v", err)
	}

	exporter := tenancy.NewH5PServiceConfigExporter(fx.envDir, fx.storage, fx.export)
	if err := exporter.ExportTenant(context.Background(), "acme.localhost", filepath.Join(fx.storage, "acme_localhost")); err != nil {
		t.Fatalf("exporting the tenant: %v", err)
	}

	for _, path := range []string{
		fx.export,
		filepath.Join(fx.export, "keys"),
		filepath.Join(fx.export, "keys", "acme_localhost"),
		filepath.Join(fx.export, "keys", "acme_localhost", "oauth-public.key"),
		filepath.Join(fx.export, ".env.acme.localhost"),
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("statting %s: %v", path, err)
		}

		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatalf("%s carries no stat", path)
		}
		if stat.Uid != 4321 || stat.Gid != 8765 {
			t.Errorf("%s is owned by %d:%d, want 4321:8765", path, stat.Uid, stat.Gid)
		}
	}
}

// TestH5PExportDisabledWithoutADirectory ports
// H5PServiceConfigExporterTest::testDisabledWithoutADirectory: without an
// export directory every method is a no-op.
func TestH5PExportDisabledWithoutADirectory(t *testing.T) {
	fx := setupH5PExport(t)
	exporter := tenancy.NewH5PServiceConfigExporter(fx.envDir, fx.storage, "")

	if exporter.Enabled() {
		t.Error("the exporter is enabled without an export directory")
	}
	if err := exporter.ExportPlatform(context.Background()); err != nil {
		t.Errorf("exporting the platform: %v", err)
	}
	if err := exporter.ExportTenant(context.Background(), "acme.localhost", filepath.Join(fx.storage, "acme_localhost")); err != nil {
		t.Errorf("exporting the tenant: %v", err)
	}
	if _, err := os.Stat(fx.export); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the export directory exists, want it absent")
	}
}

// TestH5PExportRejectsHostsThatEscapeTheDirectory ports
// H5PServiceConfigExporterTest::testRejectsHostsThatEscapeTheDirectory.
func TestH5PExportRejectsHostsThatEscapeTheDirectory(t *testing.T) {
	fx := setupH5PExport(t)
	exporter := tenancy.NewH5PServiceConfigExporter(fx.envDir, fx.storage, fx.export)

	if err := exporter.ExportTenant(context.Background(), "../../etc", fx.storage); err == nil {
		t.Error("exporting the host ../../etc succeeded, want an error")
	}
}

// TestH5PEnvFilterKeepsTheServiceKeysAndDropsTheRest checks the hand-written
// dotenv parser against all seventeen service keys: every key the file
// carries survives the filter with its value, and every key the service does
// not read is dropped.
func TestH5PEnvFilterKeepsTheServiceKeysAndDropsTheRest(t *testing.T) {
	var builder strings.Builder
	want := make(map[string]string, len(tenancy.H5PKeys))
	for i, key := range tenancy.H5PKeys {
		value := fmt.Sprintf("value-%d", i)
		builder.WriteString(key + "=" + value + "\n")
		want[key] = value
	}

	// Keys the service does not read, and the parser's edge cases: an export
	// prefix, a comment, a blank line and a quoted value.
	builder.WriteString("export APP_KEY=base64:secret\n")
	builder.WriteString("# a comment\n\n")
	builder.WriteString("MAIL_PASSWORD='mail secret'\n")
	builder.WriteString("STRIPE_SECRET=sk_live_x\n")

	filtered := tenancy.H5PEnvFilter(builder.String())

	if !maps.Equal(filtered, want) {
		t.Errorf("the filter kept %v, want the %d service keys and nothing else", filtered, len(tenancy.H5PKeys))
	}
}

// TestH5PExportAtomicWriteLeavesNoTempFileOnFailure checks the atomic write:
// when the rename onto the target fails, the temp file is removed and the
// error surfaces.
func TestH5PExportAtomicWriteLeavesNoTempFileOnFailure(t *testing.T) {
	fx := setupH5PExport(t)

	// The target path holds a directory, so the rename onto it fails.
	if err := os.MkdirAll(filepath.Join(fx.export, ".env"), 0o750); err != nil {
		t.Fatalf("creating the blocking directory: %v", err)
	}

	exporter := tenancy.NewH5PServiceConfigExporter(fx.envDir, fx.storage, fx.export)
	if err := exporter.ExportPlatform(context.Background()); err == nil {
		t.Fatal("exporting onto a directory succeeded, want an error")
	}

	entries, err := os.ReadDir(fx.export)
	if err != nil {
		t.Fatalf("reading the export directory: %v", err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Errorf("the failed write left the temp file %s behind", entry.Name())
		}
	}
}

// TestH5PExportCommandExportsThePlatformAndProvisionedTenants ports
// H5PServiceConfigExporterTest::testCommandExportsThePlatformAndProvisionedTenants:
// the command exports the platform and every tenant whose env step is done.
func TestH5PExportCommandExportsThePlatformAndProvisionedTenants(t *testing.T) {
	fx := setupH5PExport(t)

	client := tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		// The application's registration runs after the packages and
		// replaces the tenancy package's exporter service, the PHP test's
		// $app->instance(H5PServiceConfigExporter::class, ...) override.
		options.Register = func(app *laravel.Registrar) error {
			app.Services(tenancy.NewH5PServiceConfigExporter(fx.envDir, fx.storage, fx.export))

			return nil
		}
	}))

	ctx := client.Context()

	// A provisioned tenant: the env step is done, so the command exports it.
	steps := db.JSON[map[string]string]{V: map[string]string{"env": "2026-12-23T00:00:00Z"}}
	tenant := tenancy.Tenant{
		Slug:        "acme",
		Name:        "Acme",
		APIHost:     "acme.localhost",
		FrontHost:   "acme.app.localhost",
		AdminHost:   "acme.admin.localhost",
		DBName:      "ulams_acme",
		DBUser:      "ulams_acme",
		DBPassword:  &crypt.Encrypted[string]{Value: "db-secret"},
		AppKey:      &crypt.Encrypted[string]{Value: "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="},
		Bucket:      "ulams-acme",
		RedisPrefix: "ulams_acme_",
		Status:      tenancy.StatusActive,
		Steps:       &steps,
	}
	if err := model.Create(ctx, &tenant); err != nil {
		t.Fatalf("creating the tenant: %v", err)
	}

	// The tenant's storage directory holds the Passport public key the
	// export copies; the domain registry answers this path for the host.
	storagePath := config.From(ctx).App.StoragePath("app", "tenants", "acme")
	if err := os.MkdirAll(storagePath, 0o755); err != nil {
		t.Fatalf("creating the tenant storage directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(storagePath) })
	writeH5PFile(t, filepath.Join(storagePath, "oauth-public.key"), "ACME PUBLIC")

	client.Command("ulams:h5p:export-config").AssertSuccessful()

	for _, path := range []string{
		filepath.Join(fx.export, ".env"),
		filepath.Join(fx.export, "keys", "oauth-public.key"),
		filepath.Join(fx.export, ".env.acme.localhost"),
		filepath.Join(fx.export, "keys", "acme_localhost", "oauth-public.key"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s was not exported: %v", path, err)
		}
	}

	if got := readH5PFile(t, filepath.Join(fx.export, "keys", "acme_localhost", "oauth-public.key")); got != "ACME PUBLIC" {
		t.Errorf("the tenant public key is %q, want %q", got, "ACME PUBLIC")
	}
}