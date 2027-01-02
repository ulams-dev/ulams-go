package uploads_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"app/contracts"
	"app/tests"
	"app/uploads"
)

// inspectTimeout bounds every archive read, so a hang fails the test instead
// of stalling the loop.
const inspectTimeout = 30 * time.Second

// testContext answers a context bounded by inspectTimeout.
func testContext(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	t.Cleanup(cancel)

	return ctx
}

// assertRejected asserts the error is a contracts.UploadRejected carrying the
// given reason, the PHP ZipInspectorTest::assertRejected.
func assertRejected(t *testing.T, reason string, err error) {
	t.Helper()

	var rejected *contracts.UploadRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("expected the upload to be rejected with [%s], got %v", reason, err)
	}
	if rejected.Reason != reason {
		t.Fatalf("rejection reason = %s (%s), want %s", rejected.Reason, rejected.Message, reason)
	}
}

// entryPaths answers the normalised paths of the entries, in order.
func entryPaths(entries []contracts.ZipEntry) []string {
	paths := make([]string, len(entries))
	for i, entry := range entries {
		paths[i] = entry.Path
	}

	return paths
}

// TestAcceptsAValidPackageAndNormalisesPaths ports the PHP
// ZipInspectorTest::testAcceptsAValidPackageAndNormalisesPaths: a valid
// package is accepted, entry paths are normalised ("./assets/./app.js"
// becomes "assets/app.js") and directories are kept.
func TestAcceptsAValidPackageAndNormalisesPaths(t *testing.T) {
	zipPath := tests.MakeZip(t,
		tests.ZipFixture{Name: "imsmanifest.xml", Contents: "<manifest/>"},
		tests.ZipFixture{Name: "assets/"},
		tests.ZipFixture{Name: "./assets/./app.js", Contents: "console.log(1)"},
	)

	entries, err := uploads.Inspect(testContext(t), zipPath, uploads.DefaultLimits())
	if err != nil {
		t.Fatalf("inspecting the package: %v", err)
	}

	want := []string{"imsmanifest.xml", "assets", "assets/app.js"}
	if got := entryPaths(entries); !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
	if !entries[1].IsDirectory {
		t.Fatal("the assets entry should be a directory")
	}
}

// TestRejectsHostileEntryNames ports the PHP
// ZipInspectorTest::testRejectsHostileEntryNames data provider: zip-slip,
// absolute paths, drive letters and backslashes are rejected with the PHP
// reason codes.
func TestRejectsHostileEntryNames(t *testing.T) {
	cases := []struct {
		name   string
		entry  string
		reason string
	}{
		{"zip-slip", "../../etc/cron.d/evil", "zip_slip"},
		{"zip-slip in the middle", "assets/../../evil.php", "zip_slip"},
		{"absolute path", "/var/www/html/public/evil.php", "absolute_path"},
		{"drive letter", "C:/Windows/evil.dll", "absolute_path"},
		{"backslash", `..\..\evil.php`, "zip_slip"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			zipPath := tests.MakeZip(t,
				tests.ZipFixture{Name: "imsmanifest.xml", Contents: "<manifest/>"},
				tests.ZipFixture{Name: tc.entry, Contents: "x"},
			)

			_, err := uploads.Inspect(testContext(t), zipPath, uploads.DefaultLimits())
			assertRejected(t, tc.reason, err)
		})
	}
}

// TestLegacyCourseExportsMayHaveALeadingSlash ports the PHP
// ZipInspectorTest::testLegacyCourseExportsMayHaveALeadingSlash: the
// course-import profile strips a leading "/" from every entry; without the
// profile the leading slash is an absolute path, and "/../escape" still
// leaves its folder.
func TestLegacyCourseExportsMayHaveALeadingSlash(t *testing.T) {
	zipPath := tests.MakeZip(t,
		tests.ZipFixture{Name: "/content.json", Contents: "{}"},
		tests.ZipFixture{Name: "/categories/icon.svg", Contents: "<svg/>"},
	)

	courseImport := uploads.DefaultLimits()
	courseImport.StripLeadingSlash = true

	entries, err := uploads.Inspect(testContext(t), zipPath, courseImport)
	if err != nil {
		t.Fatalf("inspecting with the course-import profile: %v", err)
	}

	want := []string{"content.json", "categories/icon.svg"}
	if got := entryPaths(entries); !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}

	// Without the profile the leading slash is an absolute path.
	_, err = uploads.Inspect(testContext(t), zipPath, uploads.DefaultLimits())
	assertRejected(t, "absolute_path", err)

	// "/../escape" strips to "../escape", which still leaves its folder.
	escape := tests.MakeZip(t, tests.ZipFixture{Name: "/../escape", Contents: "x"})
	_, err = uploads.Inspect(testContext(t), escape, courseImport)
	assertRejected(t, "zip_slip", err)
}

