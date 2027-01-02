package uploads

import (
	"context"

	"go.laravel.com/storage"
	"go.laravel.com/web"

	"app/contracts"
)

// uploadsService provides the contracts.Uploads interface: the upload guard
// and the zip inspector and extractor behind the contract, so the consumer
// packages (scorm, cmi5, courses-import-export, interactive, course-builder,
// liascript) can check uploads and handle archives without importing
// app/uploads. The package registers it in its Register with
// contracts.Provide; the consumers read it back with contracts.Use.
type uploadsService struct{}

// Check implements contracts.Uploads: it validates the upload against the
// policy of its kind through the package guard.
func (uploadsService) Check(ctx context.Context, file *web.Upload, kind, originalName string) error {
	return guard.Check(ctx, file, kind, originalName)
}

// LimitsFor implements contracts.Uploads: it answers the zip limits of a
// kind's zip profile through the package guard.
func (uploadsService) LimitsFor(ctx context.Context, kind string) (contracts.ZipLimits, error) {
	return guard.LimitsFor(ctx, kind)
}

// Inspect implements contracts.Uploads: it inspects the zip through the
// package's inspector (task 101801).
func (uploadsService) Inspect(ctx context.Context, zipPath string, limits contracts.ZipLimits) ([]contracts.ZipEntry, error) {
	return Inspect(ctx, zipPath, limits)
}

// ExtractToDisk implements contracts.Uploads: it extracts the zip through
// the package's safe extractor (task 101801).
func (uploadsService) ExtractToDisk(ctx context.Context, zipPath string, disk *storage.Disk, prefix string, limits *contracts.ZipLimits) ([]string, error) {
	return ExtractToDisk(ctx, zipPath, disk, prefix, limits)
}

// ExtractToDirectory implements contracts.Uploads: it extracts the zip into
// a local directory through the package's safe extractor (task 101801).
func (uploadsService) ExtractToDirectory(ctx context.Context, zipPath, directory string, limits *contracts.ZipLimits) ([]string, error) {
	return ExtractToDirectory(ctx, zipPath, directory, limits)
}