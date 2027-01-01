needs: 101702
gate: port/gates/go.sh files
mode: yolo
commit: feat(files): port the FileHelper, FileOrStringRule, enums and config
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `files` package's support code: the `FileHelper` static helper and
the `FileOrStringRule` validation rule that OTHER packages call, the two
enums, and the `files` config. Add the `contracts.Files` interface so the
unported packages (topic-types, courses, categories, stationary-events,
webinar, cart, consultations) can call the helper once they are ported.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/files/src/Helpers/FileHelper.php` (32) — `getFilePath($fileOrString, $destinationPath = '/')`: an `UploadedFile` is `storePubliclyAs` with the slugified name + original extension and its path returned; a string that exists on the default `Storage` is returned; else `null`. `getMimesRule()`: `'mimes:' . config('files.mimes')` or `null`.
- `api/packages/files/src/Rules/FileOrStringRule.php` (67) — accepts an `UploadedFile` validated against nested `$fileRules`, or a string that exists on `Storage` and (with `$pathPrefix`) starts with it; failure messages `'File not exist'` / `'Path must start with :pathPrefix'`.
- `api/packages/files/src/Enums/FilePermissionsEnum.php` (14) — `file_list`, `file_list_self`, `file_create`, `file_delete`, `file_update`.
- `api/packages/files/src/Enums/DirectoryNamesEnum.php` (13) — `avatars`, `course`, `webinar`, `stationary-events`.
- `api/packages/files/src/config/files.php` (7) — `files.mimes` (env `FILES_MIMES`, default `avi,mov,mp3,mp4,wmv,pdf,doc,docx,ppt,png,jpg,jpeg,gif,webp,svg,xlsx,zip`), `files.max_size_kb` (env `FILES_MAX_SIZE_MB`, default 512, × 1024).
- `api/packages/files/tests/Helpers/FileHelperTest.php` (33) — the `getFilePath` test.
- `api/packages/files/tests/Rules/FileOrStringRuleTest.php` (36) — the file-branch and path-prefix-branch tests.

About 133 lines of source plus 69 lines of test.

## Go files to create or change

- `api-go/files/helpers.go` — `GetFilePath(ctx, fileOrString, destinationPath)`
  and `GetMimesRule(ctx)` as functions taking `context.Context`. The disk is
  `tenancy.Disk(ctx)`. Record in `port/DEPENDENCIES.md` that NO new Go module
  is needed: the framework's storage (`tenancy.Disk`, `storage.From`) and the
  tenancy package's S3 support replace `league/flysystem` and
  `flysystem-aws-s3-v3`; if that is already true, say so instead of adding a
  row.
- `api-go/files/rules.go` — the file-or-string validation rule as a
  `rule.Rule` (check the framework's custom-rule docs), with the PHP failure
  messages. It validates an uploaded file against nested rules or an existing
  storage path with an optional prefix.
- `api-go/files/permissions.go` — the permission and directory-name
  constants: `FilePermissions` (`file_list`, `file_list_self`, `file_create`,
  `file_delete`, `file_update`) and `DirectoryNames` (`avatars`, `course`,
  `webinar`, `stationary-events`). The five permission names are already
  declared with `permissions.Define` in 101701; reuse those constants.
- `api-go/files/config.go` — the `files.mimes` and `files.max_size_kb`
  config values, read from the environment the way the PHP config reads
  `FILES_MIMES` and `FILES_MAX_SIZE_MB` (check how an existing package reads
  its config; the settings package is the pattern).
- `api-go/contracts/contracts.go` — add the `Files` interface, named after
  the providing package, with only the method a caller really needs:
  `StorePublicly(ctx context.Context, file *web.Upload, dir string)
  (string, error)` — the `GetFilePath` upload branch. Document it and every
  method per `port/CONTRACTS.md`. The files package provides the
  implementation with `contracts.Provide[contracts.Files]` in its `Register`.
  No ported package consumes it yet; the unported ones will.
- `api-go/files/helpers_test.go`, `api-go/files/rules_test.go` — the tests
  below.

## Routes, tables, JSON

No routes, no tables, no response JSON in this task. The config values feed
the upload validation of 101705 (`mimes:` and `max:` rules).

## Tests

Port `tests/Helpers/FileHelperTest.php` (1 method) and
`tests/Rules/FileOrStringRuleTest.php` (2 methods):

- `GetFilePath` stores an uploaded file with the slugified name + extension
  and returns the path; returns an existing string path; returns `nil` for a
  missing string.
- The rule accepts a valid upload and a valid existing path; rejects a
  missing file (`File not exist`) and a path outside the prefix (`Path must
  start with ...`).

Use `laraveltest.FakeDisk` for the storage (notes §8).

## Deviations to record (append to port/packages/files/deviations.md)

- The PHP enums extend `Ulams\Core\Enums\BasicEnum`; the Go port uses plain
  string constants.
- The `FileOrStringRule` is an `Illuminate\Contracts\Validation\Rule`; the Go
  port is a `rule.Rule`.
- The `contracts.Files` interface is added ahead of any consumer; record that
  no ported package calls it yet.
- Any difference in the slugified-filename behaviour or the failure messages.