// TestRejectsSymlinks ports the PHP
// ZipInspectorTest::testRejectsSymlinks.
func TestRejectsSymlinks(t *testing.T) {
	zipPath := tests.MakeZip(t,
		tests.ZipFixture{Name: "imsmanifest.xml", Contents: "<manifest/>"},
		tests.ZipFixture{Name: "link", Contents: "/etc/passwd", Symlink: true},
	)

	_, err := uploads.Inspect(testContext(t), zipPath, uploads.DefaultLimits())
	assertRejected(t, "symlink", err)
}

// TestRejectsTooManyEntries ports the PHP
// ZipInspectorTest::testRejectsTooManyEntries.
func TestRejectsTooManyEntries(t *testing.T) {
	entries := make([]tests.ZipFixture, 0, 51)
	for i := range 51 {
		entries = append(entries, tests.ZipFixture{Name: fmt.Sprintf("f%d.txt", i), Contents: "x"})
	}
	zipPath := tests.MakeZip(t, entries...)

	limits := uploads.DefaultLimits()
	limits.MaxEntries = 50

	_, err := uploads.Inspect(testContext(t), zipPath, limits)
	assertRejected(t, "too_many_entries", err)
}

// TestRejectsAHighCompressionRatio ports the PHP
// ZipInspectorTest::testRejectsAHighCompressionRatio: 8 MiB of zeros
// compress far beyond the ratio limit.
func TestRejectsAHighCompressionRatio(t *testing.T) {
	zipPath := tests.MakeZipBomb(t, 8, "")

	limits := uploads.DefaultLimits()
	limits.MaxRatio = 100

	_, err := uploads.Inspect(testContext(t), zipPath, limits)
	assertRejected(t, "zip_bomb", err)
}

// TestRejectsATotalUncompressedSizeOverTheLimit ports the PHP
// ZipInspectorTest::testRejectsATotalUncompressedSizeOverTheLimit: two
// incompressible 600 KiB files pass the per-entry limit but break the total.
func TestRejectsATotalUncompressedSizeOverTheLimit(t *testing.T) {
	zipPath := tests.MakeZip(t,
		tests.ZipFixture{Name: "a.txt", Contents: string(randomBytes(t, 600*1024))},
		tests.ZipFixture{Name: "b.txt", Contents: string(randomBytes(t, 600*1024))},
	)

	limits := uploads.DefaultLimits()
	limits.MaxUncompressed = 1024 * 1024

	_, err := uploads.Inspect(testContext(t), zipPath, limits)
	assertRejected(t, "zip_bomb", err)
}

// TestRejectsDuplicateNormalisedPaths ports the PHP
// ZipInspectorTest::testRejectsDuplicateNormalisedPaths: "a/b.txt" and
// "a/./b.txt" normalise to the same path.
func TestRejectsDuplicateNormalisedPaths(t *testing.T) {
	zipPath := tests.MakeZip(t,
		tests.ZipFixture{Name: "a/b.txt", Contents: "1"},
		tests.ZipFixture{Name: "a/./b.txt", Contents: "2"},
	)

	_, err := uploads.Inspect(testContext(t), zipPath, uploads.DefaultLimits())
	assertRejected(t, "duplicate_entry", err)
}

// TestRejectsAFileThatIsNotAZip ports the PHP
// ZipInspectorTest::testRejectsAFileThatIsNotAZip.
func TestRejectsAFileThatIsNotAZip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notazip.txt")
	if err := os.WriteFile(path, []byte("not a zip"), 0o644); err != nil {
		t.Fatalf("writing the fixture: %v", err)
	}

	_, err := uploads.Inspect(testContext(t), path, uploads.DefaultLimits())
	assertRejected(t, "invalid_archive", err)
}

// randomBytes answers n unpredictable bytes, the PHP random_bytes: the
// fixture must not compress, so the ratio check stays out of the way.
func randomBytes(t *testing.T, n int) []byte {
	t.Helper()

	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("generating random bytes: %v", err)
	}

	return b
}