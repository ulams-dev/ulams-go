package files

import (
	"os"
	"strconv"
	"strings"
)

// The files package's configuration, the Go port of the PHP package's
// config file api/packages/files/src/config/files.php. The Go port has no
// config files, so the two values are read from the process environment the
// way the PHP config reads them: FILES_MIMES and FILES_MAX_SIZE_MB. The
// application exports its .env into the process environment at startup
// (serve.go), so os.LookupEnv sees the same values PHP's env() helper does.
//
// The settings package reads its config through a *config.Env threaded
// through the service constructor; a bare context.Context carries no
// *config.Env, so these readers read the process environment directly, the
// way the tags package reads its runtime config (see
// port/packages/files/deviations.md).
const (
	// MimesEnv is the environment variable behind the PHP files.mimes
	// config key: the comma-separated list of upload extensions the
	// mimes rule allows.
	MimesEnv = "FILES_MIMES"

	// MaxSizeMBEnv is the environment variable behind the PHP
	// files.max_size_kb config key: the largest single upload in
	// megabytes. The PHP config multiplies it by 1024 to store kilobytes.
	MaxSizeMBEnv = "FILES_MAX_SIZE_MB"

	// defaultMimes is the PHP config's default files.mimes value.
	defaultMimes = "avi,mov,mp3,mp4,wmv,pdf,doc,docx,ppt,png,jpg,jpeg,gif,webp,svg,xlsx,zip"

	// defaultMaxSizeMB is the PHP config's default FILES_MAX_SIZE_MB
	// value, in megabytes.
	defaultMaxSizeMB = 512
)

// Mimes reads the files.mimes config value: the comma-separated list of
// upload extensions, the PHP config('files.mimes'). It answers the PHP
// default when FILES_MIMES is unset or empty.
func Mimes() string {
	if raw, ok := os.LookupEnv(MimesEnv); ok {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			return trimmed
		}
	}

	return defaultMimes
}

// MaxSizeKB reads the files.max_size_kb config value: the largest single
// upload in kilobytes, the PHP config('files.max_size_kb'). The PHP config
// reads FILES_MAX_SIZE_MB (default 512) and multiplies it by 1024; the port
// does the same. A value that does not parse answers 0, the PHP (int) cast
// of a non-numeric string.
func MaxSizeKB() int {
	megabytes := defaultMaxSizeMB

	if raw, ok := os.LookupEnv(MaxSizeMBEnv); ok {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			if parsed, err := strconv.Atoi(trimmed); err == nil {
				megabytes = parsed
			} else {
				megabytes = 0
			}
		}
	}

	return megabytes * 1024
}
