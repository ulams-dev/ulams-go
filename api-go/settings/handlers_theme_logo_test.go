package settings_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"

	"app/permissions"
	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the settings package's theme logo endpoint tests: the
// ThemeLogoTest PHPUnit test
// (api/packages/settings/tests/API/ThemeLogoTest.php) — the logo upload and
// delete — and the ThemeLogoTenantIsolationTest
// (api/packages/settings/tests/API/ThemeLogoTenantIsolationTest.php) — a
// token of another tenant is rejected on the logo and theme endpoints.
//
// The tenants run on the local fallback disk (the test client carries no
// AWS_* variables, so tenancy.Disk gives each tenant a directory beneath
// storage/app/tenants): the file assertions read and list that directory.
// The built local disk has no public URL, so the stored logo's url degrades
// to the empty string and the public setting's data does too — the two stay
// equal, the way the PHP test asserts. See port/packages/settings/deviations.md.

const (
	// themeLogoTestPNG is the 1x1 PNG the PHP test uploads.
	themeLogoTestPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="
	// themeLogoTestSVG is the SVG the PHP test uploads: a rect with a comment
	// the sanitiser drops.
	themeLogoTestSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 40"><!-- editor --><rect width="120" height="40" fill="#c8102e"/></svg>`
	// themeLogoTestGIF is the 1x1 GIF the PHP test refuses.
	themeLogoTestGIF = "R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"
)

// themeLogoNamePattern is the PHP controller's file name pattern.
var themeLogoNamePattern = regexp.MustCompile(`^theme/logo-[0-9a-f-]{36}\.(png|svg)$`)

// logoData is the shape ThemeLogoController::store answers in data.
type logoData struct {
	URL    string  `json:"url"`
	Name   string  `json:"name"`
	Mime   string  `json:"mime"`
	Size   int     `json:"size"`
	Width  *int    `json:"width"`
	Height *int    `json:"height"`
	Alt    *string `json:"alt"`
}

// logoEnvelope decodes the compat.OK body around a stored logo.
type logoEnvelope struct {
	Success bool     `json:"success"`
	Message string   `json:"message"`
	Data    logoData `json:"data"`
}

// errorEnvelope decodes the validation error body.
type errorEnvelope struct {
	Errors map[string][]string `json:"errors"`
}

// themeLogoPNG decodes the 1x1 PNG test fixture.
func themeLogoPNG() []byte {
	data, err := base64.StdEncoding.DecodeString(themeLogoTestPNG)
	if err != nil {
		panic(err)
	}

	return data
}

// be32 answers n as four big-endian bytes, the way PHP's pack('N', $n) does.
func be32(n uint32) []byte {
	out := make([]byte, 4)
	binary.BigEndian.PutUint32(out, n)

	return out
}

// uploadLogo posts the multipart logo upload to the theme logo endpoint on
// host, carrying token as a bearer token. The Go counterpart of the PHP
// test's upload helper (UploadedFile::fake()->createWithContent).
func uploadLogo(t *testing.T, client *laraveltest.Client, token, host, fileName string, content []byte, alt string) *webtest.Response {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("logo", fileName)
	if err != nil {
		t.Fatalf("creating the multipart file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("writing the multipart file: %v", err)
	}
	if alt != "" {
		if err := writer.WriteField("alt", alt); err != nil {
			t.Fatalf("writing the alt field: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("closing the multipart writer: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/admin/theme/logo", &body)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+token)

	return client.Do(request)
}

// withTenantDisk runs fn against tenant's disk inside the tenant's context.
func withTenantDisk(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, fn func(ctx context.Context, disk *storage.Disk)) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return err
		}
		fn(ctx, disk)

		return nil
	}); err != nil {
		t.Fatalf("the tenant disk operation: %v", err)
	}
}

// diskFileExists reports whether path is on tenant's disk.
func diskFileExists(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, path string) bool {
	t.Helper()

	var exists bool
	withTenantDisk(t, client, tenant, func(ctx context.Context, disk *storage.Disk) {
		var err error
		exists, err = disk.Exists(ctx, path)
		if err != nil {
			t.Fatalf("checking the file on the tenant disk: %v", err)
		}
	})

	return exists
}

