package uploads

import (
	"os"
	"strconv"
	"strings"

	"app/contracts"
)

// The uploads package's configuration, the Go port of the PHP package's
// config file api/packages/uploads/src/config.php (the ulams_uploads
// config). The Go port has no config files, so the values are read from the
// process environment the way the PHP config reads them: the application
// exports its .env into the process environment at startup (serve.go), so
// os.LookupEnv sees the same values PHP's env() helper does (the files
// package reads its config the same way, see api-go/files/config.go).
//
// The per-kind extension and MIME lists and the fixed lists
// (attachment_extensions, package_prefixes, content_disks, content_headers)
// are hardcoded in the PHP config; only the numeric limits, the scanner and
// the clamd settings and content_origin read env(). The Go port keeps that
// split: the lists are Go constants, the numbers read the environment.

const (
	// The per-kind size limits, in megabytes; the PHP config multiplies
	// them by 1024*1024 to store bytes, and the port does the same.
	scormMaxMBEnv            = "UPLOADS_SCORM_MAX_MB"
	cmi5MaxMBEnv             = "UPLOADS_CMI5_MAX_MB"
	liascriptMaxMBEnv        = "UPLOADS_LIASCRIPT_MAX_MB"
	interactiveMaxMBEnv      = "UPLOADS_INTERACTIVE_MAX_MB"
	courseImportMaxMBEnv     = "UPLOADS_COURSE_IMPORT_MAX_MB"

	// The zip limits.
	zipMaxEntriesEnv           = "UPLOADS_ZIP_MAX_ENTRIES"
	zipMaxUncompressedMBEnv    = "UPLOADS_ZIP_MAX_UNCOMPRESSED_MB"
	zipMaxEntryMBEnv           = "UPLOADS_ZIP_MAX_ENTRY_MB"
	zipMaxRatioEnv             = "UPLOADS_ZIP_MAX_RATIO"
	courseImportMaxEntriesEnv  = "UPLOADS_COURSE_IMPORT_MAX_ENTRIES"
	courseImportMaxUncompMBEnv = "UPLOADS_COURSE_IMPORT_MAX_UNCOMPRESSED_MB"

	// The virus scanner and the clamd settings.
	scannerEnv          = "UPLOADS_SCANNER"
	clamdHostEnv        = "UPLOADS_CLAMD_HOST"
	clamdPortEnv        = "UPLOADS_CLAMD_PORT"
	clamdTimeoutEnv     = "UPLOADS_CLAMD_TIMEOUT"
	clamdFailClosedEnv  = "UPLOADS_CLAMD_FAIL_CLOSED"

	// The tenant content origin.
	contentOriginEnv = "CONTENT_ORIGIN"

	// The scanner names the PHP config's scanner key carries.
	scannerNull  = "null"
	scannerClamd = "clamd"
)

// The PHP config's default values, for the env readers below.
const (
	defaultScormMaxMB            = 512
	defaultCmi5MaxMB             = 512
	defaultLiaScriptMaxMB        = 128
	defaultInteractiveMaxMB      = 50
	defaultCourseImportMaxMB     = 1024
	defaultZipMaxEntries         = 5000
	defaultZipMaxUncompressedMB  = 2048
	defaultZipMaxEntryMB         = 1024
	defaultZipMaxRatio           = 200
	defaultCourseImportMaxEnt    = 10000
	defaultCourseImportMaxUncomp = 4096
	defaultClamdPort             = 3310
	defaultClamdTimeout          = 60
)

// Policy is the upload policy of one kind, the Go counterpart of one
// ulams_uploads.policies.<kind> entry: the extensions and MIME types the
// upload guard accepts, the size limit in bytes and the zip limits profile
// the zip inspector runs for a .zip upload.
type Policy struct {
	// Extensions are the allowed file extensions, lower-case, without the
	// leading dot.
	Extensions []string
	// Mimes are the allowed MIME types, compared with the type sniffed from
	// the file's content, never the client header.
	Mimes []string
	// MaxSize is the size limit in bytes; zero or less answers no limit.
	MaxSize int64
	// ZipProfile is the name of the zip limits profile the zip inspector
	// runs for a .zip upload ("package" or "course-import"); empty answers
	// no zip inspection.
	ZipProfile string
}

