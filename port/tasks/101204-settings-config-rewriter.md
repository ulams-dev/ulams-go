needs: 101203
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the config file rewriter infrastructure
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the config-file-rewriter infrastructure: `ConfigRepositoryExtension`,
`ConfigRewriter` and `FileRewriter` (the vendored
daftspunk/laravel-config-writer logic), and wire them into the app's config
repository so `AdministrableConfigService::storeConfig()` can persist to
published PHP config files when `ulams_settings.use_database` is false.
This is file processing — its own task per the size rules.

## Third-party library

`daftspunk/laravel-config-writer` is not a composer dependency here;
`ConfigRewriter\FileRewriter` is a vendored copy (its docblock links the
GitHub repo). Pure PHP regex rewriting, no other deps. There is no Go
equivalent library: port the regex rewriting directly in Go (regexp is in the
standard library). Record in `port/DEPENDENCIES.md` that the vendored
daftspunk/laravel-config-writer logic is ported in-house (no Go dependency,
MIT licence of the original). If the Go framework's config package already
supports runtime file writing, use it instead and record the difference.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/src/ConfigRewriter/ConfigRepositoryExtension.php` (46)
- `api/packages/settings/src/ConfigRewriter/ConfigRewriter.php` (70)
- `api/packages/settings/src/ConfigRewriter/FileRewriter.php` (205)
- `api/packages/settings/tests/Feature/ConfigServiceTest.php` (253) — port
  the file-writing tests: test_store_to_files (lines 69–146),
  test_config_rewriter_exception_on_missing_key (240–246),
  test_file_rewriter_exception_on_missing_key (247–253). The other six tests
  were ported in 101203.

About 574 lines in total.

## What the rewriter does

- `ConfigRepositoryExtension` extends `Illuminate\Config\Repository` and
  overrides `write()` to persist a config value to its file (instead of only
  the runtime array).
- `ConfigRewriter` locates and rewrites a key in a config file.
- `FileRewriter` (vendored daftspunk/laravel-config-writer) does regex-based
  value replacement preserving comments.

The service provider (101203) extends the app's `config` repository with
`ConfigRepositoryExtension`. In Go, read the framework config docs
(`.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh`) to find
whether the config package supports a writable repository or runtime file
rewriting; if it does, wire the rewriter through it; if it does not, implement
the file rewriting as a package helper that `storeConfig()` calls when
`use_database` is false, and record the difference.

## Go files to create

- `api-go/settings/config_rewriter.go` — the ConfigRewriter and FileRewriter
  port (regex-based value replacement preserving comments), and the
  ConfigRepositoryExtension equivalent (or the wiring decision above).
- `api-go/settings/config_rewriter_test.go` — port test_store_to_files (writes
  real config files to a temp dir, asserts the file content changed and the
  runtime config reflects it), test_config_rewriter_exception_on_missing_key
  and test_file_rewriter_exception_on_missing_key (the rewriter answers an
  error for a key not in the file). Use `t.TempDir()` for the writable config
  path; the test must not depend on a running server.
- `api-go/settings/package.go` — wire the rewriter into the config repository
  in `Register` (per the decision above).

## Deviations to record

- The vendored daftspunk/laravel-config-writer logic is ported in-house in Go
  (regexp), no Go dependency; record in `port/DEPENDENCIES.md` with the MIT
  licence.
- Whether the Go framework's config package supports runtime file writing; if
  not, the rewriter is a package helper, not a config-repository extension.
- The `test_store_to_files` test writes real config files; the Go test uses a
  temp dir instead of the app's config path.