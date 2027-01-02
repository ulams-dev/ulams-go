package uploads_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/storage"

	"app/tests"
	"app/uploads"
)

// extractTimeout bounds every extraction, so a hang fails the test instead of
// stalling the loop.
const extractTimeout = 60 * time.Second

// testDisk builds a local disk in a temporary directory for the test, the Go
// counterpart of the PHP Storage::fake("pkg").
func testDisk(t *testing.T, ctx context.Context) *storage.Disk {
	t.Helper()

	disk, err := storage.Build(ctx, config.LocalDisk{Root: t.TempDir()})
	if err != nil {
		t.Fatalf("building the disk: %v", err)
	}

	return disk
}

// diskFiles answers every path on the disk, sorted — the Go counterpart of
// the PHP Storage::disk("pkg")->allFiles().
func diskFiles(t *testing.T, ctx context.Context, disk *storage.Disk) []string {
	t.Helper()

	var paths []string
	for path, err := range disk.AllFiles(ctx, "") {
		if err != nil {
			t.Fatalf("listing the disk: %v", err)
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)

	return paths
}

// TestExtractsEntriesUnderThePrefix ports the PHP
// SafeExtractorTest::testExtractsEntriesUnderThePrefix: entries are written
// under the prefix, in archive order, and directories are skipped.
func TestExtractsEntriesUnderThePrefix(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), extractTimeout)
	defer cancel()

	disk := testDisk(t, ctx)

	zipPath := tests.MakeZip(t,
		tests.ZipFixture{Name: "index.html", Contents: "<p>hi</p>"},
		tests.ZipFixture{Name: "js/"},
		tests.ZipFixture{Name: "js/app.js", Contents: "run()"},
	)

	written, err := uploads.ExtractToDisk(ctx, zipPath, disk, "scorm/1.2/abc", nil)
	if err != nil {
		t.Fatalf("extracting: %v", err)
	}

	want := []string{"scorm/1.2/abc/index.html", "scorm/1.2/abc/js/app.js"}
	if !slices.Equal(written, want) {
		t.Fatalf("written = %v, want %v", written, want)
	}

	contents, err := disk.Get(ctx, "scorm/1.2/abc/js/app.js")
	if err != nil {
		t.Fatalf("reading the extracted file: %v", err)
	}
	if string(contents) != "run()" {
		t.Fatalf("contents = %q, want %q", contents, "run()")
	}
}

// TestRejectsZipSlipAndWritesNothing ports the PHP
// SafeExtractorTest::testRejectsZipSlipAndWritesNothing: a zip-slip entry
// stops the extraction and nothing is written.
func TestRejectsZipSlipAndWritesNothing(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), extractTimeout)
	defer cancel()

	disk := testDisk(t, ctx)

	zipPath := tests.MakeZip(t,
		tests.ZipFixture{Name: "index.html", Contents: "ok"},
		tests.ZipFixture{Name: "../../escape.txt", Contents: "evil"},
	)

	_, err := uploads.ExtractToDisk(ctx, zipPath, disk, "scorm/x", nil)
	assertRejected(t, "zip_slip", err)

	if files := diskFiles(t, ctx, disk); len(files) != 0 {
		t.Fatalf("the disk should hold nothing, holds %v", files)
	}
}

// TestCountsRealBytesWhenTheCentralDirectoryLiesAndCleansUp ports the PHP
// SafeExtractorTest::testCountsRealBytesWhenTheCentralDirectoryLiesAndCleansUp:
// the forged zip's central directory declares 5 bytes for an entry holding
// 64 KiB; the extractor counts the real bytes, stops with a zip_bomb and
// removes the file written before it.
func TestCountsRealBytesWhenTheCentralDirectoryLiesAndCleansUp(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), extractTimeout)
	defer cancel()

	disk := testDisk(t, ctx)

	zipPath := tests.MakeLyingZip(t)

	_, err := uploads.ExtractToDisk(ctx, zipPath, disk, "p", nil)
	assertRejected(t, "zip_bomb", err)

	if files := diskFiles(t, ctx, disk); len(files) != 0 {
		t.Fatalf("the disk should hold nothing after the cleanup, holds %v", files)
	}
}

// TestExtractsToALocalDirectory ports the PHP
// SafeExtractorTest::testExtractsToALocalDirectory.
func TestExtractsToALocalDirectory(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), extractTimeout)
	defer cancel()

	dir := filepath.Join(t.TempDir(), "extract")

	zipPath := tests.MakeZip(t,
		tests.ZipFixture{Name: "content.json", Contents: "{}"},
		tests.ZipFixture{Name: "files/a.txt", Contents: "a"},
	)

	written, err := uploads.ExtractToDirectory(ctx, zipPath, dir, nil)
	if err != nil {
		t.Fatalf("extracting: %v", err)
	}

	want := []string{"content.json", "files/a.txt"}
	if !slices.Equal(written, want) {
		t.Fatalf("written = %v, want %v", written, want)
	}

	if _, err := os.Stat(filepath.Join(dir, "files", "a.txt")); err != nil {
		t.Fatalf("the extracted file should exist: %v", err)
	}
}

// TestDoesNotFollowSymlinks ports the PHP
// SafeExtractorTest::testDoesNotFollowSymlinks: a symlink entry is rejected
// before anything is written.
func TestDoesNotFollowSymlinks(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), extractTimeout)
	defer cancel()

	disk := testDisk(t, ctx)

	zipPath := tests.MakeZip(t,
		tests.ZipFixture{Name: "index.html", Contents: "ok"},
		tests.ZipFixture{Name: "passwd", Contents: "/etc/passwd", Symlink: true},
	)

	_, err := uploads.ExtractToDisk(ctx, zipPath, disk, "p", nil)
	assertRejected(t, "symlink", err)

	if files := diskFiles(t, ctx, disk); len(files) != 0 {
		t.Fatalf("the disk should hold nothing, holds %v", files)
	}
}