// diskFileContents answers the contents of path on tenant's disk.
func diskFileContents(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, path string) string {
	t.Helper()

	var contents string
	withTenantDisk(t, client, tenant, func(ctx context.Context, disk *storage.Disk) {
		data, err := disk.Get(ctx, path)
		if err != nil {
			t.Fatalf("reading the file from the tenant disk: %v", err)
		}
		contents = string(data)
	})

	return contents
}

// diskFiles lists every file on tenant's disk.
func diskFiles(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) []string {
	t.Helper()

	var names []string
	withTenantDisk(t, client, tenant, func(ctx context.Context, disk *storage.Disk) {
		for name, err := range disk.AllFiles(ctx, "") {
			if err != nil {
				t.Fatalf("listing the tenant disk: %v", err)
			}
			names = append(names, name)
		}
	})

	return names
}

// diskPut writes contents to path on tenant's disk.
func diskPut(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, path string, contents []byte) {
	t.Helper()

	withTenantDisk(t, client, tenant, func(ctx context.Context, disk *storage.Disk) {
		if err := disk.Put(ctx, path, contents); err != nil {
			t.Fatalf("writing the file to the tenant disk: %v", err)
		}
	})
}

// newThemeLogoClient builds the test client. It carries no AWS_* variables,
// so tenancy.Disk gives each tenant the local fallback disk beneath
// storage/app/tenants and the file assertions read that directory.
func newThemeLogoClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t)
}

// twoTenantsWithFreshDisks provisions the two test tenants and clears both
// of their local disk directories, so the test starts with empty disks. The
// tenancytest slugs are fixed ("a" and "b"), so the directories beneath
// storage/app/tenants are shared across tests and runs, and RefreshDatabase
// rolls the databases back but not the files; without this, files an earlier
// test stored leak into a later test's file-count assertions.
func twoTenantsWithFreshDisks(t *testing.T, client *laraveltest.Client) (tenancy.Tenant, tenancy.Tenant) {
	t.Helper()

	a, b := tenancytest.TwoTenants(t, client)
	clearTenantDisk(t, client, a)
	clearTenantDisk(t, client, b)

	return a, b
}

// clearTenantDisk removes tenant's local disk directory and removes it again
// when the test finishes, so the tenant starts and ends with an empty disk.
func clearTenantDisk(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	path := config.From(client.Context()).App.StoragePath("app", "tenants", tenant.Slug)
	if err := os.RemoveAll(path); err != nil {
		t.Fatalf("clearing the %s tenant disk: %v", tenant.Slug, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(path) })
}

// themeLogoTenant sets up tenant's passport keys and personal access client
// once and returns a function that creates a user with the given permissions
// and answers a bearer token for it. Every call makes a fresh user, so the
// logo endpoint's per-user throttle never trips across the many uploads a
// test makes, and every token is signed by the one key pair, so no later
// setup invalidates an earlier token the way a second setupUser call would.
func themeLogoTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) func(name, email string, perms ...string) string {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	return func(name, email string, perms ...string) string {
		user := createUser(t, client, tenant, name, email)
		if len(perms) > 0 {
			if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
				return permissions.GivePermission(ctx, &user, perms...)
			}); err != nil {
				t.Fatalf("granting the permissions: %v", err)
			}
		}

		return issueToken(t, client, tenant, &user)
	}
}

// TestAPngIsStoredUnderARandomNameAndPublished ports
// ThemeLogoTest::testAPngIsStoredUnderARandomNameAndPublished: a PNG upload
// is stored under a random name, published as the theme.logo setting, and
// the public settings list carries its url and alt text.
func TestAPngIsStoredUnderARandomNameAndPublished(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	response := uploadLogo(t, client, token, tenancytest.HostA, "My Logo (final).png", themeLogoPNG(), "Acme Coffee")
	response.AssertOK()

	body := response.JSON[logoEnvelope]()
	if !themeLogoNamePattern.MatchString(body.Data.Name) {
		t.Errorf("the stored name %q does not match the logo file pattern", body.Data.Name)
	}
	if strings.Contains(body.Data.Name, "final") {
		t.Errorf("the stored name %q carries the upload's file name", body.Data.Name)
	}
	if body.Data.Mime != "image/png" {
		t.Errorf("the stored mime = %q, want image/png", body.Data.Mime)
	}
	if body.Data.Width == nil || *body.Data.Width != 1 || body.Data.Height == nil || *body.Data.Height != 1 {
		t.Errorf("the stored dimensions = [%v %v], want [1 1]", body.Data.Width, body.Data.Height)
	}
	if body.Data.Alt == nil || *body.Data.Alt != "Acme Coffee" {
		t.Errorf("the stored alt = %v, want Acme Coffee", body.Data.Alt)
	}
	if !diskFileExists(t, client, a, body.Data.Name) {
		t.Errorf("the file %s is not on the tenant disk", body.Data.Name)
	}

	// The public settings list publishes the logo's url and alt text.
	public := client.Do(apiRequest(http.MethodGet, "/api/settings", tenancytest.HostA, "", nil))
	public.AssertOK()
	public.AssertJSONPath("data.theme.logo", body.Data.URL)
	public.AssertJSONPath("data.theme.logoAlt", "Acme Coffee")
}