// zipMimes is the PHP config's $zipMimes: the MIME types a zip archive
// sniffs as.
var zipMimes = []string{"application/zip", "application/x-zip", "application/x-zip-compressed"}

// PolicyFor answers the upload policy of the given kind, the PHP
// config('ulams_uploads.policies.' . $kind). It reports false for a kind the
// config does not carry, the PHP is_array() check the guard's unknown-kind
// error answers.
func PolicyFor(kind string) (Policy, bool) {
	switch kind {
	case "scorm":
		return Policy{
			Extensions: []string{"zip"},
			Mimes:      zipMimes,
			MaxSize:    envMB(scormMaxMBEnv, defaultScormMaxMB),
			ZipProfile: "package",
		}, true

	case "cmi5":
		return Policy{
			Extensions: []string{"zip"},
			Mimes:      zipMimes,
			MaxSize:    envMB(cmi5MaxMBEnv, defaultCmi5MaxMB),
			ZipProfile: "package",
		}, true

	// Markdown, or a zip with Markdown and assets (packages/liascript)
	case "liascript":
		return Policy{
			Extensions: []string{"md", "markdown", "zip"},
			Mimes: []string{
				"application/zip", "application/x-zip", "application/x-zip-compressed",
				"text/plain", "text/markdown", "text/x-markdown", "text/x-c", "text/x-c++",
				"text/html", "text/x-java",
			},
			MaxSize:    envMB(liascriptMaxMBEnv, defaultLiaScriptMaxMB),
			ZipProfile: "package",
		}, true

	// Interactive packages (packages/interactive, ADR 0086): a zip with
	// index.html, assets and a manifest.
	case "interactive":
		return Policy{
			Extensions: []string{"zip"},
			Mimes:      zipMimes,
			MaxSize:    envMB(interactiveMaxMBEnv, defaultInteractiveMaxMB),
			ZipProfile: "package",
		}, true

	case "course-import":
		return Policy{
			Extensions: []string{"zip"},
			Mimes:      zipMimes,
			MaxSize:    envMB(courseImportMaxMBEnv, defaultCourseImportMaxMB),
			ZipProfile: "course-import",
		}, true

	default:
		return Policy{}, false
	}
}

// LimitsForProfile answers the zip limits of a profile, the Go counterpart
// of the PHP ZipLimits::fromConfig (the config-driven constructor task
// 101801 deferred to this task): the package and course-import profiles read
// the UPLOADS_ZIP_* and UPLOADS_COURSE_IMPORT_* environment variables. An
// unknown profile answers the PHP defaults, the way the PHP fromConfig of an
// unknown profile reads an empty config and falls back to its defaults.
func LimitsForProfile(profile string) contracts.ZipLimits {
	switch profile {
	case "course-import":
		return contracts.ZipLimits{
			MaxEntries:      envInt(courseImportMaxEntriesEnv, defaultCourseImportMaxEnt),
			MaxUncompressed: envMB(courseImportMaxUncompMBEnv, defaultCourseImportMaxUncomp),
			MaxEntrySize:    envMB(zipMaxEntryMBEnv, defaultZipMaxEntryMB),
			MaxRatio:        int(envInt(zipMaxRatioEnv, defaultZipMaxRatio)),
			// exports made before 2026-10 have a leading "/" on every entry
			StripLeadingSlash: true,
		}

	case "package":
		return contracts.ZipLimits{
			MaxEntries:      envInt(zipMaxEntriesEnv, defaultZipMaxEntries),
			MaxUncompressed: envMB(zipMaxUncompressedMBEnv, defaultZipMaxUncompressedMB),
			MaxEntrySize:    envMB(zipMaxEntryMBEnv, defaultZipMaxEntryMB),
			MaxRatio:        int(envInt(zipMaxRatioEnv, defaultZipMaxRatio)),
		}

	default:
		return DefaultLimits()
	}
}

// ScannerName answers the ulams_uploads.scanner config value: "null"
// (default) accepts everything, "clamd" streams the file to a clamd daemon.
func ScannerName() string {
	return envString(scannerEnv, scannerNull)
}

