package core

// The local-path storage helper (api/packages/core/src/Storage/LocalCopy.php):
// it gives a library that needs a file path (a PDF parser, getimagesize,
// ZipArchive, an image optimiser) a path to an object that may live on S3.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"go.laravel.com/storage"

	"app/tenancy"
)

// LocalCopy is the Go port of LocalCopy::with. On a local disk the callback
// gets the file's own path and nothing is copied. On any other disk the
// object is streamed to a temporary file, the callback runs, and the file is
// removed afterwards, also when the callback errors. Storage's Path on an S3
// disk is only the object key, not a place on the machine, so it is not a
// way to open a file.
//
// The disk is the tenant's: tenancy.Disk(ctx) — an S3 disk for the tenant's
// bucket when the platform has S3 configured, a local directory otherwise.
// The local detection is the disk's own: Path answers an error matching
// errors.ErrUnsupported on a non-local disk, the Go counterpart of the PHP
// LocalFilesystemAdapter check.
//
// extension is the extension of the temporary file, for libraries that sniff
// it; empty derives it from the object's own extension. The PHP distinguishes
// a null extension (derive) from an empty one (none); the Go port treats an
// empty string as "derive" (port/packages/core/deviations.md).
func LocalCopy[T any](ctx context.Context, objectPath string, fn func(localPath string) (T, error), extension string) (T, error) {
	disk, err := tenancy.Disk(ctx)
	if err != nil {
		var zero T

		return zero, err
	}

	return LocalCopyOnDisk(ctx, disk, objectPath, fn, extension)
}

// LocalCopyOnDisk is LocalCopy on an explicit disk, the PHP LocalCopy::with
// with its $disk argument.
func LocalCopyOnDisk[T any](ctx context.Context, disk *storage.Disk, objectPath string, fn func(localPath string) (T, error), extension string) (T, error) {
	exists, err := disk.Exists(ctx, objectPath)
	if err != nil {
		var zero T

		return zero, err
	}
	if !exists {
		var zero T

		return zero, fmt.Errorf("%s: %w", objectPath, fs.ErrNotExist)
	}

	// A local disk hands out the file's own path; nothing is copied.
	localPath, err := disk.Path(ctx, objectPath)
	switch {
	case err == nil:
		return fn(localPath)
	case !errors.Is(err, errors.ErrUnsupported):
		var zero T

		return zero, err
	}

	// A non-local disk streams the object to a temporary file.
	stream, err := disk.ReadStream(ctx, objectPath)
	if err != nil {
		var zero T

		return zero, err
	}
	defer stream.Close()

	return copyToTemp(stream, objectPath, extension, fn)
}

// copyToTemp streams r to a temporary file named after objectPath's
// extension (or the forced one), runs fn with its path and removes the file
// afterwards, also when fn errors — the PHP LocalCopy::with's finally block.
func copyToTemp[T any](r io.Reader, objectPath, extension string, fn func(localPath string) (T, error)) (T, error) {
	temporary, err := os.CreateTemp("", "ulams-copy-*")
	if err != nil {
		var zero T

		return zero, fmt.Errorf("could not create a temporary file: %w", err)
	}
	temporaryName := temporary.Name()
	temporary.Close()

	target := temporaryName
	if ext := sanitizeExtension(cmpOr(extension, pathExtension(objectPath))); ext != "" {
		target = temporaryName + "." + ext
	}

	defer func() {
		os.Remove(target)
		if target != temporaryName {
			os.Remove(temporaryName)
		}
	}()

	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		var zero T

		return zero, fmt.Errorf("could not copy %s to a temporary file: %w", objectPath, err)
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()

		var zero T

		return zero, fmt.Errorf("could not copy %s to a temporary file: %w", objectPath, err)
	}
	if err := out.Close(); err != nil {
		var zero T

		return zero, fmt.Errorf("could not copy %s to a temporary file: %w", objectPath, err)
	}

	return fn(target)
}

// IsLocalDisk reports whether disk keeps its files on the local filesystem,
// the PHP LocalCopy::isLocal: the Go detection asks the disk for a path and
// reads the errors.ErrUnsupported answer of a non-local disk.
func IsLocalDisk(ctx context.Context, disk *storage.Disk) (bool, error) {
	_, err := disk.Path(ctx, "")
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, errors.ErrUnsupported):
		return false, nil
	default:
		return false, err
	}
}

// pathExtension answers the object's extension without its dot, the PHP
// pathinfo($path, PATHINFO_EXTENSION).
func pathExtension(objectPath string) string {
	return strings.TrimPrefix(path.Ext(objectPath), ".")
}

// sanitizeExtension keeps the characters the PHP preg_replace
// ('/[^A-Za-z0-9]/', '', $extension) keeps.
func sanitizeExtension(extension string) string {
	var out strings.Builder
	for _, r := range extension {
		if 'A' <= r && r <= 'Z' || 'a' <= r && r <= 'z' || '0' <= r && r <= '9' {
			out.WriteRune(r)
		}
	}

	return out.String()
}

// cmpOr answers the first non-empty string.
func cmpOr(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}