// TestAnSvgIsStoredInItsSanitisedForm ports
// ThemeLogoTest::testAnSvgIsStoredInItsSanitisedForm: an SVG upload is
// stored in its re-serialised form — the comment the sanitiser drops is gone,
// the rect survives, and the dimensions come from the viewBox.
func TestAnSvgIsStoredInItsSanitisedForm(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	response := uploadLogo(t, client, token, tenancytest.HostA, "logo.svg", []byte(themeLogoTestSVG), "")
	response.AssertOK()

	body := response.JSON[logoEnvelope]()
	if !themeLogoNamePattern.MatchString(body.Data.Name) {
		t.Errorf("the stored name %q does not match the logo file pattern", body.Data.Name)
	}
	if body.Data.Mime != "image/svg+xml" {
		t.Errorf("the stored mime = %q, want image/svg+xml", body.Data.Mime)
	}
	if body.Data.Width == nil || *body.Data.Width != 120 || body.Data.Height == nil || *body.Data.Height != 40 {
		t.Errorf("the stored dimensions = [%v %v], want [120 40]", body.Data.Width, body.Data.Height)
	}

	stored := diskFileContents(t, client, a, body.Data.Name)
	if !strings.Contains(stored, "<rect") {
		t.Errorf("the stored SVG %q does not carry the rect", stored)
	}
	if strings.Contains(stored, "editor") {
		t.Errorf("the stored SVG %q still carries the comment", stored)
	}
}

// TestTheTypeComesFromTheContentNotTheName ports
// ThemeLogoTest::testTheTypeComesFromTheContentNotTheName: the stored
// extension follows the content, never the upload's file name.
func TestTheTypeComesFromTheContentNotTheName(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	asSVG := uploadLogo(t, client, token, tenancytest.HostA, "x.svg", themeLogoPNG(), "")
	asSVG.AssertOK()
	if !strings.HasSuffix(asSVG.JSON[logoEnvelope]().Data.Name, ".png") {
		t.Errorf("the PNG content stored under %q, want a .png name", asSVG.JSON[logoEnvelope]().Data.Name)
	}

	asPNG := uploadLogo(t, client, token, tenancytest.HostA, "x.png", []byte(themeLogoTestSVG), "")
	asPNG.AssertOK()
	if !strings.HasSuffix(asPNG.JSON[logoEnvelope]().Data.Name, ".svg") {
		t.Errorf("the SVG content stored under %q, want a .svg name", asPNG.JSON[logoEnvelope]().Data.Name)
	}
}

