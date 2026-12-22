package core_test

// The ffmpeg temporary-file cleanup test, ported from
// api/packages/core/tests/Features/FfmpegTemporaryFilesTest.php. The PHP test
// asserts the laravel-ffmpeg provider is not bound and that cleanup does not
// turn that into a failure; the Go port has no ffmpeg provider at all
// (port/packages/core/deviations.md), so the cleanup is a no-op that must not
// panic.

import (
	"testing"

	"app/core"
)

// TestCleanupDoesNotThrowWhenTheFfmpegProviderIsMissing ports
// FfmpegTemporaryFilesTest::testCleanupDoesNotThrowWhenTheFfmpegProviderIsMissing.
func TestCleanupDoesNotThrowWhenTheFfmpegProviderIsMissing(t *testing.T) {
	// The Go port registers no ffmpeg provider, so there is nothing to clean;
	// the cleanup the queue workers and long commands call must not fail.
	core.CleanFfmpegTemporaryFiles()
}