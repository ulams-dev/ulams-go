package uploads

import (
	"archive/zip"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/storage"

	"app/contracts"
)

// ExtractToDisk is the Go counterpart of the PHP SafeExtractor::extractToDisk
// (api/packages/uploads/src/Zip/SafeExtractor.php): it extracts an archive
// entry by entry under prefix/, never calling a bulk extract. Every entry is
// inspected first (InspectOpen); while copying, the real number of bytes is
// counted, so a central directory that lies about sizes cannot get past the
// limits. On any failure the files written so far are removed. It answers the
// written paths, relative to the disk root. A nil limits answers the PHP
// defaults until the config loader arrives in task 101802.
func ExtractToDisk(ctx context.Context, zipPath string, disk *storage.Disk, prefix string, limits *contracts.ZipLimits) ([]string, error) {
	if limits == nil {
		defaults := DefaultLimits()
		limits = &defaults
	}

	// The PHP trims the prefix: backslashes become forward slashes and the
	// leading and trailing slashes are removed.
	prefix = strings.Trim(strings.ReplaceAll(prefix, "\\", "/"), "/")

	zr, err := openZip(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	entries, err := InspectOpen(ctx, &zr.Reader, *limits)
	if err != nil {
		return nil, err
	}

	written := []string{}
	total := int64(0)

	for _, entry := range entries {
		target := entry.Path
		if prefix != "" {
			target = prefix + "/" + entry.Path
		}
		if entry.IsDirectory {
			continue
		}

		if err := writeEntry(ctx, &zr.Reader, entry, disk, target, limits, &total); err != nil {
			cleanup(ctx, disk, written)
			return nil, err
		}

		written = append(written, target)
	}

	return written, nil
}

// ExtractToDirectory is the Go counterpart of the PHP
// SafeExtractor::extractToDirectory: it extracts into a local directory
// (created if missing) and answers the written paths, relative to the
// directory.
func ExtractToDirectory(ctx context.Context, zipPath, directory string, limits *contracts.ZipLimits) ([]string, error) {
	if err := os.MkdirAll(directory, 0o775); err != nil {
		return nil, contracts.NewUploadRejected("storage_error",
			"The extraction directory could not be created.")
	}

	disk, err := storage.Build(ctx, config.LocalDisk{Root: directory})
	if err != nil {
		return nil, contracts.NewUploadRejected("storage_error",
			"The extraction directory could not be created.")
	}

	return ExtractToDisk(ctx, zipPath, disk, "", limits)
}

// writeEntry streams one entry to the disk, counting the real bytes, the PHP
// SafeExtractor's per-entry copy. The local disk driver writes through a
// temporary file and renames it into place, so a failed entry leaves no
// partial file behind.
func writeEntry(ctx context.Context, zr *zip.Reader, entry contracts.ZipEntry, disk *storage.Disk, target string, limits *contracts.ZipLimits, total *int64) error {
	source, err := openEntryData(zr.File[entry.Index])
	if err != nil {
		return contracts.NewUploadRejected("invalid_archive",
			fmt.Sprintf(`"%s" cannot be read from the archive.`, entry.Path))
	}
	defer source.Close()

	counter := &entryCounter{r: source, declared: entry.Size, limits: limits, total: total}

	if err := disk.WriteStream(ctx, target, counter); err != nil {
		var rejected *contracts.UploadRejected
		if errors.As(err, &rejected) {
			return rejected
		}
		if counter.readErr != nil {
			return contracts.NewUploadRejected("invalid_archive",
				fmt.Sprintf(`"%s" cannot be read from the archive.`, entry.Path))
		}

		return contracts.NewUploadRejected("storage_error",
			fmt.Sprintf(`"%s" could not be stored.`, entry.Path))
	}

	return nil
}

// entryCounter counts the real bytes of one entry while it streams to the
// disk, the PHP SafeExtractor's counting read: it fails with a zip_bomb
// rejection when the entry grows past its declared size, the per-file limit
// or the total limit, and remembers a read error from the archive.
type entryCounter struct {
	r        io.Reader
	declared int64
	limits   *contracts.ZipLimits
	total    *int64
	seen     int64
	readErr  error
}

func (c *entryCounter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		c.readErr = err
	}

	c.seen += int64(n)
	*c.total += int64(n)

	if c.seen > c.declared || c.seen > c.limits.MaxEntrySize || *c.total > c.limits.MaxUncompressed {
		return n, contracts.NewUploadRejected("zip_bomb",
			"The archive expands beyond its declared or allowed size.")
	}

	return n, err
}

// openEntryData opens the real data of an entry: the raw bytes of a stored
// entry, the inflated stream of a deflate entry. The extractor reads the real
// bytes rather than the central directory's claim, the way the PHP
// ZipArchive::getStreamIndex streams the archive data; the standard library's
// File.Open would instead cut the stream off at the declared uncompressed
// size, which a forged central directory could exploit.
func openEntryData(f *zip.File) (io.ReadCloser, error) {
	raw, err := f.OpenRaw()
	if err != nil {
		return nil, err
	}

	switch f.Method {
	case zip.Store:
		return io.NopCloser(raw), nil
	case zip.Deflate:
		return flate.NewReader(raw), nil
	default:
		return nil, fmt.Errorf("zip: unsupported compression method %d", f.Method)
	}
}

// cleanup removes the files already written, best effort, the PHP
// SafeExtractor::cleanup.
func cleanup(ctx context.Context, disk *storage.Disk, paths []string) {
	for _, path := range paths {
		_ = disk.Delete(ctx, path)
	}
}