// TestAnUnsafeSvgIsRefusedWithTheReasonAndNothingIsStored ports
// ThemeLogoTest::testAnUnsafeSvgIsRefusedWithTheReasonAndNothingIsStored:
// every unsafe SVG is refused with the reason, whatever the file name, and
// nothing is stored.
func TestAnUnsafeSvgIsRefusedWithTheReasonAndNothingIsStored(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	newAdmin := themeLogoTenant(t, client, a)

	const ns = `xmlns="http://www.w3.org/2000/svg"`
	cases := []struct {
		name   string
		svg    string
		reason string
	}{
		{"script", `<svg ` + ns + `><script>alert(1)</script><rect width="1" height="1"/></svg>`, "script"},
		{"onload", `<svg ` + ns + ` onload="alert(document.domain)"><rect/></svg>`, "onload"},
		{"foreignObject", `<svg ` + ns + `><foreignObject><iframe/></foreignObject></svg>`, "foreignObject"},
		{"external image", `<svg ` + ns + `><image href="https://evil.example/pixel.png"/></svg>`, "image"},
		{"external use", `<svg ` + ns + `><use href="https://evil.example/a.svg#x"/></svg>`, "href"},
		{"style import", `<svg ` + ns + `><style>@import url(https://evil.example/x.css);</style></svg>`, "style"},
		{"xxe", `<!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]><svg ` + ns + `><text>&x;</text></svg>`, "DOCTYPE"},
		{"billion laughs", `<!DOCTYPE svg [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;">]><svg ` + ns + `><text>&b;</text></svg>`, "DOCTYPE"},
		{"svg as html polyglot", `<html><body><svg ` + ns + `><rect/></svg><script>alert(1)</script></body></html>`, "svg"},
	}

	upload := 0
	for _, testCase := range cases {
		for _, fileName := range []string{"logo.svg", "logo.png", "logo.html"} {
			upload++
			// A fresh admin per upload, the way the PHP test's makeAdmin does:
			// the endpoint throttles each user to 20 uploads a minute and this
			// test makes 27, so a single user would trip the 429.
			token := newAdmin(fmt.Sprintf("Admin%d", upload), fmt.Sprintf("admin%d@a.test", upload),
				string(settings.PermissionSettingsUpdate))
			response := uploadLogo(t, client, token, tenancytest.HostA, fileName, []byte(testCase.svg), "")
			response.AssertUnprocessable()

			errBody := response.JSON[errorEnvelope]()
			messages := strings.Join(errBody.Errors["logo"], " ")
			if !strings.Contains(strings.ToLower(messages), strings.ToLower(testCase.reason)) {
				t.Errorf("the %s SVG (%s) refused with %q, want it to mention %q",
					testCase.name, fileName, messages, testCase.reason)
			}
		}
	}

	if files := diskFiles(t, client, a); len(files) != 0 {
		t.Errorf("the tenant disk holds %v, want no files", files)
	}
	if count := settingCountWhere(t, client, a, "theme", ""); count != 0 {
		t.Errorf("the theme group holds %d settings, want 0", count)
	}
}

// TestScriptsAndOtherTypesAreRefused ports
// ThemeLogoTest::testScriptsAndOtherTypesAreRefused: a PHP script, an HTML
// page, a PDF, a GIF, a JPEG and an empty file are all refused, whatever the
// file name, and nothing is stored.
func TestScriptsAndOtherTypesAreRefused(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	php := []byte(`<?php system($_GET["c"]);`)
	cases := []struct {
		fileName string
		content  []byte
	}{
		{"shell.php", php},
		{"shell.png", php},
		{"shell.svg", php},
		{"page.html", []byte("<html><script>alert(1)</script></html>")},
		{"doc.pdf", []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF")},
		{"photo.gif", mustBase64(themeLogoTestGIF)},
		{"photo.jpg", append([]byte("\xFF\xD8\xFF\xE0"), make([]byte, 64)...)},
		{"empty.png", []byte("")},
	}

	for _, testCase := range cases {
		uploadLogo(t, client, token, tenancytest.HostA, testCase.fileName, testCase.content, "").AssertUnprocessable()
	}

	if files := diskFiles(t, client, a); len(files) != 0 {
		t.Errorf("the tenant disk holds %v, want no files", files)
	}
}

// mustBase64 decodes a base64 fixture or panics.
func mustBase64(value string) []byte {
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		panic(err)
	}

	return data
}

// TestAPngHeaderWithAPayloadThatIsNotAnImageIsRefused ports
// ThemeLogoTest::testAPngHeaderWithAPayloadThatIsNotAnImageIsRefused: a PNG
// signature followed by a non-image payload is refused.
func TestAPngHeaderWithAPayloadThatIsNotAnImageIsRefused(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	fake := append([]byte("\x89PNG\r\n\x1a\n"), []byte("<?php echo 1;")...)
	uploadLogo(t, client, token, tenancytest.HostA, "fake.png", fake, "").AssertUnprocessable()

	if files := diskFiles(t, client, a); len(files) != 0 {
		t.Errorf("the tenant disk holds %v, want no files", files)
	}
}

