# Deviations: api-go/pages

Deliberate differences between the Go port (`api-go/pages/`) and the PHP
application's behaviour. Each entry names the PHP behaviour, the Go
behaviour, and why. Written for task 100201 (the pages data layer); later
tasks append to this file.

## 1. Page::$timestamps = false, yet the Go model's timestamps are stamped

- **PHP** — `Ulams\Pages\Models\Page::$timestamps = false`
  (`api/packages/pages/src/Models/Page.php`, line 47) although the 2023
  migration adds the `created_at`/`updated_at` columns; nothing in the
  package writes those columns.
- **Go** — the `Page` model maps the timestamps as nullable pointers and the
  framework stamps them on create and update, where PHP writes nothing.
- **Why** — the framework stamps the columns whenever the model carries the
  fields; suppressing the stamping has no clean framework hook. The page JSON
  never carries the timestamps (the response struct answers the six resource
  fields only), so the only observable difference is the admin list's
  `created_at` sorting.

## 2. PageFactory has no Go counterpart

- **PHP** — `Database\Factories\Ulams\Pages\Models\PageFactory`
  (`api/packages/pages/database/factories/PageFactory.php`) builds pages
  with faker slugs, titles and markdown content, and nests a `UserFactory`
  for the author; the `DatabaseSeeder` uses it to create 10 pages.
- **Go** — the tests construct `Page` structs directly. The
  `davidbadura/faker-markdown-generator` dependency (seeds/tests only) is
  not ported.
- **Why** — the Go port has no factory layer; a struct literal is the
  straightforward way to build a row in a test, and the markdown faker has no
  Go counterpart to port.

## 3. No unique database index on slug (parity)

- **PHP** — the 2021 migration creates the `slug` column with no unique
  index; uniqueness is enforced by the `unique:pages` validation rule on
  create and `Rule::unique('pages')->ignore($id)` on update only.
- **Go** — the migration creates the same schema: no unique index on `slug`.
- **Why** — parity with the PHP schema; the later handlers task carries the
  uniqueness validation in the create and update input structs.

## 4. The provider's ignore_migrations read always evaluates to null (parity)

- **PHP** — `UlamsPagesServiceProvider::boot()` reads
  `config('ulams.tags.ignore_migrations')` to decide whether to load the
  pages migrations; the key is defined nowhere, so it always evaluates to
  null and the pages migrations always load.
- **Go** — the Go migrations always load too (registered unconditionally in
  `Package.Register`).
- **Why** — parity: the PHP condition never suppresses the migrations, so
  the Go port does not reproduce the dead condition.

## 5. The author() belongsTo relation is not ported

- **PHP** — `Page::author()` returns `$this->belongsTo(User::class,
  'author_id')` (`api/packages/pages/src/Models/Page.php`, lines 74-77).
- **Go** — the `Page` model has no relation fields.
- **Why** — no endpoint reads the relation: the admin list filters on
  `author_id`, an equal filter the service applies in task 100202, and no
  controller or resource eager-loads `author`.