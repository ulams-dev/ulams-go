package core

// The ffmpeg temporary-file helper
// (api/packages/core/src/Support/FfmpegTemporaryFiles.php).

// CleanFfmpegTemporaryFiles is the Go port of FfmpegTemporaryFiles::clean.
// laravel-ffmpeg removes its temporary folders only at the end of a web
// request, so queue workers and long commands must do it themselves; the PHP
// cleanup runs in finally blocks and never fails the work it follows, because
// the provider may not even be registered.
//
// The Go port is parked: protone-media/laravel-ffmpeg has no Go counterpart,
// so there is no ffmpeg provider and no temporary folders to clean. The
// function stays as the no-op the cleanup sites call, and the PHP's
// Log::warning on a failing cleanup has nothing to report
// (port/packages/core/deviations.md).
func CleanFfmpegTemporaryFiles() {}