// TestThePixelSizeIsBounded ports ThemeLogoTest::testThePixelSizeIsBounded:
// a PNG header declaring 5000x5000 pixels is refused.
func TestThePixelSizeIsBounded(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	png := themeLogoPNG()
	huge := append([]byte{}, png[:16]...)
	huge = append(huge, be32(5000)...)
	huge = append(huge, be32(5000)...)
	huge = append(huge, png[24:]...)

	uploadLogo(t, client, token, tenancytest.HostA, "huge.png", huge, "").AssertUnprocessable()

	if files := diskFiles(t, client, a); len(files) != 0 {
		t.Errorf("the tenant disk holds %v, want no files", files)
	}
}

// TestTheSizeLimitIs200KbForBothTypes ports
// ThemeLogoTest::testTheSizeLimitIs200KbForBothTypes: a file over 200 KB is
// refused for both types, and one just under the limit passes.
func TestTheSizeLimitIs200KbForBothTypes(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	bigPNG := append(append([]byte{}, themeLogoPNG()...), make([]byte, 200*1024)...)
	bigSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><!--` + strings.Repeat("a", 200*1024) + `--><rect/></svg>`)

	big := uploadLogo(t, client, token, tenancytest.HostA, "big.png", bigPNG, "")
	big.AssertUnprocessable()
	if messages := big.JSON[errorEnvelope]().Errors["logo"]; len(messages) == 0 {
		t.Errorf("expected a validation error on logo for the big PNG, got %v", big.JSON[errorEnvelope]().Errors)
	}

	bigSvg := uploadLogo(t, client, token, tenancytest.HostA, "big.svg", bigSVG, "")
	bigSvg.AssertUnprocessable()
	if messages := bigSvg.JSON[errorEnvelope]().Errors["logo"]; len(messages) == 0 {
		t.Errorf("expected a validation error on logo for the big SVG, got %v", bigSvg.JSON[errorEnvelope]().Errors)
	}

	if files := diskFiles(t, client, a); len(files) != 0 {
		t.Errorf("the tenant disk holds %v, want no files", files)
	}

	// Just under the limit passes.
	okSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><!--` + strings.Repeat("a", 150*1024) + `--><rect/></svg>`)
	uploadLogo(t, client, token, tenancytest.HostA, "ok.svg", okSVG, "").AssertOK()
}

// TestTheFileIsRequiredAndTheAltTextHasALimit ports
// ThemeLogoTest::testTheFileIsRequiredAndTheAltTextHasALimit: the logo is
// required and the alt text is bounded at 120 characters.
func TestTheFileIsRequiredAndTheAltTextHasALimit(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	missing := client.Do(apiRequest(http.MethodPost, "/api/admin/theme/logo", tenancytest.HostA, token, map[string]any{}))
	missing.AssertUnprocessable()
	if messages := missing.JSON[errorEnvelope]().Errors["logo"]; len(messages) == 0 {
		t.Errorf("expected a validation error on logo, got %v", missing.JSON[errorEnvelope]().Errors)
	}

	longAlt := uploadLogo(t, client, token, tenancytest.HostA, "a.png", themeLogoPNG(), strings.Repeat("a", 121))
	longAlt.AssertUnprocessable()
	if messages := longAlt.JSON[errorEnvelope]().Errors["alt"]; len(messages) == 0 {
		t.Errorf("expected a validation error on alt, got %v", longAlt.JSON[errorEnvelope]().Errors)
	}

	if files := diskFiles(t, client, a); len(files) != 0 {
		t.Errorf("the tenant disk holds %v, want no files", files)
	}
}

// TestAnArrayInsteadOfAFileIsRefused ports
// ThemeLogoTest::testAnArrayInsteadOfAFileIsRefused: a JSON array or string
// in place of the file is refused.
func TestAnArrayInsteadOfAFileIsRefused(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	client.Do(apiRequest(http.MethodPost, "/api/admin/theme/logo", tenancytest.HostA, token,
		map[string]any{"logo": []any{"a.png"}})).AssertUnprocessable()
	client.Do(apiRequest(http.MethodPost, "/api/admin/theme/logo", tenancytest.HostA, token,
		map[string]any{"logo": "../../.env"})).AssertUnprocessable()
}

