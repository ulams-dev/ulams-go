needs: 000080 000090 000100
gate: port/gates/go.sh pages
mode: yolo
commit: feat(pages): port the pages model, migration and package skeleton
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the data layer of the `pages` package: the `pages` table migrations, the
`Page` model and the package skeleton registered in `api-go/bootstrap/app.go`,
with the five `page_*` permission names declared.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/pages/database/migrations/2021_05_12_000001_create_pages_table.php` (31)
- `api/packages/pages/database/migrations/2023_05_24_000001_add_timestamps_to_pages_table.php` (31)
- `api/packages/pages/src/Models/Page.php` (78)
- `api/packages/pages/src/Enums/PagesPermissionsEnum.php` (14)
- `api/packages/pages/database/factories/PageFactory.php` (32 — reference
  only; no Go counterpart, tests construct `Page` structs)

186 lines in total.

## Table

`pages`, the PHP schema unchanged:

| Column | Type |
| --- | --- |
| `id` | bigint autoincrement primary key (`$table->id('id')`) |
| `slug` | string (varchar 255), **no unique index** — uniqueness is enforced by the create/update validation only |
| `title` | string |
| `author_id` | unsigned big integer, foreign key to `users.id` (`foreignIdFor(User::class, 'author_id')`) |
| `content` | longText |
| `active` | boolean, default `true` |
| `created_at`, `updated_at` | timestamps, added by the 2023 migration; the model sets `$timestamps = false` and nothing in the package writes them |

## Go files to create

- `api-go/pages/package.go` — `Package`, `New()`, `Register`:
  `app.Migrations(migrations.All...)` and `permissions.Define` for the five
  permission names `page_list`, `page_read`, `page_create`, `page_update`,
  `page_delete` (`api/packages/pages/src/Enums/PagesPermissionsEnum.php`).
  Register stays idempotent.
- `api-go/pages/models.go` — the `Page` model.
- `api-go/pages/migrations/migrations.go` — `All` with the two migrations.
- `api-go/pages/models_test.go` — the tests below.
- `port/packages/pages/deviations.md` — create it; record the entries below.

Add `pages.New()` to `Options.Packages` in `api-go/bootstrap/app.go`.

## Model

`Page` maps every column of `pages`; the timestamps are nullable pointers
(the 2023 migration's `timestamps()` creates nullable columns):

```go
type Page struct {
	model.Model

	ID        int64      `json:"id"`
	Slug      string     `json:"slug"`
	Title     string     `json:"title"`
	AuthorID  int64      `json:"author_id"`
	Content   string     `json:"content"`
	Active    bool       `json:"active"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
}
```

`TableName()` returns `pages`. The `author()` belongsTo relation is not
ported: no endpoint reads it (the admin list filters on `author_id`, an
equal filter the service applies in task 100202). The `@OA\Schema`
annotation has no Go counterpart.

The framework stamps `created_at`/`updated_at` on create and update when the
model carries the fields (PHP's `$timestamps = false` writes nothing). The
page JSON never carries the timestamps (task 100203 answers a response
struct with the six resource fields only), so the only observable difference
is the admin list's `created_at` sorting. Record it as a deviation; do not
try to suppress the stamping unless the framework offers a clean way.

## Migrations

Two migrations, keeping the PHP dates, each idempotent and forward-only,
following the house pattern of `api-go/example/migrations` and
`api-go/permissions/migrations`:

- `2021_05_12_000001_create_pages_table` — guarded on the table's absence
  (`schema.HasTable`): `table.ID()`, `table.String("slug")`,
  `table.String("title")`, `table.ForeignID("author_id").Constrained()`,
  `table.LongText("content")`, `table.Boolean("active").Default(true)`. No
  unique index on `slug` — the PHP schema has none.
- `2023_05_24_000001_add_timestamps_to_pages_table` — guarded on the
  columns' absence (`schema.HasColumns(ctx, "pages", "created_at",
  "updated_at")`; check the helper's semantics in the schema docs):
  `schema.Alter` adding `table.Timestamps()`. It is a no-op against a
  PHP-migrated database, which already has the columns.

The migrator orders migrations by name, so both run after
`0001_01_01_000000_create_users_table` and the `author_id` foreign key
resolves.

## Third-party libraries

None needed. The PHP package's third-party libraries already have ported
equivalents: `spatie/laravel-permission` → `app/permissions`,
`laravel/passport` → `app/passport`, `bensampo/laravel-enum` → Go constants,
`davidbadura/faker-markdown-generator` → seeds/tests only (Go tests build
content strings directly). No `port/DEPENDENCIES.md` entry.

## Tests (models_test.go)

The PHP package has no model-level PHPUnit tests; write Go tests that prove
the data layer, using the `api-go/example` test helpers' shape (`tests.New`,
`tenancytest.TwoTenants`, `tenancy.Run` — copy the setup helpers from
`api-go/example/helpers_test.go`):

- the migrations create the `pages` table with the PHP columns, the `active`
  default `true` and the nullable timestamps;
- `model.Create` stores a page and `model.Query[Page]()` reads it back; the
  `author_id` foreign key resolves against a created user;
- running the migrations twice changes nothing (idempotence).

## Deviations to record (port/packages/pages/deviations.md)

- `Page::$timestamps = false` although the 2023 migration adds the columns;
  the Go model maps them as nullable pointers and the framework stamps them
  on write, where PHP writes nothing. The page JSON carries no timestamps,
  so only the admin list's `created_at` sorting can tell.
- `PageFactory` has no Go counterpart; tests construct `Page` structs. The
  `davidbadura/faker-markdown-generator` dependency (seeds/tests only) is
  not ported.
- No unique database index on `slug`; uniqueness is enforced by the create
  and update validation only (parity).
- The provider's `config('ulams.tags.ignore_migrations')` read always
  evaluates to null in PHP (the key is defined nowhere), so the pages
  migrations always load; the Go migrations always load too.
- The `author()` belongsTo relation is not ported: no endpoint reads it.