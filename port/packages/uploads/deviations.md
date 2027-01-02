# Deviations: api-go/uploads

Deliberate differences between the Go port (`api-go/uploads/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 101801 (the zip-hardening core); later
uploads tasks append to this file.

## Parity

The reason codes (`invalid_archive`, `zip_slip`, `absolute_path`,
`invalid_name`, `symlink`, `duplicate_entry`, `too_many_entries`, `zip_bomb`,
`too_large`, `wrong_type`, `infected`, `scan_failed`, `storage_error`), the
author-safe messages, the limit defaults (5000 entries, 2 GiB total
uncompressed, 1 GiB per entry, ratio 200), the `course-import` leading-slash
profile, the entry order, the written-path list and the cleanup behaviour
match the PHP `ZipInspector`, `SafeExtractor` and `UploadRejected`. The
package has no jobs, queued listeners or `afterResponse` dispatches, so there
is nothing to classify as durable or in-process.

## 1. The zip library is the Go standard library

- **PHP** — `ZipArchive` (ext-zip), with `getExternalAttributesIndex` for the
  symlink check (`api/packages/uploads/src/Zip/ZipInspector.php`).
- **Go** — the standard library `archive/zip` (no third-party zip
  dependency). Symlink detection maps to `zip.FileHeader.Mode()`: the
  standard library decodes the Unix external attributes (`CreatorVersion >>
  8 == 3`, the high mode bits of `ExternalAttrs`) into `fs.FileMode`, so the
  PHP check `OPSYS_UNIX && ((attr >> 16) & 0xF000) === 0xA000` becomes
  `f.Mode()&os.ModeSymlink != 0`.
- **Why** — `archive/zip` exposes everything the inspector needs: the entry
  names, `UncompressedSize64`, `CompressedSize64`, the external attributes
  through `Mode()`, and streaming reads. The fixture writes the same symlink
  bits the PHP `setExternalAttributesName(OPSYS_UNIX, 0120777 << 16)` writes
  (`FileHeader.SetMode(os.ModeSymlink | 0o777)`).

## 2. The extractor counts real bytes through OpenRaw, not File.Open

- **PHP** — `SafeExtractor::extractToDisk` streams each entry through
  `ZipArchive::getStreamIndex`, which delivers the archive's real data even
  when the central directory lies about the sizes; the counting read catches
  the lie (`$bytes > $entry->size` → `zip_bomb`).
- **Go** — `uploads.openEntryData` reads through `zip.File.OpenRaw` (the raw
  stored bytes, bounded by the central directory's compressed size) and
  inflates deflate entries with `compress/flate`. The standard library's
  `File.Open` instead cuts the stream off at the declared uncompressed size
  (`checksumReader` fails with `ErrFormat` once more bytes arrive), so a
  forged central directory could hide the excess; `OpenRaw` delivers the real
  bytes and the port's `entryCounter` applies the PHP checks
  (`bytes > declared`, `bytes > maxEntrySize`, `total > maxUncompressed`).
- **Why** — this keeps the PHP behaviour: a lying central directory cannot
  pass the limits. The trade-off: the extraction does not verify the entry's
  CRC-32 (`File.Open` does, `getStreamIndex` does not — the PHP reference
  reads the stream without checking it either). Only the `Store` and
  `Deflate` methods are supported (the standard library's default
  decompressors); any other method answers `invalid_archive`.

## 3. The forged-zip fixture replaces the lying-inspector test

- **PHP** — `SafeExtractorTest::testCountsRealBytesWhenTheCentralDirectoryLiesAndCleansUp`
  forges the *inspector* (an anonymous subclass reports every entry as 5
  bytes) over an honest archive.
- **Go** — `tests.MakeLyingZip` forges the *archive*: `b.txt` holds 64 KiB but
  its central directory record declares 5 uncompressed bytes (the bytes are
  patched after `archive/zip` writes the archive, because the writer always
  records the real sizes). The extraction counts the real bytes and stops
  with `zip_bomb`, cleaning up the file written before it.
- **Why** — the Go extractor takes no inspector argument (the task's
  signature fixes it), and the forged archive tests the same protection one
  layer lower: the central directory itself lies. The PHP scenario (an
  inspector that believes forged headers) cannot arise in the port, because
  the inspector reads the same central directory the extractor does.

## 4. ErrInsecurePath is ignored and the reader is used

- **PHP** — `ZipArchive::open` accepts any name; `ZipInspector::normalise`
  rejects the hostile ones with the reason codes.
- **Go** — `zip.OpenReader`/`zip.NewReader` answer `zip.ErrInsecurePath` (and
  still return the reader) when an entry name is not local (`..`, absolute
  paths, backslashes). `uploads.openZip` ignores that error and inspects the
  archive anyway, so the hostile names reach `Normalise` and are rejected
  with the PHP reason codes (`zip_slip`, `absolute_path`).
- **Why** — the standard library's rejection would replace the PHP reason
  codes with a generic format error; the inspector's own checks are the
  reference behaviour.

## 5. printable() truncates by runes, not display width

- **PHP** — `ZipInspector::printable` truncates with `mb_strimwidth(..., 0,
  120, '…')`, which measures display width (a CJK rune counts as two).
- **Go** — `uploads.printable` truncates to 120 runes plus the ellipsis.
- **Why** — the truncation only guards the log and error messages against a
  hostile name; the rune count is close enough and keeps the port free of a
  width table.

## Not yet ported

- **`ZipLimits::fromConfig`** (task 101802) — the PHP reads
  `ulams_uploads.zip.<profile>` from the config; the Go config loader lives in
  task 101802. Until then `uploads.DefaultLimits()` answers the PHP defaults
  and a nil `*contracts.ZipLimits` in the extractor falls back to them (the
  PHP `?ZipLimits $limits = null` falls back to `ZipLimits::fromConfig()`).
- **The `contracts.Uploads` interface** (task 101802) — added there together
  with the guard and the `contracts.Provide` call.
- **Swagger/OpenAPI annotations** — the port has no OpenAPI layer yet; the
  uploads endpoints (task 101805) will record their operationIds for a future
  OpenAPI task.