// TestAReplacementRemovesThePreviousFileAndAnEmptyAltClearsTheOldOne ports
// ThemeLogoTest::testAReplacementRemovesThePreviousFileAndAnEmptyAltClearsTheOldOne:
// replacing the logo removes the previous file, and an upload without alt
// text clears the old alt setting.
func TestAReplacementRemovesThePreviousFileAndAnEmptyAltClearsTheOldOne(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	first := uploadLogo(t, client, token, tenancytest.HostA, "a.png", themeLogoPNG(), "Old")
	first.AssertOK()
	firstName := first.JSON[logoEnvelope]().Data.Name

	second := uploadLogo(t, client, token, tenancytest.HostA, "b.svg", []byte(themeLogoTestSVG), "")
	second.AssertOK()
	secondName := second.JSON[logoEnvelope]().Data.Name

	if diskFileExists(t, client, a, firstName) {
		t.Errorf("the replaced file %s is still on the tenant disk", firstName)
	}
	if !diskFileExists(t, client, a, secondName) {
		t.Errorf("the new file %s is not on the tenant disk", secondName)
	}
	if files := diskFiles(t, client, a); len(files) != 1 {
		t.Errorf("the tenant disk holds %v, want exactly one file", files)
	}
	if count := settingCountWhere(t, client, a, "theme", "logo"); count != 1 {
		t.Errorf("the theme.logo setting count = %d, want 1", count)
	}
	if count := settingCountWhere(t, client, a, "theme", "logoAlt"); count != 0 {
		t.Errorf("the theme.logoAlt setting count = %d, want 0", count)
	}
	if value := settingValueWhere(t, client, a, "theme", "logo"); value != secondName {
		t.Errorf("the theme.logo value = %q, want %q", value, secondName)
	}
}

// TestDeletingRemovesTheFileAndBothSettings ports
// ThemeLogoTest::testDeletingRemovesTheFileAndBothSettings: the delete
// endpoint removes the file and both theme settings, and deleting with
// nothing there succeeds the same way.
func TestDeletingRemovesTheFileAndBothSettings(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	stored := uploadLogo(t, client, token, tenancytest.HostA, "a.png", themeLogoPNG(), "Acme")
	stored.AssertOK()
	name := stored.JSON[logoEnvelope]().Data.Name

	deleted := client.Do(apiRequest(http.MethodDelete, "/api/admin/theme/logo", tenancytest.HostA, token, nil))
	deleted.AssertOK()

	if diskFileExists(t, client, a, name) {
		t.Errorf("the file %s is still on the tenant disk after the delete", name)
	}
	if count := settingCountWhere(t, client, a, "theme", ""); count != 0 {
		t.Errorf("the theme group holds %d settings after the delete, want 0", count)
	}

	public := client.Do(apiRequest(http.MethodGet, "/api/settings", tenancytest.HostA, "", nil))
	public.AssertOK()
	public.AssertJSONMissingPath("data.theme.logo")

	// And again, with nothing there.
	client.Do(apiRequest(http.MethodDelete, "/api/admin/theme/logo", tenancytest.HostA, token, nil)).AssertOK()
}

// TestDeletingOnlyTouchesFilesThisEndpointStored ports
// ThemeLogoTest::testDeletingOnlyTouchesFilesThisEndpointStored: the delete
// endpoint removes only a file matching its own naming pattern; a file the
// endpoint did not store is left alone.
func TestDeletingOnlyTouchesFilesThisEndpointStored(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	diskPut(t, client, a, "course/secret.pdf", []byte("x"))
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := settings.Put(ctx, "theme", "logo", "course/secret.pdf", settings.SettingTypeImage, true)

		return err
	}); err != nil {
		t.Fatalf("creating the theme.logo setting: %v", err)
	}

	client.Do(apiRequest(http.MethodDelete, "/api/admin/theme/logo", tenancytest.HostA, token, nil)).AssertOK()

	if !diskFileExists(t, client, a, "course/secret.pdf") {
		t.Error("the file course/secret.pdf was removed, want it left alone")
	}
}

