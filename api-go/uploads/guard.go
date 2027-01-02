package uploads

import (
	"context"
	"fmt"
	"math"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gabriel-vasile/mimetype"

	"go.laravel.com/web"

	"app/contracts"
)

// Guard checks an upload against the policy of its kind, the Go counterpart
// of the PHP UploadGuard (api/packages/uploads/src/UploadGuard.php): the
// size limit, the allowed extensions, the MIME type sniffed from the content
// (never the client header), the virus scan and, for a .zip upload of a
// policy with a zip profile, the zip inspection. The zero value answers the
// scanner the config selects.
type Guard struct {
	// Scanner is the virus scanner the guard runs before inspecting an
	// archive. A nil Scanner answers newScanner(), the scanner the config
	// names (NullScanner until task 101803 adds ClamdScanner). The package's
	// Register binds the config-selected scanner to the package guard.
	Scanner VirusScanner
}

// guard is the package's guard, the Go counterpart of the PHP container's
// UploadGuard singleton: the uploadsService and the package's Register
// delegate to it.
var guard = &Guard{}

// scanner answers the guard's virus scanner: the bound one, or the one the
// config selects when none is bound.
func (g *Guard) scanner() VirusScanner {
	if g.Scanner != nil {
		return g.Scanner
	}

	return newScanner()
}

// Check validates a file against the policy of its kind, the Go counterpart
// of the PHP UploadGuard::check. The file is a *web.Upload or a local path
// (the PHP UploadedFile|string union). The originalName is the name the
// extension is checked against; an empty originalName answers the upload's
// client name or the path's base name, the PHP
// $originalName ??= ... line.
//
// It answers a *contracts.UploadRejected when the file fails the policy —
// "missing" when it cannot be read, "too_large" over the size limit,
// "wrong_type" for a wrong extension or a content MIME type the policy does
// not carry, the scanner's "infected" or "scan_failed", and the zip
// inspector's reasons ("zip_slip", "symlink", "zip_bomb", ...) for a .zip
// with a zip profile — and a plain error for an unknown kind, the PHP
// InvalidArgumentException.
func (g *Guard) Check(ctx context.Context, file any, kind, originalName string) error {
	policy, ok := PolicyFor(kind)
	if !ok {
		return fmt.Errorf("Unknown upload kind [%s].", kind)
	}

	path, name := resolveUpload(file, originalName)

	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return contracts.NewUploadRejected("missing", "The upload could not be read.")
	}

	if policy.MaxSize > 0 && info.Size() > policy.MaxSize {
		return contracts.NewUploadRejected("too_large",
			fmt.Sprintf("The file is %s; the limit for %s uploads is %s.",
				human(info.Size()), kind, human(policy.MaxSize)))
	}

	// The PHP pathinfo($originalName, PATHINFO_EXTENSION) answers the
	// extension without the leading dot.
	extension := strings.TrimPrefix(strings.ToLower(pathpkg.Ext(name)), ".")
	if len(policy.Extensions) > 0 && !slices.Contains(policy.Extensions, extension) {
		return contracts.NewUploadRejected("wrong_type",
			fmt.Sprintf("%s uploads must be %s files.", ucfirst(kind), dottedList(policy.Extensions)))
	}

	if len(policy.Mimes) > 0 {
		sniffed := sniffMime(path)
		if !slices.Contains(policy.Mimes, sniffed) {
			shown := sniffed
			if shown == "" {
				shown = "unknown"
			}

			return contracts.NewUploadRejected("wrong_type",
				fmt.Sprintf("The file content is %s, which is not allowed for %s uploads.", shown, kind))
		}
	}

	if err := g.scanner().Scan(ctx, path); err != nil {
		return err
	}

	if policy.ZipProfile != "" && extension == "zip" {
		_, err := Inspect(ctx, path, LimitsForProfile(policy.ZipProfile))

		return err
	}

	return nil
}

// LimitsFor answers the zip limits of a kind's zip profile, the Go
// counterpart of the PHP UploadGuard::limitsFor: the limits the scorm, cmi5
// and courses-import-export services pass to the inspector and the
// extractor. An unknown kind answers the unknown-kind error the PHP check
// throws (the PHP limitsFor falls back to the "package" profile; the port
// answers the error so a typo cannot pass silently — see
// port/packages/uploads/deviations.md). The context is accepted for symmetry
// with the contracts.Uploads interface; the config is global, not
// tenant-bound.
func (g *Guard) LimitsFor(_ context.Context, kind string) (contracts.ZipLimits, error) {
	policy, ok := PolicyFor(kind)
	if !ok {
		return contracts.ZipLimits{}, fmt.Errorf("Unknown upload kind [%s].", kind)
	}

	// The PHP: config('ulams_uploads.policies.' . $kind . '.zip') ?: 'package'.
	profile := policy.ZipProfile
	if profile == "" {
		profile = "package"
	}

	return LimitsForProfile(profile), nil
}

// resolveUpload answers the local path and the name the file is checked
// under: a *web.Upload lives in a temporary file the framework keeps until
// the response is sent, a string is the path itself. An empty originalName
// answers the upload's client name or the path's base name, the PHP
// $originalName ??= ... line.
func resolveUpload(file any, originalName string) (string, string) {
	switch value := file.(type) {
	case *web.Upload:
		if value == nil {
			// A nil upload reads as a missing file; the PHP type system
			// rejects null, so the port degrades to the missing rejection
			// instead of dereferencing the nil pointer.
			return "", originalName
		}

		if originalName == "" {
			originalName = value.Name
		}

		return value.Path(), originalName

	case string:
		if originalName == "" {
			originalName = filepath.Base(value)
		}

		return value, originalName

	default:
		// The PHP check() only carries UploadedFile|string; anything else
		// reads as a missing file.
		return "", originalName
	}
}

// sniffMime answers the MIME type detected from the file's content, the PHP
// (new finfo(FILEINFO_MIME_TYPE))->file($path): the gabriel-vasile/mimetype
// detector the framework's web.Upload uses (web.Upload.ContentType), with
// the parameters ("; charset=...") cut the same way. An unreadable file
// answers the empty string, the PHP (string) false.
func sniffMime(path string) string {
	detected, err := mimetype.DetectFile(path)
	if err != nil {
		return ""
	}

	sniffed, _, _ := strings.Cut(detected.String(), ";")

	return sniffed
}

// human formats a byte count the way the PHP UploadGuard::human does:
// megabytes at or above 1 MiB, kilobytes below, rounded to one decimal and
// printed the way PHP prints a float (512.0 as "512", 1.5 as "1.5").
func human(bytes int64) string {
	var value float64
	unit := "KB"
	if bytes >= 1024*1024 {
		value = float64(bytes) / 1024 / 1024
		unit = "MB"
	} else {
		value = float64(bytes) / 1024
	}

	// PHP's round() rounds half away from zero, like math.Round.
	value = math.Round(value*10) / 10

	return strconv.FormatFloat(value, 'f', -1, 64) + " " + unit
}

// ucfirst upper-cases the first rune, the PHP ucfirst.
func ucfirst(text string) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return text
	}

	runes[0] = []rune(strings.ToUpper(string(runes[0])))[0]

	return string(runes)
}

// dottedList renders the extensions the way the PHP wrong_type message does:
// ".zip, .md, .markdown".
func dottedList(extensions []string) string {
	dotted := make([]string, len(extensions))
	for i, extension := range extensions {
		dotted[i] = "." + extension
	}

	return strings.Join(dotted, ", ")
}