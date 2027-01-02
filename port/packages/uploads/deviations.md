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

- **Swagger/OpenAPI annotations** — the port has no OpenAPI layer yet; the
  uploads endpoints (task 101805) will record their operationIds for a future
  OpenAPI task.

## Task 101802: the upload guard, the config and the contracts provider

## 6. The SafeUpload rule is a contracts.Uploads.Check call in each consumer

- **PHP** — `Ulams\Uploads\Rules\SafeUpload` is a `ValidationRule` the
  consumer FormRequests import and use
  (`'zip' => ['required', 'file', new SafeUpload('scorm')]`); it resolves the
  `UploadGuard` from the container and fails validation with the rejection
  message (`api/packages/uploads/src/Rules/SafeUpload.php`).
- **Go** — a consumer package (scorm, cmi5, courses-import-export,
  interactive, course-builder, liascript) may not import `app/uploads` (the
  import rule, `port/CONTRACTS.md`), so it cannot use a rule type the uploads
  package exports. Each consumer writes a small validation rule of its own
  that reads the `contracts.Uploads` implementation with `contracts.Use` and
  calls its `Check` method, failing the field with the rejection message.
  `api-go/uploads/rules.go` carries the uploads package's own copy of the
  pattern (`uploads.SafeUpload`), which checks through the package guard
  directly; the file documents the consumer pattern.
- **Why** — the import rule forbids the cross-package import the PHP rule
  relies on; the contract is the only way across. The rule's behaviour (fail
  the field with the rejection message) is unchanged.

## 7. MIME sniffing uses gabriel-vasile/mimetype, not libmagic

- **PHP** — `new finfo(FILEINFO_MIME_TYPE)->file($path)` sniffs the content
  with libmagic (`api/packages/uploads/src/UploadGuard.php`).
- **Go** — `uploads.sniffMime` sniffs with `github.com/gabriel-vasile/
  mimetype` (`mimetype.DetectFile`), the detector the framework's own
  `web.Upload.ContentType` uses, cutting the parameters (`; charset=...`) the
  same way. The module is recorded in `port/DEPENDENCIES.md` (MIT).
- **Why** — the framework already carries the detector, so the port adds no
  new dependency tree and the sniffing matches what `web.Upload` reports.
  The trade-off: the mimetype database differs from libmagic's for some text
  types (for example a C or Java source file may sniff as `text/plain` where
  libmagic answers `text/x-c` / `text/x-java`), so the liascript policy's
  libmagic-specific MIME entries may not all be reachable. The policy lists
  keep the PHP values; the practical effect is that a few content types the
  PHP accepts by their libmagic type are accepted by the port only through a
  broader type (`text/plain`, `application/octet-stream` is not in the lists,
  so an unrecognised file is still rejected).

## 8. The guard takes *web.Upload or a path, not UploadedFile

- **PHP** — `UploadGuard::check(UploadedFile|string $file, ...)`; an
  `UploadedFile` contributes its real path and client name.
- **Go** — `Guard.Check(ctx, file any, kind, originalName string)` takes a
  `*web.Upload` (the framework upload, whose `Path()` is the temporary file
  and whose `Name` is the client name) or a `string` path (the base name is
  the default original name). The `contracts.Uploads.Check` signature carries
  `*web.Upload` only; the path branch serves the package's own callers.
- **Why** — `*web.Upload` is the framework's upload type (the
  `contracts.Files` interface carries it too); the string branch keeps the
  PHP `UploadedFile|string` union for files that already live on disk.

## 9. LimitsFor answers an error for an unknown kind

- **PHP** — `UploadGuard::limitsFor($kind)` reads
  `config('ulams_uploads.policies.' . $kind . '.zip') ?: 'package'`, so an
  unknown kind silently falls back to the `package` profile.
- **Go** — `Guard.LimitsFor` answers the unknown-kind error the PHP `check`
  throws (`Unknown upload kind [<kind>].`) for a kind the config does not
  carry, instead of falling back silently.
- **Why** — the Go contract is typed and the error return exists; a silent
  fallback would hide a configuration typo. The known kinds (scorm, cmi5,
  liascript, interactive, course-import) all carry a `zip` profile, so the
  fallback only ever mattered for a typo.