// TestOnlyUsersWithTheSettingsUpdatePermissionMayChangeTheLogo ports
// ThemeLogoTest::testOnlyUsersWithTheSettingsUpdatePermissionMayChangeTheLogo:
// a student and an instructor — users without settings_update — are refused
// on both endpoints and nothing is stored.
func TestOnlyUsersWithTheSettingsUpdatePermissionMayChangeTheLogo(t *testing.T) {
	client := newThemeLogoClient(t)
	a, _ := twoTenantsWithFreshDisks(t, client)
	newUser := themeLogoTenant(t, client, a)
	// Both tokens are signed by the one key pair, so neither is invalidated
	// by the other's setup the way two setupUser calls would be.
	student := newUser("Stu", "stu@a.test", string(settings.PermissionSettingsList))
	instructor := newUser("Teach", "teach@a.test")

	uploadLogo(t, client, student, tenancytest.HostA, "a.png", themeLogoPNG(), "").AssertForbidden()
	uploadLogo(t, client, instructor, tenancytest.HostA, "a.png", themeLogoPNG(), "").AssertForbidden()
	client.Do(apiRequest(http.MethodDelete, "/api/admin/theme/logo", tenancytest.HostA, student, nil)).AssertForbidden()
	client.Do(apiRequest(http.MethodDelete, "/api/admin/theme/logo", tenancytest.HostA, instructor, nil)).AssertForbidden()

	if files := diskFiles(t, client, a); len(files) != 0 {
		t.Errorf("the tenant disk holds %v, want no files", files)
	}
	if count := settingCountWhere(t, client, a, "theme", ""); count != 0 {
		t.Errorf("the theme group holds %d settings, want 0", count)
	}
}

// TestAnonymousRequestsAreRefused ports
// ThemeLogoTest::testAnonymousRequestsAreRefused: the anonymous requests
// answer the 401.
func TestAnonymousRequestsAreRefused(t *testing.T) {
	client := newThemeLogoClient(t)
	twoTenantsWithFreshDisks(t, client)

	client.Do(apiRequest(http.MethodPost, "/api/admin/theme/logo", tenancytest.HostA, "", map[string]any{})).AssertUnauthorized()
	client.Do(apiRequest(http.MethodDelete, "/api/admin/theme/logo", tenancytest.HostA, "", nil)).AssertUnauthorized()
}

// TestThemeLogoIsInvisibleAcrossTenants ports
// ThemeLogoTenantIsolationTest::testATokenOfAnotherTenantIsRejectedOnTheLogoAndThemeEndpoints:
// tenants have separate databases and their own Passport key pair, so a token
// issued by one tenant is rejected by another on the logo and theme endpoints,
// and the foreign token stores and removes nothing.
func TestThemeLogoIsInvisibleAcrossTenants(t *testing.T) {
	client := newThemeLogoClient(t)
	a, b := twoTenantsWithFreshDisks(t, client)
	_, tokenA, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate), string(settings.PermissionSettingsCreate))
	// Tenant b gets its own Passport key pair, so a token of tenant a is
	// rejected there.
	_, _, _ = setupUser(t, client, b, "Bob", "bob@b.test",
		string(settings.PermissionSettingsUpdate))

	stored := uploadLogo(t, client, tokenA, tenancytest.HostA, "a.png", themeLogoPNG(), "")
	stored.AssertOK()
	logoName := stored.JSON[logoEnvelope]().Data.Name

	themeSet := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, tokenA, themeBody("theme", "poland")))
	themeSet.AssertCreated()

	if files := diskFiles(t, client, a); len(files) != 1 || files[0] != logoName {
		t.Errorf("tenant a's disk holds %v, want [%s]", files, logoName)
	}

	// The token of tenant a is rejected on tenant b's endpoints.
	uploadLogo(t, client, tokenA, tenancytest.HostB, "a.png", themeLogoPNG(), "").AssertUnauthorized()
	client.Do(apiRequest(http.MethodDelete, "/api/admin/theme/logo", tenancytest.HostB, tokenA, nil)).AssertUnauthorized()
	client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostB, tokenA, themeBody("theme", "coffee"))).AssertUnauthorized()

	// The foreign token stored nothing and removed nothing on tenant a.
	if files := diskFiles(t, client, a); len(files) != 1 || files[0] != logoName {
		t.Errorf("tenant a's disk holds %v after the foreign requests, want [%s]", files, logoName)
	}
	if value := settingValueWhere(t, client, a, "theme", "logo"); value != logoName {
		t.Errorf("tenant a's theme.logo = %q, want %q", value, logoName)
	}
	if value := settingValueWhere(t, client, a, "theme", "theme"); value != "poland" {
		t.Errorf("tenant a's theme.theme = %q, want poland", value)
	}
}