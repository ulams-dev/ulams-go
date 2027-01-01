needs: 101605
gate: port/gates/go.sh translations
mode: yolo
commit: feat(translations): port the merge-permissions command and the translation loader
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `translations` package's console command and its database-backed
translation loading, and record how the package's config and language files
are replaced in Go. This is the last build task; the review is 101699.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/translations/src/Console/Command/MergeTranslationsOfPermissionsCommand.php` (90)
- `api/packages/translations/src/Translations/TranslationLoaderManager.php` (38)
- `api/packages/translations/config/config.php` (7)
- `api/packages/translations/config/translation-loader.php` (23)
- `api/packages/translations/resources/lang/en/permissions.php` (12)
- `api/packages/translations/resources/lang/pl/permissions.php` (12)

About 182 lines in total.

## The merge command (in-process)

`MergeTranslationsOfPermissionsCommand` is a synchronous artisan command
(`translations:merge-permissions`): it reads the `permissions` translations
of every registered translation namespace and merges them into per-language
PHP files under `ulams_translations.lang_path`. It is **in-process** (no
queue, no `ShouldQueue`, no `afterResponse`); classify it so in
`port/packages/translations/deviations.md`.

In Go the language files are already converted: `go run . lang:convert`
(`api-go/commands/lang.go`, which calls `compat.ConvertLang`) turns
`api/resources/lang` and every `api/packages/*/resources/lang` into the flat
`api-go/lang/<locale>.json` files `compat.T` reads — the six
`permissions.translation_*` keys are already there. So the Go command is a
thin wrapper that regenerates those files.

Port it as `api-go/translations/commands.go`:

- A command type with `Name() string` (`translations:merge-permissions`),
  `Description() string` and `Run(ctx context.Context, c *console.Console)
  error` (notes §9), listed in the package's `Register` (`app.Commands` or
  `commands.All`).
- `Run` regenerates the merged permission keys into the lang directory:
  reuse `compat.ConvertLang` (or `compat.ParseLangPHP` over the packages'
  `permissions.php` files) so every permission label from every package lands
  in `api-go/lang/<locale>.json`. Read the lang directory from
  `compat.LangDir()`. Decide and record whether the command is a full
  `lang:convert` run or a permissions-only merge; either is acceptable as long
  as the six translation permission keys end up in the lang files.

## The translation loader (the decision of this task)

`TranslationLoaderManager::load` overrides Spatie's loader to strip the locale
region (`pl-PL` → `pl`), load the file translations, merge the database
translations from `language_lines` (`array_replace_recursive`, database wins)
and fall back gracefully when the table is absent. In Go this behaviour is
already the `Retrieve` resolver from task 101602 (it strips the region via
`compat.Locale`, reads `language_lines`, and prefers a database translation
over a file translation). Do not build a second loader; port the two PHPUnit
loader tests against the `Retrieve` resolver and a direct `language_lines`
lookup, and record that the Spatie `TranslationLoaderManager` is replaced by
the resolver.

## Config and language files (record, do not port as config)

- `ulams_translations.lang_path` → the compat lang directory
  (`compat.LangDir()`, the `LANG_PATH` env).
- `ulams_translations.languages` (default `['en', 'pl']`) and
  `ulams_translations.permission_translation_file_name` (`permissions`) →
  only the merge command used them; the Go command reads `compat.LangDir()`.
- `translation-loader.translation_loaders`, `.model`, `.translation_manager`
  → Spatie-specific; replaced by the direct `language_lines` query in the
  resolver. There is no Go config counterpart.
- `resources/lang/{en,pl}/permissions.php` → reach the Go app through
  `lang:convert` (the flat `permissions.*` keys in `api-go/lang/<locale>.json`),
  not through the package.

Record all of this in `port/packages/translations/deviations.md`. If the
merge command needs a third-party Go library, name it in
`port/DEPENDENCIES.md` with its licence; the expected outcome is no new
dependency (the standard library and `compat` suffice).

## Go files to create or change

- `api-go/translations/commands.go` — the `translations:merge-permissions`
  command.
- `api-go/translations/package.go` — register the command in `Register`.
- `api-go/translations/commands_test.go` — the command test.
- `api-go/translations/loader_test.go` — the two loader tests.

## Tests

Port the PHPUnit tests below into Go tests (the skill §4):

- `api/packages/translations/tests/Command/MergeTranslationsOfPermissionsCommandTest.php`
  (28, 1 method) — run the command (`client.Command("translations:merge-permissions")`),
  then assert every configured language's lang file holds all six
  `translation_*` permission keys.
- `api/packages/translations/tests/TranslationLoader/TranslationLoaderTest.php`
  (38, 1 method) — create a `language_lines` row (group `validation`, key
  `attributes.last_name`, text `{en: "last name", pl: "nazwisko"}`), resolve
  `validation.attributes.last_name` in `en` and in `pl`, and assert the
  database value comes back.
- `api/packages/translations/tests/TranslationManager/TranslationManagerTest.php`
  (53, 1 method) — a file translation plus a `pl-PL` locale: the region is
  stripped and the file translation is used. Port it as a test that the
  resolver / `compat.T` resolves a `pl-PL` request against the `pl` language
  file.

## Deviations to record (append to port/packages/translations/deviations.md)

- `translations:merge-permissions` is in-process and is a thin wrapper over
  the lang conversion; the PHP command writes per-language PHP files, the Go
  command regenerates the JSON lang files.
- The Spatie `TranslationLoaderManager` and `TranslationLoaders\Db` are
  replaced by the `Retrieve` resolver's direct `language_lines` query; there
  is no translation-loader hook in the Go framework.
- The `ulams_translations.*` and `translation-loader.*` config keys have no
  Go counterpart (the lang directory comes from compat, the loader is a
  direct query).
- The package language files reach the Go app through `lang:convert`, not
  through the package.