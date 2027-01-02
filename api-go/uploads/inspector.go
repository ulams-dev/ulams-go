package uploads

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"app/contracts"
)

// ratioMinSize is the Go counterpart of the PHP ZipInspector::RATIO_MIN_SIZE:
// the ratio checks only apply to entries larger than this; small files can
// compress very well.
const ratioMinSize int64 = 1024 * 1024

// Inspect opens the zip at zipPath read-only and inspects it against the
// limits, the Go counterpart of the PHP ZipInspector::inspect
// (api/packages/uploads/src/Zip/ZipInspector.php). It answers the entries in
// archive order, directories included, or a contracts.UploadRejected naming
// the first hostile thing the archive holds. The sizes checked here come from
// the central directory, which an attacker controls; ExtractToDisk counts the
// real bytes again while it extracts.
func Inspect(ctx context.Context, zipPath string, limits contracts.ZipLimits) ([]contracts.ZipEntry, error) {
	zr, err := openZip(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	return InspectOpen(ctx, &zr.Reader, limits)
}

// InspectOpen inspects an already-open archive, the Go counterpart of the PHP
// ZipInspector::inspectOpen.
func InspectOpen(ctx context.Context, zr *zip.Reader, limits contracts.ZipLimits) ([]contracts.ZipEntry, error) {
	if int64(len(zr.File)) > limits.MaxEntries {
		return nil, contracts.NewUploadRejected("too_many_entries",
			fmt.Sprintf("The archive has %d entries; the limit is %d.", len(zr.File), limits.MaxEntries))
	}

	entries := make([]contracts.ZipEntry, 0, len(zr.File))
	seen := map[string]bool{}
	var total int64

	for i, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		name := f.Name

		// The PHP checks the external attributes for the Unix symlink bit
		// (OPSYS_UNIX and 0xA000 in the high mode bits); the standard
		// library exposes the same bit through FileHeader.Mode().
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, contracts.NewUploadRejected("symlink",
				fmt.Sprintf("The archive contains a symbolic link (%s).", printable(name)))
		}

		// The course-import profile strips a leading "/" from every entry:
		// course exports made before the exporter was fixed wrote every
		// entry with a leading slash.
		raw := name
		if limits.StripLeadingSlash {
			raw = strings.TrimLeft(name, "/")
		}

		path, err := Normalise(raw)
		if err != nil {
			return nil, err
		}
		if path == "" {
			continue
		}

		isDirectory := strings.HasSuffix(name, "/")
		key := "f:" + path
		if isDirectory {
			key = "d:" + path
		}
		if seen[key] {
			return nil, contracts.NewUploadRejected("duplicate_entry",
				fmt.Sprintf(`The archive contains "%s" twice.`, printable(path)))
		}
		seen[key] = true

		size := int64(f.UncompressedSize64)
		compressed := int64(f.CompressedSize64)

		if !isDirectory {
			if size > limits.MaxEntrySize {
				return nil, contracts.NewUploadRejected("zip_bomb",
					fmt.Sprintf(`"%s" is larger than the per-file limit.`, printable(path)))
			}
			if size > ratioMinSize && (compressed == 0 || float64(size)/float64(compressed) > float64(limits.MaxRatio)) {
				return nil, contracts.NewUploadRejected("zip_bomb",
					fmt.Sprintf(`"%s" has a suspicious compression ratio.`, printable(path)))
			}
			total += size
			if total > limits.MaxUncompressed {
				return nil, contracts.NewUploadRejected("zip_bomb",
					"The archive expands beyond the allowed size.")
			}
		}

		entries = append(entries, contracts.ZipEntry{
			Index:          i,
			Name:           name,
			Path:           path,
			IsDirectory:    isDirectory,
			Size:           size,
			CompressedSize: compressed,
		})
	}

	return entries, nil
}

// openZip opens the zip at zipPath read-only, the PHP ZipArchive::open with
// ZipArchive::RDONLY. Any failure — a missing file, a file that is not a zip —
// answers the invalid_archive rejection.
//
// The standard library rejects archives whose entry names are not local (..,
// absolute paths, backslashes) with ErrInsecurePath and still returns the
// reader; the inspector's own checks reject those names with the PHP reason
// codes, so the error is ignored here and the reader is used.
func openZip(zipPath string) (*zip.ReadCloser, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		if errors.Is(err, zip.ErrInsecurePath) && zr != nil {
			return zr, nil
		}

		return nil, contracts.NewUploadRejected("invalid_archive",
			"The file is not a readable zip archive.")
	}

	return zr, nil
}