## 10. The config reads the process environment on every access

- **PHP** — `mergeConfigFrom` loads `config.php` once; `env()` reads the
  process environment at load time.
- **Go** — there are no config files; `api-go/uploads/config.go` reads the
  process environment on every accessor call (`os.LookupEnv` + the PHP
  defaults), the way `api-go/files/config.go` does. The application exports
  its `.env` at startup, so the values match PHP's `env()`.
- **Why** — the house pattern for a package config in the Go port; it also
  lets a test lower a limit with `t.Setenv` (the PHP test lowers
  `policies.scorm.max_size` through the container).

## 11. The SafeUpload rule copies a validation.File to a temporary path

- **PHP** — the rule receives an `UploadedFile`, which carries its real path.
- **Go** — through a request the framework wraps the upload in its own
  unexported `validation.File` adapter (`web.uploadFile`), which carries no
  path; `uploads.SafeUpload.Validate` copies the file to a temporary path and
  checks the path. A `*web.Upload` value (direct struct validation) is
  checked directly.
- **Why** — the guard needs a local path (the MIME sniff, the zip inspector
  and the virus scanner all read the file); the `validation.File` adapter is
  the only thing a rule sees through a request.

## Task 101803: the ClamdScanner

The INSTREAM wire protocol (`zINSTREAM\0`, 4-byte big-endian length-prefixed
chunks, zero-length terminator), the reply parsing (`stream: OK`,
`stream: <sig> FOUND`), the reason codes (`infected`, `scan_failed`), the
messages, the fail-closed/fail-open behaviour and the log lines match the
PHP `ClamdScanner`
(`api/packages/uploads/src/Scanning/ClamdScanner.php`).

## 12. The test fake is a real TCP listener, not a socket pair

- **PHP** — `ClamdScannerTest::socketPair` fakes clamd with
  `stream_socket_pair` (a connected UNIX socket pair); the reply is written
  up front.
- **Go** — `scanner_clamd_test.go` starts a real TCP listener on
  `127.0.0.1:0`; a goroutine accepts one connection, writes the reply and
  records the scanner's bytes until the scanner closes. The scanner is
  pointed at it through the injectable dial function.
- **Why** — the Go port dials with `net`, so the fake is a listener the dial
  function can reach; the wire bytes and the reply handling are asserted the
  same.

## 13. The connect closure is an injectable Dial field

- **PHP** — the constructor takes `?Closure $connect` returning a stream
  resource; the default closure dials `tcp://host:port` with the timeout.
- **Go** — `ClamdScanner` carries a `Dial func(ctx context.Context, network,
  address string) (net.Conn, error)` field with the `net.Dialer` signature;
  nil dials `Host:Port` with a `net.Dialer` bounded by the configured
  timeout. Tests set the field instead of passing a constructor argument.
- **Why** — Go has no optional constructor arguments; an exported function
  field is the idiomatic injection point and keeps the default dial in the
  type.

## 14. The timeout is one deadline over the exchange

- **PHP** — `stream_set_timeout($socket, $timeout)` bounds every read and
  write separately; the connect closure passes the timeout to
  `stream_socket_client`.
- **Go** — the dial uses a `net.Dialer` with the timeout, and the connection
  gets a single `SetDeadline` covering the whole INSTREAM exchange.
- **Why** — one deadline bounds the same operations (a hanging read or write
  fails the scan) with one mechanism; the difference only shows when the
  exchange takes longer than the timeout in total, which a healthy clamd
  never does.

## 15. The warnings go through slog, not the Log facade

- **PHP** — `Log::warning('[uploads] virus scan failed', [...])` and the two
  sibling warnings write to the configured log channel.
- **Go** — the same lines go through `slog.WarnContext(ctx, ...)` (the
  framework's logger, `port/LARAVEL-GO-NOTES.md` §8), carrying the request
  context; the fail-open test swaps the default slog handler to assert the
  warning.
- **Why** — the framework logs with `slog`; the channel and level come from
  `LOG_CHANNEL`/`LOG_LEVEL` the way the PHP facade's do.