// ClamdHost answers the ulams_uploads.clamd.host config value.
func ClamdHost() string {
	return envString(clamdHostEnv, "clamav")
}

// ClamdPort answers the ulams_uploads.clamd.port config value.
func ClamdPort() int {
	return int(envInt(clamdPortEnv, defaultClamdPort))
}

// ClamdTimeout answers the ulams_uploads.clamd.timeout config value, in
// seconds.
func ClamdTimeout() int {
	return int(envInt(clamdTimeoutEnv, defaultClamdTimeout))
}

// ClamdFailClosed answers the ulams_uploads.clamd.fail_closed config value:
// reject uploads when clamd cannot be reached (true, the default) or let
// them through with a warning. The PHP reads it with
// filter_var(..., FILTER_VALIDATE_BOOLEAN): "1", "true", "on" and "yes"
// (any case) are true, everything else false; an unset value is true.
func ClamdFailClosed() bool {
	raw, ok := os.LookupEnv(clamdFailClosedEnv)
	if !ok {
		return true
	}

	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

// AttachmentExtensions answers the ulams_uploads.attachment_extensions
// config value: the extensions of the files a browser would render as active
// content (scripts run on the bucket origin), stored with
// Content-Disposition: attachment on S3 disks.
func AttachmentExtensions() []string {
	return []string{"svg", "svgz", "html", "htm", "xhtml", "xht", "xml", "xsl"}
}

// PackagePrefixes answers the ulams_uploads.package_prefixes config value:
// the disk prefixes served from the per-tenant content origin with its own
// CSP instead of the attachment disposition.
func PackagePrefixes() []string {
	return []string{"scorm/", "cmi5/", "adapt/", "liascript/", "interactive/", "h5p/"}
}

// ContentOrigin answers the ulams_uploads.content_origin config value: the
// tenant content origin (e.g. http://coffee.content.localhost), written to
// every tenant env file. The PHP env() default is none, so an unset variable
// answers the empty string.
func ContentOrigin() string {
	return os.Getenv(contentOriginEnv)
}

// ContentDisks answers the ulams_uploads.content_disks config value: the
// config key naming the disk each package type's files are served from by
// the content route. The values are the PHP config key names.
func ContentDisks() map[string]string {
	return map[string]string{
		"scorm":       "scorm.disk",
		"cmi5":        "ulams_cmi5.disk",
		"liascript":   "ulams_liascript.disk",
		"interactive": "ulams_interactive.disk",
		// the browser runner of code exercises (packages/code-exercises,
		// ADR 0170): static files that ship with the API
		"runtime": "ulams_code_exercises.runtime_disk",
	}
}

// ContentHeaders answers the ulams_uploads.content_headers config value: the
// package types that set the response headers (the CSP) for their files
// themselves, prefix => the provider that answers them. The values name the
// PHP classes the port will carry (Ulams\Interactive\Services\InteractiveCsp
// and Ulams\CodeExercises\Services\RunnerHeaders); the content route of task
// 101804 reads them.
func ContentHeaders() map[string]string {
	return map[string]string{
		"interactive": "InteractiveCsp",
		"runtime":     "RunnerHeaders",
	}
}

// envString reads an environment variable and answers its trimmed value, or
// the default when the variable is unset, empty or whitespace-only (the PHP
// env() helper's default; an empty value falls back like the files package's
// readers do).
func envString(name, defaultValue string) string {
	if raw, ok := os.LookupEnv(name); ok {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			return trimmed
		}
	}

	return defaultValue
}

// envInt reads an environment variable and answers its value, or the default
// when the variable is unset or empty. A value that does not parse answers
// 0, the PHP (int) cast of a non-numeric string.
func envInt(name string, defaultValue int64) int64 {
	if raw, ok := os.LookupEnv(name); ok {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			if parsed, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
				return parsed
			}

			return 0
		}
	}

	return defaultValue
}

// envMB reads an UPLOADS_*_MAX_MB environment variable and answers the
// megabytes as bytes, the PHP config's (int) env($name, $default) * 1024 *
// 1024.
func envMB(name string, defaultMB int64) int64 {
	return envInt(name, defaultMB) * 1024 * 1024
}