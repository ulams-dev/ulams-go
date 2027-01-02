needs: 101801 101802 101803 101804 101805
gate: port/gates/go.sh && port/gates/file.sh port/packages/uploads/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(uploads): review the ported uploads package
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review task for the `uploads` package: compare `api-go/uploads/` with
`port/packages/uploads/inventory.md` route by route, service method by service
method and test by test, list what is missing, fix small gaps yourself, and
write `port/packages/uploads/review.md`.

## What to check

- The one route exists with the same path, verb and (absence of) middleware and
  permission check as the inventory's route table: GET `api/content/{path}`
  (path `.*`, name `ulams.content-file`), no auth, no policy, with the
  in-controller `X-Ulams-Content-Origin: 1` gate.
- The service surface matches the inventory: `UploadGuard::check` and
  `limitsFor`, `SafeUpload` (as the `contracts.Uploads.Check` call), the
  `VirusScannerContract` with `NullScanner` and `ClamdScanner`, `ZipInspector`
  (`inspect`, `inspectOpen`, `normalise`), `SafeExtractor` (`extractToDisk`,
  `extractToDirectory`), `ZipLimits`, `ZipEntry`, `UploadRejected` with every
  reason code (`invalid_archive`, `zip_slip`, `absolute_path`, `invalid_name`,
  `symlink`, `duplicate_entry`, `too_many_entries`, `zip_bomb`, `too_large`,
  `wrong_type`, `infected`, `scan_failed`, `storage_error`),
  `ActiveContentSafeS3Adapter` hardening, and `ContentHeaderProvider`.
- The config: every `ulams_uploads` key and environment variable from the
  inventory's env table is read with the same default, and the per-kind
  extension/MIME lists and the fixed lists (`attachment_extensions`,
  `package_prefixes`, `content_disks`, `content_headers`) match.
- The `contracts.Uploads` interface carries the methods the unported packages
  (scorm, cmi5, courses-import-export, interactive, liascript, course-builder)
  call, and the uploads package provides it with `contracts.Provide`.
- The tests: the 28 PHPUnit test methods across the six test files are ported
  (ZipInspectorTest 9/10 executions, SafeExtractorTest 5, UploadGuardTest 7,
  ClamdScannerTest 4, ActiveContentSafeS3AdapterTest 4, ContentFileTest 3), plus
  the two-tenant isolation test for the content route.
- `port/packages/uploads/deviations.md` exists and records every deliberate
  difference (the `archive/zip` choice, the deferred `fromConfig` and
  `contracts.Uploads`, the `SafeUpload`-becomes-a-Check-call decision, the
  MIME-sniffing library, the clamd `stream_socket_pair` fake, the S3
  driver-extension mechanism, the content-origin fallback collapse, the
  prefix→disk env mapping, the single-slot `ContentHeaderProvider` limitation).
- `port/DEPENDENCIES.md` records any new direct dependency (for example
  `gabriel-vasile/mimetype`) with its licence.

## What to do

- Fix small gaps yourself (about 150 lines of Go in total).
- For larger gaps, write follow-up task files
  `port/tasks/10189N-uploads-<slug>.md` (N from 0 to 8, the same format and
  size rules as the other task files, `needs:` 101899), list them in
  `review.md`, and still end with `REVIEW-COMPLETE`.
- Write `port/packages/uploads/review.md`: the route-by-route and
  test-by-test comparison, what is missing, what you fixed, the follow-up
  tasks, and end the file with the line `REVIEW-COMPLETE`.
- Run the gate: `port/gates/go.sh && port/gates/file.sh
  port/packages/uploads/review.md REVIEW-COMPLETE`.