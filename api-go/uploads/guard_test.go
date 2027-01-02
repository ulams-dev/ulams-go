package uploads_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/contracts"
	"app/tests"
	"app/uploads"
)

// The tests port api/packages/uploads/tests/Unit/UploadGuardTest.php: the
// upload guard checks a file against the policy of its kind — size,
// extension, content-sniffed MIME type, virus scan and the zip inspection —
// and the SafeUpload validation rule reports the rejection reason.

// newUpload builds a *web.Upload from the file at path, the way the request
// decoder builds one from a multipart part. The Upload's path field is
// unexported, so the test sets it with reflect and unsafe (the files
// package's helpers_test.go does the same).
func newUpload(t *testing.T, name, path string) *web.Upload {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("statting the upload file: %v", err)
	}

	upload := &web.Upload{Name: name, Size: info.Size()}
	field := reflect.ValueOf(upload).Elem().FieldByName("path")
	reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().SetString(path)

	return upload
}

// writeSizedFile writes a file of the given size to the test's temporary
// directory and answers its path.
func writeSizedFile(t *testing.T, name string, size int) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatalf("writing the %s file: %v", name, err)
	}

	return path
}

// infectedScanner is the fake virus scanner the PHP test's anonymous
// VirusScannerContract stands in for: it rejects every file with "infected".
type infectedScanner struct{}

func (infectedScanner) Scan(context.Context, string) error {
	return contracts.NewUploadRejected("infected",
		"The file was rejected by the virus scanner (Eicar-Test-Signature).")
}

// TestAcceptsAValidScormPackage ports UploadGuardTest::
// testAcceptsAValidScormPackage: a valid SCORM zip passes the scorm policy.
func TestAcceptsAValidScormPackage(t *testing.T) {
	ctx := testContext(t)
	zipPath := tests.MakeScormZip(t, nil, nil)

	guard := &uploads.Guard{}
	if err := guard.Check(ctx, newUpload(t, "course.zip", zipPath), "scorm", ""); err != nil {
		t.Fatalf("a valid SCORM package should pass, got %v", err)
	}
}

// TestRejectsAWrongExtension ports UploadGuardTest::
// testRejectsAWrongExtension: a SCORM zip named .tar fails with wrong_type.
func TestRejectsAWrongExtension(t *testing.T) {
	ctx := testContext(t)
	zipPath := tests.MakeScormZip(t, nil, nil)

	guard := &uploads.Guard{}
	err := guard.Check(ctx, newUpload(t, "course.tar", zipPath), "scorm", "")
	assertRejected(t, "wrong_type", err)
}

// TestRejectsContentThatIsNotAZipDespiteTheExtension ports UploadGuardTest::
// testRejectsContentThatIsNotAZipDespiteTheExtension: HTML content named
// .zip fails with wrong_type — the MIME type is sniffed from the content,
// never taken from the name or the client header.
func TestRejectsContentThatIsNotAZipDespiteTheExtension(t *testing.T) {
	ctx := testContext(t)
	htmlPath := writeSizedFile(t, "course.zip", 0)
	if err := os.WriteFile(htmlPath, []byte("<!doctype html><script>alert(1)</script>"), 0o644); err != nil {
		t.Fatalf("writing the HTML file: %v", err)
	}

	guard := &uploads.Guard{}
	err := guard.Check(ctx, newUpload(t, "course.zip", htmlPath), "scorm", "")
	assertRejected(t, "wrong_type", err)
}

// TestRejectsFilesOverTheSizeLimit ports UploadGuardTest::
// testRejectsFilesOverTheSizeLimit: a file over the kind's size limit fails
// with too_large. The PHP test lowers scorm's max_size to 100 bytes; the Go
// config reads the limit from UPLOADS_SCORM_MAX_MB in megabytes, so the test
// lowers it to 1 MB and uploads a file just over it.
func TestRejectsFilesOverTheSizeLimit(t *testing.T) {
	t.Setenv("UPLOADS_SCORM_MAX_MB", "1")
	ctx := testContext(t)

	// A file one byte over the 1 MiB limit.
	path := writeSizedFile(t, "course.zip", 1024*1024+1)

	guard := &uploads.Guard{}
	err := guard.Check(ctx, newUpload(t, "course.zip", path), "scorm", "")
	assertRejected(t, "too_large", err)
}

// TestRunsTheZipInspector ports UploadGuardTest::testRunsTheZipInspector: a
// SCORM zip with a zip-slip entry fails with zip_slip — the guard runs the
// zip inspector for a .zip upload of a policy with a zip profile.
func TestRunsTheZipInspector(t *testing.T) {
	ctx := testContext(t)
	zipPath := tests.MakeScormZip(t,
		[]tests.ZipFixture{{Name: "../../../../var/www/html/public/x.php", Contents: "<?php echo 1;"}},
		nil)

	guard := &uploads.Guard{}
	err := guard.Check(ctx, newUpload(t, "course.zip", zipPath), "scorm", "")
	assertRejected(t, "zip_slip", err)
}

// TestCallsTheVirusScannerBeforeInspecting ports UploadGuardTest::
// testCallsTheVirusScannerBeforeInspecting: the fake scanner rejects the
// file with "infected" and the guard answers that rejection.
func TestCallsTheVirusScannerBeforeInspecting(t *testing.T) {
	ctx := testContext(t)
	zipPath := tests.MakeScormZip(t, nil, nil)

	guard := &uploads.Guard{Scanner: infectedScanner{}}
	err := guard.Check(ctx, newUpload(t, "course.zip", zipPath), "scorm", "")
	assertRejected(t, "infected", err)
}

// TestValidationRuleReportsTheReason ports UploadGuardTest::
// testValidationRuleReportsTheReason: the SafeUpload rule fails the field
// with the rejection message, which names the hostile entry ("symbolic
// link").
func TestValidationRuleReportsTheReason(t *testing.T) {
	ctx := testContext(t)
	zipPath := tests.MakeScormZip(t, nil,
		[]tests.ZipFixture{{Name: "evil", Contents: "/etc/passwd", Symlink: true}})

	rule := uploads.SafeUpload{Kind: "scorm"}
	err := rule.Validate(ctx, validation.Field{Value: newUpload(t, "course.zip", zipPath)})
	if err == nil {
		t.Fatal("the SafeUpload rule should fail the field, got nil")
	}
	if !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("the rule's message %q should name the symbolic link", err.Error())
	}
}

// TestContractsUploadsIsProvided verifies the container wiring: the package's
// Register provides contracts.Uploads, and the implementation checks an
// upload through the package guard. The PHP counterpart is the service
// provider's singleton bindings the container resolves.
func TestContractsUploadsIsProvided(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	uploadsContract, err := contracts.Use[contracts.Uploads](ctx)
	if err != nil {
		t.Fatalf("reading the contracts.Uploads provider: %v", err)
	}

	zipPath := tests.MakeScormZip(t, nil, nil)
	if err := uploadsContract.Check(ctx, newUpload(t, "course.zip", zipPath), "scorm", ""); err != nil {
		t.Fatalf("the contract's Check should accept a valid SCORM package, got %v", err)
	}

	// LimitsFor answers the scorm kind's package profile.
	limits, err := uploadsContract.LimitsFor(ctx, "scorm")
	if err != nil {
		t.Fatalf("LimitsFor: %v", err)
	}
	if limits.MaxEntries != 5000 || limits.MaxRatio != 200 || limits.StripLeadingSlash {
		t.Fatalf("the scorm limits are %+v, want the package profile defaults", limits)
	}
}