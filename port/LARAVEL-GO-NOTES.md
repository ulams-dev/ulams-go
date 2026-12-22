# Laravel Go notes

Working notes for the port of the ULAMS API to Laravel Go (`api-go/`). Read this before
writing Laravel Go code. The framework is new here; never write its API from memory — copy
patterns from the bundled docs and from code that already compiles in `api-go/`.

The PHP code in `api/` is the reference: same routes, same JSON field names, same status
codes, same database tables and columns. Note every deliberate difference in
`port/packages/<package>/deviations.md`.

## Finding the documentation

The bundled docs match the installed `go.laravel.com` version (v0.4.0) and need no network:

    cd api-go && bash ../.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh

It prints the docs directory (for example `~/go/pkg/mod/go.laravel.com@v0.4.0/docs`). Read
the relevant page before using any subsystem. The skills under `.agents/skills/`
(`writing-laravel-go-apps`, `database-and-models`, `validation-and-input`,
`auth-and-authorization`, `queues-and-workflows`, `testing-laravel-go-apps`) point at the
right pages.

## Running things

- Build / vet / test from `api-go/`: `go build ./...`, `go vet ./...`, `go test ./...`.
- The gate is `port/gates/go.sh`: it starts the database via `port/compose.yml` (Postgres on
  `127.0.0.1:5433`, user `postgres`, no password), then runs build, vet and test. Pass a
  package directory to test one package alone: `port/gates/go.sh tags`.
- Console commands: `go run . <command>` (for example `go run . migrate`, `go run . route:list`).
- Databases: `ulams_port` (development) and `ulams_port_test` (tests). The test `DATABASE_URL`
  is committed in `api-go/tests/tests.go` (the `laraveltest.Env` map), not in the git-ignored
  `.env`, because the gate exports nothing. Keep it there.
- Every test gets its own database copy in a rolled-back transaction (`laraveltest.RefreshDatabase`).
  Never clean tables by hand; define schema in migrations.

## 1. Project layout and registration

`main.go` calls `laravel.Run(bootstrap.Options())`. `bootstrap/app.go` returns a
`laravel.Options` struct that names every part of the application. Laravel does not scan
directories: a job, listener, command, migration, seeder or package runs only when listed.
Forgetting a listener is silent; forgetting a job returns an error at dispatch.

The layout (decided in task 000010: the app is a JSON API only, the Inertia/React frontend
was removed, no `Views` option):

| Path | Holds |
| --- | --- |
| `main.go` | `laravel.Run(bootstrap.Options())` |
| `bootstrap/app.go` | the `laravel.Options` wiring |
| `routes/web.go`, `routes/api.go`, `routes/channels.go` | route files (`api.go` paths get the `/api` prefix) |
| `models/` | model structs |
| `database/migrations/`, `database/seeders/`, `database/factories/` | schema and data |
| `commands/` | console commands and `commands/schedule.go` |
| `events/`, `listeners/`, `jobs/` | background work |
| `services/services.go` | shared services built once at startup |
| `tests/` | `tests/tests.go` (the client factory) and `tests/feature/` |

`bootstrap/app.go` as it stands today (compiles):

```go
package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	"app/commands"
	"app/database/migrations"
	"app/database/schema"
	"app/database/seeders"
	"app/jobs"
	"app/listeners"
	"app/models"
	"app/routes"
	"app/services"
)

func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{
			Web:      routes.Web,
			API:      routes.API,
			Channels: routes.Channels,
			Health:   "/up",
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			m.Web.Append(auth.Session[models.User]{})
		},

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Seeders:    seeders.All,

		Commands:  commands.All,
		Schedule:  commands.Schedule,
		Listeners: listeners.All,
		Jobs:      jobs.All,

		Services: laravel.BuildServices(services.New),
	}
}
```

Other `Options` fields you may need: `Configure func(cfg *config.Config, env *config.Env)`
(extra database connections, storage disks), `Users []laravel.UserProvider` (custom user
lookups), `Morphs []any` (register every morph target type), `Cache`, `CacheStores`,
`SessionStores`, `Mailers`, `Features`, `Errors web.Errors` (custom error rendering),
`Logger`, `DB *db.DB` (override the default handle), `Bare` routes (no prefix, no session).

A ported package is a Go package that implements `laravel.Package` and is listed in
`Options.Packages`. `Register` must be idempotent — Laravel may call it more than once:

```go
package bookmarks

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/bookmarks/handlers"
)

type Package struct{}

func (Package) Register(app *laravel.Registrar) error {
	app.API(func(route *routing.Router, cfg *config.Config) {
		route.Get("/bookmarks", handlers.Index)
	})
	app.Migrations(bookmarksMigrations...)
	app.Listeners(laravel.Listen(bookmarks.OnUserCreated))

	return nil
}
```

`Registrar` methods mirror the `Options` fields: `Env()`, `Config()`, `Web`, `API`, `Bare`,
`Middleware`, `Migrations`, `Seeders`, `Commands`, `Listeners`, `Jobs`, `Services`,
`Channels`, `Features`, `Mailer`, `CacheStore`, `SessionStore`, `Schedule`, `Packages`,
`NotificationChannels`, `QueueConnection`, and more.

Import rules for ported packages (see `port/CONTRACTS.md`, task 000100): a package may
import only the shared packages (`compat`, `tenancy`, `passport`, `permissions`,
`contracts`) and the framework. To call another ported package, use an interface in
`api-go/contracts`.

## 2. Routes, groups, middleware, parameters

Route files export `func(route *routing.Router, cfg *config.Config)`. The router has one
method per HTTP verb (`Get`, `Post`, `Put`, `Patch`, `Delete`, `Options`, `Any`, `Match`).
`Get` also answers `HEAD`. Routes in `routes/api.go` are stateless, get the `/api` prefix
(set `APIPrefix` to change it), and always render errors as JSON.

```go
package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/bookmarks/handlers"
)

func API(route *routing.Router, cfg *config.Config) {
	route.Get("/bookmarks", handlers.Index).Name("bookmarks.index")
	route.Post("/bookmarks", handlers.Store).Name("bookmarks.store")
}
```

Groups: `Prefix`, `Name`, `Middleware` and `Domain` each return a new router; `Group` takes
a function. `Without` removes middleware from a route or group.

```go
admin := route.Prefix("/admin").Name("admin.").Middleware(auth.Authenticate{})

admin.Get("/bookmarks", handlers.AdminIndex)
admin.Get("/status", handlers.Status).Without(auth.Authenticate{})
```

Resource routes register the seven CRUD actions at once; nil handlers are skipped:

```go
route.Resource("bookmarks", routing.Resource{
	Index:   handlers.Index,
	Show:    handlers.Show,
	Store:   handlers.Store,
	Update:  handlers.Update,
	Destroy: handlers.Destroy,
})
```

Route parameters are `{name}` segments, read with `r.PathValue("name")` (string) or
`r.PathInt("name")` (int64, error on non-numeric). Restrict values with `.Where("id",
routing.Number)` (also `routing.Alpha`, `AlphaNumeric`, `UUID`, `ULID`, `In(...)`,
`Matches(...)`). Wildcards are `{path...}`; optional parameters end with `?`.

Load a model from its route parameter with `model.FromRoute` (404 when missing or
unparseable); `{post:slug}` looks the model up by the `slug` column:

```go
post, err := model.FromRoute[models.Post](r)
if err != nil {
	return web.Fail(err)
}
```

Middleware is a type with `Handle(r *web.Request, next web.Next) *web.Response`, or a
function converted with `web.MiddlewareFunc`. Register per route (`.Middleware(...)`), per
group, or on the `web`/`api`/global stacks in `bootstrap/app.go` (`m.Web.Append(...)`,
`m.API.Append(...)`, `m.Global.Append(...)`). Order: global, then the web/api group, then
group middleware, then route middleware. `route:list --middleware` shows the order.

```go
type RequirePermission struct{ Name string }

func (m RequirePermission) Handle(r *web.Request, next web.Next) *web.Response {
	if !permissions.Can(r, m.Name) {
		return web.Abort(http.StatusForbidden)
	}

	return next(r)
}
```

## 3. Handlers

A handler is `func(r *web.Request) *web.Response`. The request is also a
`context.Context` — pass `r` to every query, service call and job dispatch so cancellation
and the request's database connection flow through. Read input, authorize, act, respond:

```go
package bookmarks

import (
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

type StoreBookmark struct {
	Value            string `json:"value"`
	BookmarkableType string `json:"bookmarkable_type"`
	BookmarkableID   int64  `json:"bookmarkable_id"`
}

func (f *StoreBookmark) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.BookmarkableType, rule.Required),
		rule.Field(&f.BookmarkableID, rule.Required, rule.Min(1)),
	)
}

func Store(r *web.Request) *web.Response {
	form, err := r.Validate[StoreBookmark]()
	if err != nil {
		return web.Fail(err)
	}

	bookmark := models.Bookmark{
		UserID:           models.CurrentUser(r).ID,
		Value:            &form.Value,
		BookmarkableType: form.BookmarkableType,
		BookmarkableID:   form.BookmarkableID,
	}
	if err := model.Create(r, &bookmark); err != nil {
		return web.Fail(err)
	}

	return web.Created(bookmark)
}
```

Input reading:

- `r.Validate[T]()` — body input into a struct with `json` tags, validated by its `Rules`
  method. On failure `web.Fail(err)` answers `422` JSON for API clients
  (`{"message": ..., "errors": {field: [messages]}}`) and redirects back for web forms.
- `r.Bind[T]()` — body input without validation rules.
- `r.Query[T]()` / `r.QueryInto(&filters)` — query string only; lenient for optional
  fields, `400` when a `rule.Required` field is missing.
- `r.JSON[T]()` — decode a raw JSON body (top-level arrays included).
- `*web.Upload` fields for uploads, with `rule.File`, `rule.Image`, `rule.Mimes(...)`,
  `rule.Max(kb)`; store with `form.Avatar.Store(r, storage.Use("public"), "avatars")`.
- `validation.Sometimes[T]` for PATCH fields that may be absent ("keep current value");
  pass them straight into `db.Values` and Laravel writes only the fields the request sent.
- `transform:"lowercase"` struct tag normalizes a field before validation and storage.

Responses: `web.JSON(value)` (200), `web.Created(value)` (201), `web.NoContent()` (204),
`web.Text`, `web.View`, `web.Redirect`, `web.RedirectRoute("name", &model)`,
`web.Download(path, name)`, `web.DiskDownload(disk, path, name)`,
`res.WithStatus(http.StatusAccepted)`, `res.WithHeader(k, v)`. Models serialize by their
`json` tags; `json:"-"` hides a field.

Errors: `web.Fail(err)` renders any error (500 unless the error carries a status).
`web.Abort(status)` / `web.Abortf(status, format, args)` answer a status directly.
`web.Errorf(status, format, args)` returns an error with a status from below the handler.
`web.Invalid("field", "message")` is a one-off validation failure (422). `*db.NotFoundError`
answers 404 automatically. Give your own errors a `StatusCode() int` method to carry a
status. Wrap lower-level errors with `fmt.Errorf("...: %w", err)` for log context.

Authorization in a handler: `auth.Authorize(r, ability)` returns an error (403) when the
current user lacks the ability; see section 6.

## 4. Database

### Migrations

Forward-only: no `down`, no rollback. Never edit a migration that ran in a shared
environment. Each migration is a `db.Migration{Name, Up}` listed in `migrations.All`;
`Up` receives a `ctx` inside a transaction — pass it to every call.

```go
package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createBookmarksTable(ctx context.Context) error {
	return schema.Create(ctx, "bookmarks", func(table *schema.Blueprint) {
		table.ID()
		table.Text("value").Nullable()
		table.Morphs("bookmarkable")
		table.ForeignID("user_id").Constrained() // user_id references users.id
		table.Timestamps()
	})
}
```

Column helpers: `ID`, `BigId`, `Integer`, `String`, `Text`, `Boolean`, `Timestamp`,
`Timestamps`, `JSON`/`JSONB`, `Decimal`, `Morphs`, `SoftDeletes`, `ForeignID(...).Constrained(...)`,
`Index`, `Unique`. On MySQL/MariaDB DDL commits implicitly, so keep each table change in
its own migration file. The existing PHP schema is the target: do not rename tables or
columns; read the PHP migrations for exact column names.

Nullability and id-type defaults differ from Laravel — check, do not assume. The Go
schema builder creates columns NOT NULL by default and `table.ID()` creates a bigint
primary key. The pilot recorded two cases: tags (the PHP migration uses
`integer('id')->autoIncrement()`, the Go migration uses `table.ID()` — tags deviation 6)
and pages (the recorded PHP table carries nullable `slug`, `title`, `author_id`,
`content` and `active`, the Go migration creates them NOT NULL — pages deviation 22).
Read the PHP migration and, when a PHP-migrated database is available, the real table
(`information_schema.columns.is_nullable`) before deciding. Nullable columns are
pointers on the model. The `HasTable`/`HasColumns` guards make a Go migration a no-op
against a PHP-migrated database, so a wrong default only affects a Go-only database —
but record the choice as a deviation either way.

### Models

A model is a struct embedding `model.Model` (tracks the connection and loaded
relationships). Columns are explicit fields with `json` tags; table and column names follow
snake-case conventions, overridable with `TableName() string` and `db:"column"`.

```go
package models

import (
	"time"

	"go.laravel.com/model"
)

type Bookmark struct {
	model.Model

	ID                 int64      `json:"id"`
	UserID             int64      `json:"user_id"`
	Value              *string    `json:"value"`
	BookmarkableType   string     `json:"bookmarkable_type"`
	BookmarkableID     int64      `json:"bookmarkable_id"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`

	User     *User `json:"user,omitzero" model:"belongs_to"`
	Bookmarkable any `json:"bookmarkable,omitzero" model:"morph_to"`
}
```

- Nullable columns are pointers (`*string`, `*time.Time`).
- `db:",default"` omits a zero-valued column from INSERT so the database default applies.
- `CreatedAt`/`UpdatedAt` are filled automatically on create and update.
- Field types: integers, `float64`, `numeric.Decimal` (money), `bool`, `string`, `[]byte`,
  `time.Time`, `date.Date`, `uuid.UUID` (stdlib `uuid`), `netip.Addr`, `db.JSON[T]`,
  `crypt.Encrypted[T]`.
- Never validate into a model struct; validate into an input struct and copy allowed fields.

### Queries

`model.Query[T]()` returns an immutable builder; every clause returns a new builder. Column
names are validated against the struct and a typo panics — allow-list user-supplied sort
columns.

```go
bookmarks, err := model.Query[models.Bookmark]().
	WhereEq("user_id", user.ID).
	WhereNotNull("value").
	OrderByDesc("created_at").
	Limit(15).
	Get(r)
```

Operators: `WhereEq/Ne/Lt/Le/Gt/Ge`, `Where(col, op, value)`, `WhereIn/NotIn`,
`WhereBetween`, `WhereNull/NotNull`, `WhereLike`, `WhereColumn`, `WherePast/Future/Today`,
`OrWhere*`, `WhereGroup`, `WhereRaw`, `When`, `Scope`. Retrieval: `Get`, `First`, `Find`,
`Sole`, `Value`, `Pluck`, `Count`, `Exists`, `Sum/Avg/Min/Max`, `ChunkByID`, `LazyByID`,
`Cursor`. Writes: `model.Create`, `model.CreateMany`, `model.InsertMany`, `model.Update`,
`model.Save`, `model.Increment/Decrement`, `model.Delete`, `model.Destroy`,
`model.FirstOrCreate`, `model.UpdateOrCreate`, `model.Upsert`, `model.Replicate`.

### Relations and eager loading

Declare relationships with `model` struct tags: `belongs_to`, `has_many`, `has_one`,
`belongs_to_many`, `morph_to`, `morph_many`, `morphToMany`. Tag relation fields
`json:"...,omitzero"` so unloaded ones are omitted. There is no lazy loading — eager load
with `.With("user", "comments")`, `.WithCount("comments")`, `.Has("user")`, `.HasWhere(...)`,
`.DoesntHave(...)`, or query through a relation with `model.Related[T](&user).Get(ctx)`.

```go
posts, err := model.Query[models.Post]().With("user").WithCount("comments").Get(r)
```

Pivot and morph helpers: `model.Attach`, `model.AttachWith`, `model.Sync`, `model.SyncWith`,
`model.Detach`, `model.Toggle`, `model.AttachMissing`, `model.CreateRelated`,
`model.FindMorph`. Morph type columns store a string; `model.MorphName[T]()` returns the
morph name (a `MorphName() string` method when defined, else the type name). The PHP app
stores morph *aliases* (`topic`, `course`) in `*_type` columns while the API shows class
names — the `compat` package (Wave 0) provides the alias mapping; see section 11.

### Transactions

```go
err := db.Transaction(r, func(ctx context.Context) error {
	if err := model.Create(ctx, &bookmark); err != nil {
		return err
	}

	return model.Increment(ctx, &counter, "count", 1)
})
```

Pass the callback's `ctx` to every call; passing `r` instead runs outside the transaction.
Nested `db.Transaction` creates a savepoint. `db.TransactionValue` returns a value.
`db.TransactionWithAttempts(ctx, 3, fn)` retries deadlocks. `db.AfterCommit(ctx, fn)` runs
work after commit (discarded on rollback). `db.InTransaction(ctx)` checks. Jobs and events
dispatched inside a transaction wait for the commit.

### Pagination

`r.Page(perPage)` reads `page`/`per_page` from the request; `Paginate` returns a
`*pagination.Paginator[T]` with `Items()`, `Total()`, `Meta()`, `Links()`. The framework's
JSON shape is Laravel's own (`current_page`, `data`, `per_page`, `total`, ...); the PHP API
uses a different envelope — `compat.Paginated` reproduces the PHP shape (section 12).

```go
page, err := model.Query[models.Bookmark]().
	WhereEq("user_id", user.ID).
	OrderByDesc("created_at").
	Paginate(r, r.Page(15))
```

Pair pagination with a deterministic `OrderBy` (add `id` as a tie-breaker).

### Raw SQL

```go
rows, err := db.Select[models.Bookmark](r,
	"select * from bookmarks where user_id = ? and value is not null", user.ID)

db.Exec(r, "update bookmarks set value = ? where id = ?", value, id)
```

`db.Table("name")` is the query builder for tables without a model (`Get[T]`, `First[T]`,
`Find[T]`, `Insert`, `Upsert`, `Paginate`, ...). `db.Raw("expr", args)` embeds an expression
as a value; `SelectRaw`/`WhereRaw`/`OrderByRaw` embed SQL in a query. Bind every value with
`?`; never interpolate user input. `db.In(slice)` binds a list.

## 5. Additional database connections (tenancy)

Every `model` and `db` function runs against the connection its `context.Context` carries.
The request context carries the default connection. Two ways to reach another database:

1. A named connection declared at startup (`Options.Configure` adding
   `cfg.Database.Connections["reporting"]`), used with `db.Connection(r, "reporting")`.
2. A connection opened at runtime with `db.Open` — this is what per-tenant databases need,
   because each tenant's URL comes from the `tenants` table, not from configuration:

```go
conn, err := db.Open(db.Config{URL: tenant.DatabaseURL, MaxConnections: 5}, postgres.Driver)
if err != nil {
	return err
}

ctx := conn.Context(ctx) // every query with this ctx runs on the tenant database

count, err := db.Table("bookmarks").Count(ctx)
```

`db.Open` is lazy (connects on first query) and returns a pool: open each tenant's
connection once, keep it in a mutex-guarded map, and `Close` it when done. `conn.Context(ctx)`
returns a context whose queries, models, transactions and raw SQL all run on that pool.

Tasks 000030–000050 build `api-go/tenancy/`: a registry that resolves the tenant from the
request host, an `Identify` middleware that binds the tenant's connection to the request
context, `tenancy.Run(ctx, tenant, fn)` and `tenancy.Each(ctx, fn)` for jobs, commands and
the scheduler, plus tenant-aware cache and storage helpers. Handlers must never open a
connection themselves — always use the context they are given.

### Tenancy for package authors

The `tenancy` package makes every request tenant-aware; handlers, jobs and tests never
choose a database connection.

**Handlers.** The global `Identify` middleware resolves the request's host to a tenant
(the platform database's `tenants` table, via `Registry`) and binds that tenant's
connection pool to the request context. Every `model.*` and `db.*` call made with `r` or
its context runs on the tenant database, so write handlers exactly as you would for a
single-tenant application:

```go
func Index(r *web.Request) *web.Response {
	bookmarks, err := model.Query[models.Bookmark]().Get(r) // the tenant's database

	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(bookmarks)
}
```

Read the tenant's identity with `tenancy.From(r)` (slug, hosts, status); on platform
hosts it reports no tenant. Do not query `tenancy.Tenant` from a request context to find
"my" tenant — the middleware already resolved it, and the `tenants` table belongs to the
platform. Never open a connection yourself (`db.Open`, `db.Connection`) for tenant data.

**Jobs and commands.** The `Identify` middleware and `tenancy.Run` store the tenant's id
in the context as a hidden value (`tenancy.TenantIDKey`), and the queue carries the
hidden values of the dispatching context into every job it stores: a job dispatched from
a tenant request or from inside `tenancy.Run` carries the tenant to the worker. A job
becomes tenant-aware by adding the `tenancy.Bind` middleware, which reads that id, loads
the tenant from the platform database, and runs the handler on the tenant's database:

```go
func (j SyncCourse) Middleware() []queue.Middleware {
	return []queue.Middleware{tenancy.Bind}
}

func (j SyncCourse) Handle(ctx context.Context) error {
	// queries with this ctx run on the tenant the job was dispatched from
	return nil
}
```

A job dispatched without a tenant carries no id and runs on the platform connection; a
synchronous dispatch from a tenant request is already bound and `Bind` leaves it alone.
Jobs that need the tenant explicitly — platform jobs that visit one tenant — carry the
tenant id in the job and bind it with `tenancy.Run`:

```go
type SyncCourse struct {
	TenantID int64
	CourseID int64
}

func (j SyncCourse) Handle(ctx context.Context) error {
	tenant, err := model.Find[tenancy.Tenant](ctx, j.TenantID) // the platform database
	if err != nil {
		return err
	}

	return tenancy.Run(ctx, tenant, func(ctx context.Context) error {
		// queries with this ctx run on the tenant database
		return nil
	})
}
```

For work that belongs to every tenant, `tenancy.Each(ctx, fn)` runs `fn` once per active
tenant, in turn, and continues after an error in one tenant, returning the errors joined
and labelled with the tenant. The context must carry the platform connection (a command's
context does). `tenancy.Schedule(fn)` wraps a per-tenant function for the scheduler: the
returned `func(ctx context.Context) error` runs `fn` once per active tenant, so
`s.Call("demo-reset", tenancy.Schedule(resetDemo)).DailyAt("03:00")` visits every tenant.

**Cache and storage.** `tenancy.Cache(ctx)` returns the application's cache with every
key prefixed by the tenant's id (behind the application's `CACHE_PREFIX`), so tenants
that share one cache store never read each other's keys; a platform context gets the
default cache. `tenancy.Disk(ctx)` returns the tenant's file disk: an S3 disk for the
tenant's bucket when the platform has S3 configured (with the tenant's storage key pair
when the tenant row holds one), a local directory beneath `storage/app/tenants/<slug>`
otherwise; a platform context gets the default disk.

```go
err := tenancy.Cache(ctx).Put(ctx, "settings", settings, time.Hour)

disk, err := tenancy.Disk(ctx)
err = disk.Put(ctx, "avatars/1.png", png)
```

**Isolation tests.** `tenancytest.TwoTenants(t, client)` provisions two tenants against
the test PostgreSQL: databases with names unique to the test, the application's
migrations run in both, and tenant rows registered as the hosts `a.test` and `b.test`
(status `active`). It returns both `tenancy.Tenant` rows; the databases are dropped and
the tenant pools closed when the test finishes. Build the client with `tests.New(t)` so
`RefreshDatabase` has prepared the platform database:

```go
func TestBookmarksStayPerTenant(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	write := httptest.NewRequest(http.MethodPost, "/api/bookmarks", body)
	write.Host = tenancytest.HostA // a.test
	client.Do(write).AssertStatus(http.StatusCreated)

	// The row is visible on a.test and not on b.test.
	readA := httptest.NewRequest(http.MethodGet, "/api/bookmarks", nil)
	readA.Host = tenancytest.HostA
	client.Do(readA).AssertJSONPath("count", 1)

	readB := httptest.NewRequest(http.MethodGet, "/api/bookmarks", nil)
	readB.Host = tenancytest.HostB
	client.Do(readB).AssertJSONPath("count", 0)
}
```

Send requests with `request.Host` set to `tenancytest.HostA` or `tenancytest.HostB`
(`client.Do` with an `httptest.Request`; the client has no host option). For direct
service calls use `tenancy.Run(client.Context(), a, fn)`. Each test builds its own
client, so the registry's 60-second host cache never goes stale between tests; if a test
changes a tenant's hosts, call `tenancy.RegistryFrom(ctx).Forget(host)`.

## 6. Authentication and authorization

What the framework provides:

- Session authentication: `auth.Session[models.User]{}` on the `web` group,
  `auth.Authenticate{}` to protect routes, `auth.Attempt`/`auth.AttemptThrottled` to log in,
  `auth.Login`/`auth.Logout`, `auth.RequireVerifiedEmail{}`.
- The current user: `r.User[models.User]()` (nil for guests) or `auth.User[T](ctx)`.
  The user model implements `auth.Authenticatable` (`AuthIdentifier`, `AuthPassword`,
  `AuthRememberToken`); see `api-go/models/user.go`.
- Stateless request guards for API tokens: `auth.Via(func(r *web.Request) (*User, error))`
  builds a guard that authenticates from a request (for example a bearer token) instead of
  a session. Attach it as middleware. This is the hook the `passport` package (Wave 0)
  will use for Passport-compatible bearer tokens.
- Password hashing compatible with Laravel: `hash.Make(ctx, password)` and
  `hash.Check(password, hashed)` (bcrypt, `$2y$` hashes verify).
- Policies: a function returning `auth.Ability[models.User]`, checked with
  `auth.Authorize(r, ability)` (403 on denial) or `auth.Allows(ctx, ability)`.
- Gates: `auth.GuestAbility`/`auth.Allow`/`auth.Deny` register named abilities.
- Email verification and password resets are built in (`verification.md`, `passwords.md`).

What it does not provide (helper packages, Wave 0):

- Passport-compatible RS256 bearer tokens, issuance and revocation → `api-go/passport/`
  (tasks 000060–000070), built on `auth.Via`.
- Spatie-style roles and permissions on the `roles`/`permissions`/`model_has_roles` tables
  → `api-go/permissions/` (task 000080), with a `permissions.Require("name")` middleware.
- Token scopes and the agent audit log → `passport` (Wave 0).
- Cross-package service interfaces → `api-go/contracts/` (task 000100).

## 7. Queues, jobs, scheduler, events, listeners

### Jobs

A job is a struct with exported data fields and `Handle(ctx context.Context) error`, listed
in `jobs.All`. Carry IDs or JSON-serializable values, never connections or requests; tag a
model field `queue:"model"` to store only its ID and re-fetch fresh data.

```go
package jobs

type ProcessBookmark struct {
	BookmarkID int64
}

func (j ProcessBookmark) Handle(ctx context.Context) error {
	bookmark, err := model.Find[models.Bookmark](ctx, j.BookmarkID)
	if err != nil {
		return err
	}

	return actions.ProcessBookmark(ctx, &bookmark)
}
```

Dispatch with `queue.Dispatch(ctx, job)`; chain options with `queue.OnQueue("name")`,
`queue.OnConnection("name")`, `queue.Delay(d)`, `queue.DelayUntil(t)`, `queue.Bulk(...)`,
`queue.NewChain(...)`. Per-job settings come from a `JobOptions() queue.Options` method on
the job type (`Queue`, `Tries`, `Backoff`, `Timeout`, `RetryFor`, `Unique`, `UniqueFor`,
...). Job middleware wraps attempts (`queue.Middleware`); the tenancy job middleware
(Wave 0) will store the tenant id and re-bind the context before `Handle` runs — every job
must carry its tenant.

Testing: `queuetest.New(client)` records dispatches (`AssertPushed`, `AssertNotPushed`);
`client.Attempt(jobs.ProcessBookmark{...}).AssertSucceeded()` runs one attempt directly.
Tests default to the `sync` connection (jobs run inline) unless faked.

### Scheduler

`commands/schedule.go` receives a `*schedule.Schedule`; entries are `s.Command("name")`,
`s.Job(job)`, `s.Call("name", fn)`, `s.Exec(...)`, `s.Shell(...)`, each returning a
`*schedule.Task` whose frequency and constraints you chain: `.EveryMinute()`,
`.Hourly()`, `.DailyAt("13:00")`, `.Weekly().Mondays().At("13:00")`,
`.Between("08:00", "17:00")`, `.Environments("production")`, `.When(fn)`, `.Skip(fn)`,
`.Cron("*/5 8-17 * * MON-FRI")`. `schedule:run` executes the due entries once;
`schedule:work` loops. Keep callbacks thin: dispatch a job or call an action function so it
can be tested directly. The tenancy helper `tenancy.Schedule(...)` (Wave 0) runs a function
once per tenant.

### Events and listeners

```go
event.Dispatch(r, events.BookmarkCreated{BookmarkID: bookmark.ID})
```

A listener is a function `func(ctx context.Context, event E) error` registered explicitly:

```go
var All = []laravel.Listener{
	laravel.Listen(SendBookmarkNotification),      // after the response
	laravel.ListenQueued(SendBookmarkWebhook),     // as a queued job
	laravel.ListenAtDispatch(SyncBookmarkIndex),   // inside the transaction
}
```

Listeners wait for the enclosing transaction to commit and are skipped on rollback. Model
writes dispatch `model.Created[M]`, `model.Updated[M]`, `model.Deleted[M]` events; register
a listener for them the same way. `eventtest.New(client)` asserts dispatches.

### Durable or in-process

PHP queued a lot of work only because a PHP request ends with its response. The Go API is
one long-lived process (web server, queue worker pool and scheduler together), so decide for
every PHP job, queued listener (`ShouldQueue`) and `dispatch()->afterResponse()` which kind
it is. Do not port `ShouldQueue` one to one.

**Durable** (queue in the platform database, `queue.Dispatch` / `laravel.ListenQueued`):
work that must survive a restart or deploy, must retry, or has an external effect that may
not be lost. Always durable: order and payment events that grant or revoke access
(entitlements), sending mail and other notifications to external services, webhooks, LLM
generation and other long AI work, H5P/SCORM/file processing and imports or exports, and
anything with `tries`, `backoff` or `retryUntil` in PHP.

**In-process** (no queue): fast work whose loss on a crash only costs a recomputation:
cache invalidation and warming, counters, statistics, activity and audit logs that are also
cheap to rebuild, search-index updates that a later sync repairs, broadcasting to
WebSocket clients, fan-out to other listeners. Use `laravel.Listen` (after the response)
or `laravel.ListenAtDispatch` (inside the transaction), or the tenancy background helper
for work that is not an event listener.

When unsure, choose durable. Record each decision in the package's `deviations.md` as one
line: PHP class, durable or in-process, reason.

## 8. Cache, locks, rate limiting, storage, mail, logging, config

### Cache and locks

```go
topic, found, err := cache.Get[models.Topic](r, "topic:"+id)
err = cache.Put(r, "topic:"+id, topic, 15*time.Minute)
topic, err := cache.Remember(r, "topic:"+id, 15*time.Minute, func(ctx context.Context) (models.Topic, error) {
	return loadTopic(ctx, id)
})
cache.Forget(r, "topic:"+id)

lock := cache.Lock("export:"+id, 5*time.Minute) // *cache.AtomicLock
ran, err := lock.Run(r, func(ctx context.Context) error {
	return export(ctx, id) // runs only while the lock is held
})
```

Stores: `memory`, `database`, `redis`, `failover`, `discard` (select with `CACHE_STORE`).
The tenancy helper `tenancy.Cache(ctx)` (Wave 0) prefixes keys with the tenant id.

### Rate limiting

```go
quota, err := rate.Attempt(r, "login:"+r.IP, rate.PerMinute(5))
// err is a *rate.TooManyAttemptsError (429) when the limit is exceeded;
// quota.Remaining is how many attempts are left.
```

`rate.PerSecond/PerMinute/PerHour/PerDay`, `rate.Clear`. Route middleware:
`middleware.ThrottlePerMinute(60)` and friends.

### Storage

```go
disk := storage.From(r)                      // the default disk
s3 := storage.Use("s3")                      // a named disk
path, err := s3.Put(r, "avatars", file)      // *web.Upload.Store or Put
data, err := s3.Get(r, "avatars/1.png")
err = s3.Delete(r, "avatars/1.png")
```

Disks are configured in `Options.Configure` (`cfg.Filesystems.Disks`): `local`
(`storage/app/...`), `public` (served at `/storage`), and S3-compatible disks from `AWS_*`
variables. `web.DiskDownload(disk, path, name)` streams a file. Tests:
`laraveltest.FakeDisk("public")`. The tenancy helper `tenancy.Disk(ctx)` (Wave 0) returns
the tenant's bucket disk.

### Mail

A mailable is a type with `Build() mail.Message`:

```go
func (m WelcomeEmail) Build() mail.Message {
	return mail.Message{
		Subject: "Welcome",
		View:    "mails.welcome",
		Data:    m,
	}
}

err := mail.Send(r, mails.WelcomeEmail{Name: user.Name})
err = mail.Queue(r, mails.WelcomeEmail{Name: user.Name}) // queued job
```

`mailtest.New(client)` asserts sent and queued mail. Notifications (multi-channel) use
`notification.Notification[N]` with a `Messages(notifiable)` method and a
`notification.Notifier`; `notificationtest.New(client)` fakes them.

### Logging

Log with `slog` and the request context so lines carry the request id and log values:

```go
slog.InfoContext(r, "Bookmark created.", "bookmark_id", bookmark.ID)
```

`log.With(r, "tenant", tenant)` adds a value every later line carries (jobs inherit it);
read with `log.Value`. Channels and levels come from `LOG_CHANNEL`/`LOG_LEVEL`; `debug`
logs every query. `Options.Logger`/`Options.LogHandler` customize the destination.

### Config and environment

There are no config files. Read settings from `config.Env` (process environment plus
`.env`) in `services.New` or `Options.Configure`, and read application configuration with
`config.From(ctx)` (returns `*config.Config`: `App`, `Database`, `Cache`, `Mail`, ...).
`APP_ENV` selects `config.Local`/`config.Production`. Secrets (tenant keys) may be stored
encrypted with the Laravel encrypter: `crypt.DecryptString(ctx, payload)` and
`crypt.EncryptString(ctx, value)` use the same AES-256-CBC base64-JSON format as PHP's
`encrypt()`/`decrypt()`, so a Go build can read PHP-encrypted values and vice versa.

## 9. Console commands

A command implements `laravel.Command` (`Name() string`, `Description() string`,
`Run(ctx context.Context, c *console.Console) error`) and is listed in `commands.All`.
The context is canceled on SIGINT/SIGTERM; return `*console.ExitError` for a custom exit
code. Declare arguments with an `Arguments() []laravel.Argument` method and flags with a
`Flags(*flag.FlagSet)` method.

```go
package commands

type PruneBookmarks struct{}

func (PruneBookmarks) Name() string        { return "bookmarks:prune" }
func (PruneBookmarks) Description() string { return "Delete bookmarks older than a year" }

func (PruneBookmarks) Run(ctx context.Context, c *console.Console) error {
	deleted, err := model.Query[models.Bookmark]().
		Where("created_at", "<", date.Now(ctx).AddDate(-1, 0, 0)).
		Delete(ctx)
	if err != nil {
		return err
	}

	c.Successf("Deleted %d bookmarks.", deleted)

	return nil
}
```

`console.Console` prints with `c.Line`, `c.Info`, `c.Successf`, `c.Errorf`, `c.Warnf`,
`c.Table`, and reads with `c.Args`, `c.Ask`, `c.Confirm`, `c.Secret`. Run with
`go run . bookmarks:prune`. Built-in commands: `list`, `help`, `serve`, `migrate`,
`migrate:fresh`, `migrate:status`, `make:migration`, `make:job`, `make:command`, `db:seed`,
`schema:dump`, `route:list`, `cache:clear`, `cache:prune`, `queue:work`, `queue:clear`,
`queue:failed`, `queue:flush`, `queue:forget`, `queue:retry`, `queue:restart`,
`schedule:run`, `schedule:work`, `schedule:list`, `schedule:interrupt`,
`schedule:clear-cache`, `event:list`, `key:generate`, `vendor:publish`, `search:*`,
`feature:purge`, `workflow:*`, `reverb:start`, `posts:prune`.

## 10. Testing

`api-go/tests/tests.go` builds the client: `tests.New(t)` applies `laraveltest.Env` (the
committed test environment, including `DATABASE_URL=postgres://postgres@127.0.0.1:5433/ulams_port`)
and `laraveltest.RefreshDatabase`. `RefreshDatabase` derives `ulams_port_test` from
`DATABASE_URL` and each test package borrows a numbered copy (`ulams_port_test_1`, ...) that
it creates and migrates itself; every test runs in a transaction that rolls back. Add
test-only overrides and options in `tests.New`.

Feature tests live in `tests/feature/` (`package feature_test`):

```go
package feature_test

import (
	"testing"

	"app/database/factories"
	"app/tests"
)

func TestAUserCanCreateABookmark(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)

	client.ActingAs(&user).
		PostJSON("/api/bookmarks", map[string]any{"bookmarkable_type": "topic"}).
		AssertCreated()

	client.AssertDatabaseHas("bookmarks", db.Values{"user_id": user.ID})
}
```

- Requests: `client.Get/Post/Put/Patch/Delete` (forms) and `GetJSON/PostJSON/PutJSON/
  PatchJSON/DeleteJSON` (JSON APIs); `client.ActingAs(&user)` for session auth,
  `.WithToken("...")` for bearer tokens; `client.GetRoute("name", &model)`.
- Response assertions: `AssertOK`, `AssertStatus(n)`, `AssertRedirect`,
  `AssertRedirectToRoute`, `AssertJSON`, `AssertJSONPath`, `AssertExactJSON`,
  `AssertHeader`, `AssertSee`, `AssertDontSee`.
- Database: `client.Create(factories.User)`, `client.CreateMany(3, factories.Post.For(user))`,
  `client.Make(...)`, `client.Seed("roles")`, `client.Find[models.Post](id)`,
  `client.Refresh(&post)`, `client.AssertDatabaseHas/Missing/Count`,
  `client.AssertModelExists/Missing`. Never hard-code auto-increment ids; use the returned
  model's `ID`.
- Fakes (pass `client` before sending requests): `queuetest.New`, `mailtest.New`,
  `notificationtest.New`, `eventtest.New`, `httpclienttest.New`, `broadcasttest.New`,
  `processtest.New`, `laraveltest.FakeDisk("public")`.
- Direct calls: `client.Attempt(job).AssertSucceeded()` for jobs; `client.Context()` for
  services and actions (never `context.Background()` or `t.Context()`);
  `client.Command("bookmarks:prune")` for commands; `client.Travel(d)`/`TravelTo`/`Freeze`
  for time.
- Run one package's tests: `port/gates/go.sh <pkg>` or `go test ./<pkg>/...` from `api-go/`.

Every new endpoint gets a test that data of tenant A is invisible to tenant B once
`app/tenancy` exists (task 000040 adds the `tenancytest.TwoTenants(t)` helper for this).

## 11. PHP Laravel to Laravel Go mapping

| PHP (Laravel) | Laravel Go | Notes |
| --- | --- | --- |
| Eloquent model (`extends Model`) | struct embedding `model.Model` in `models/` | columns explicit, `db`/`json`/`model` tags |
| `$table` / table inference | same snake-case convention; `TableName() string` | |
| `$fillable` / `$guarded` | not in the framework | validate into an input struct, copy allowed fields |
| `$casts` | Go field types (`numeric.Decimal`, `date.Date`, `uuid.UUID`, `db.JSON[T]`, `crypt.Encrypted[T]`) | |
| FormRequest | input struct with `Rules() validation.Rules` + `r.Validate[T]()` | |
| FormRequest `authorize()` | `Authorize` method on the input struct or `auth.Authorize(r, ...)` | |
| JsonResource / ApiResource | response struct with `json` tags returned via `web.JSON` | no resource layer |
| `sendResponse` envelope (`data`, `message`) | not in the framework | `compat.OK` / `compat.Error`; see section 12 |
| `->paginate()` + `LengthAwarePaginator` JSON | `Paginate(r, r.Page(n))`; PHP shape via `compat.Paginated` | see section 12 |
| ServiceProvider `register`/`boot` | `laravel.Package` with `Register(app *Registrar) error`, listed in `Options.Packages` | |
| Container `bind`/`singleton` | `Options.Services` + `laravel.ServicesOf[T]`; cross-package via `contracts` (Wave 0) | |
| Policy (`Gate::define`, `@can`) | `auth.Ability[T]` + `auth.Authorize`; Spatie names via `permissions.Require` | |
| `Gate::allows` / `can()` | `auth.Allows(ctx, ability)` / `auth.Can` | |
| Middleware (`auth:api`, `throttle:`) | `web.Middleware` with `Handle`; `auth.Session`, `auth.Authenticate`, `middleware.Throttle*`; `passport.Auth` | |
| Implicit route model binding | `model.FromRoute[T](r)` | |
| `Route::resource` | `route.Resource(name, routing.Resource{...})` / `route.Singleton` | |
| Event + listener (auto-discovery) | `event.Dispatch(ctx, E{})` + `listeners.All` with `laravel.Listen(fn)` | explicit registration |
| `ShouldQueue` listener | `laravel.ListenQueued[E, J](func(E) J)` | |
| Job (`ShouldQueue`, `$tries`, `delay()`) | struct with `Handle(ctx) error` + `queue.Dispatch`, `queue.Options`, listed in `jobs.All` | |
| `Bus::batch` / chains | `queue.Bulk` / `queue.NewChain` | |
| Command (`php artisan`) | `laravel.Command` listed in `commands.All` | |
| Notification (`send()`, channels) | `notification.Notification[N]` with `Messages(notifiable)` + `notification.Notifier` | |
| Mailable | type with `Build() mail.Message` + `mail.Send`/`mail.Queue` | |
| `config('...')` | `config.From(ctx)` struct; `config.Env` reads; no config files | |
| `trans()` / language files | not in the framework | `compat.T(ctx, key, ...)`; see section 12 |
| Soft deletes (`SoftDeletes`, `restore()`) | not in the framework | `compat` helpers; see section 12: scope, soft-delete, restore, with-trashed |
| Morph maps / morph aliases | `model.MorphName[T]()` + `Options.Morphs`; alias registry via `core` (`core.Register`, `core.Canonical`, `core.ClassOf`) | PHP stores aliases in `*_type` columns |
| `HasFactory` / factories | `database/factories` package, `factory.New(...)` + `client.Create` | |
| Seeder | `laravel.Seeder{Name, Run}` in `Options.Seeders` | |
| Migration with `down()` | `db.Migration{Name, Up}` — forward-only, no rollback | |
| `Schema::create` | `schema.Create(ctx, name, func(*schema.Blueprint))` | |
| `DB::transaction` | `db.Transaction(ctx, fn)` | |
| `auth()->user()` | `r.User[models.User]()` / `auth.User[T](ctx)` | |
| Passport bearer tokens (`auth:api`) | not in the framework | `passport` package on `auth.Via` |
| Passport `createToken` (issuance) | not in the framework | `passport.Issue` |
| Spatie roles/permissions (`hasPermission`) | not in the framework | `permissions` package |
| `encrypt()` / `decrypt()` | `crypt.EncryptString` / `crypt.DecryptString` | same AES-256-CBC format |
| `Hash::make` / `Hash::check` | `hash.Make(ctx, pw)` / `hash.Check(pw, hashed)` | bcrypt `$2y$` compatible |
| `Storage::disk('s3')` | `storage.From(ctx)` / `storage.Use(name)`; disks via `Options.Configure` | |
| `Http::get()` | `httpclient.Get(ctx, url)` + `httpclienttest` | |
| `Cache::remember` / locks | `cache.Remember` / `cache.Lock` | |
| `RateLimiter` / `throttle:` | `rate.Attempt` / `middleware.ThrottlePerMinute` | |
| `->with()` eager loading | `.With("rel")` — no lazy loading exists | |
| `->withCount()` | `.WithCount("rel")` | |
| `firstOrCreate` / `updateOrCreate` | `model.FirstOrCreate` / `model.UpdateOrCreate` | |
| `->chunkById()` | `.ChunkByID(ctx, n)` iterator | |
| Observers | model hooks (`Creating`/`Updating`/`Deleting`) + `model.Created[M]` events | |
| Accessors / mutators | model methods; `transform:"lowercase"` tag on input fields | |
| Local scopes | plain functions applied with `.Scope(fn)` | |
| `->whereHas()` | `.Has(rel)` / `.HasWhere(rel, fn)` / `.DoesntHave(rel)` | |
| Excel export (maatwebsite) | not in the framework | per-package helper (package task) |
| Multi-tenancy (`tenancy` package) | not in the framework | `tenancy` package on `db.Open` + `Context` |
| `Str::` helpers | `str` package (`Slug`, `Studly`, `Camel`, ...) | |
| Carbon / `now()` | `date.Now(ctx)`, `date.Date`, `time.Time` | |
| UUID (`Str::uuid()`) | stdlib `uuid` package (`uuid.NewV7()`) | |

## 12. compat helpers

`api-go/compat/` holds the small helpers the ported packages need for PHP
Laravel features the framework does not have, so every package answers the
same JSON as the PHP API. The package is registered in `bootstrap/app.go`
(`compat.New()` in `Options.Packages`): its `AcceptLanguage` middleware runs
on every request, and the `lang:convert` command converts the PHP language
files. The PHP reference is `Ulams\Core\Http\Controllers\UlamsBaseController`
(the envelopes), `Ulams\Translations\Http\Middleware\AcceptLanguage` (the
locale), Eloquent's `SoftDeletes` trait, and the language files under
`api/resources/lang` and `api/packages/*/resources/lang`.

### Response envelopes

`compat.OK`, `compat.Error` and `compat.Paginated` reproduce the three bodies
`UlamsBaseController` answers:

```go
// sendResponse: {"success": true, "message": "...", "data": ...}
return compat.OK(resource, "created").WithStatus(compat.StatusCreated)

// sendResponse with nil data leaves the data key out, as PHP does.
return compat.OK(nil, "deleted")

// sendError: {"success": false, "message": "..."}
return compat.Error(http.StatusNotFound, "Not Found", nil)

// A failed validation answers the Laravel 422 shape
// {"message": "...", "errors": {field: [messages]}}.
return compat.Error(http.StatusUnprocessableEntity, "The given data was invalid.", errors)

// sendResponseWithMeta for a paginated list: {"success": true, "data": [...],
// "meta": {...}, "message": "..."} — the items under data, the paginator
// state and the navigation links under meta with the PHP keys.
return compat.Paginated(r, paginator, "courses listed")
```

### Soft deletes

The helpers replace Eloquent's `SoftDeletes` trait: `NotDeleted` is the global
scope every query against a soft-delete table carries, `SoftDelete` and
`Restore` stamp and clear `deleted_at`, and `OnlyTrashed` / `WithTrashed`
name the two Eloquent scopes:

```go
users, err := model.Query[models.User]().
	Scope(compat.NotDeleted[models.User]()).
	Get(r)

err = compat.SoftDelete(r, &user) // stamps deleted_at, keeps the row
err = compat.Restore(r, &user)    // clears deleted_at

// OnlyTrashed sees just the deleted rows; WithTrashed is the default scope.
```

### Translations

`compat.T` translates a key in the locale the request carries, the way the
PHP `__()` helper does:

```go
compat.T(r, "auth.failed", nil)
compat.T(r, "courses.enrolled", map[string]string{"course": title})
```

The locale comes from the `AcceptLanguage` middleware: the `X-Locale` header
first, then the best match in `Accept-Language`, then the default locale
(`APP_LOCALE`, "en"). The language files are the PHP ones converted by
`go run . lang:convert` into `api-go/lang/<locale>.json`; a region in the
locale ("pl-PL") reads the base language's files, as the PHP translation
loader does. A key no file holds falls back to "en" and then to the key
itself, as PHP does; `:name` placeholders fill from the replacements map.

### Request helpers

`compat.PerPage`, `compat.Page` and `compat.Order` read the query parameters
the PHP endpoints do:

```go
perPage := compat.PerPage(r, compat.DefaultPerPage) // 15 when absent or invalid
page := compat.Page(r)                              // 1 when absent or invalid

column, direction := compat.Order(r,
	[]string{"id", "created_at", "title"}, "id", "desc")
```

`Order` checks `order_by` against the whitelist and `order` against asc/desc
in any case, falling back to the defaults the PHP DTOs use. A `per_page` of
zero or less means "all rows": answer `compat.OK` with the whole collection
instead of `compat.Paginated`, as the PHP services do when they return a
Collection instead of a paginator.

## 13. Open points

- Resolved (task 000060-auth-guardc): the framework's "current user" helpers
  (`auth.User[T]`, `r.User[T]`) do see a user set by an `auth.Via` request guard —
  `RequestGuard.Handle` stores the guard's user in the request context with
  `authguard.With`, and both helpers read it back. So `passport.User(ctx)` delegates to
  `auth.User[models.User](ctx)` and the passport package stores no user of its own.
  Confirmed against docs/authentication.md ("Stateless authentication") and the HTTP test
  in `api-go/passport/middleware_test.go`.
- Resolved (task 000040): `RefreshDatabase` wraps only the platform connection, and that
  is enough — `tenancytest.TwoTenants` creates real tenant databases with unique names,
  migrates them and drops them in cleanup; tenant connections are opened at runtime with
  `db.Open` by the `tenancy` package. See "Tenancy for package authors".
- `routes/channels.go` (one broadcast channel) and the Reverb/broadcast config remain from
  the scaffold. Decide per package whether broadcasting is needed.
- Resolved (task 000090): every PHP language file parses into the `compat.T`
  JSON converter — `lang:convert` converts all 79 files under `api/resources/lang`
  and `api/packages/*/resources/lang` into the 7 locale files in `api-go/lang/`,
  with nothing left unparseable. The `en-US` folder (laravel-scorm) converts too,
  though the PHP loader never reads it: it strips the region off the locale
  (`Str::before($locale, '-')`), so `en-US` reads the `en` files.
- Passport JWTs need a maintained library (`github.com/golang-jwt/jwt/v5`, MIT); record it
  and its licence in `port/DEPENDENCIES.md` (task 000060).
- The framework validates model column names against the Go struct and panics on typos.
  When a PHP table has columns the Go model does not map yet, queries on those columns
  panic — map every column a ported package touches, or use `db.Table` for the rest.
- `webtest`/`laraveltest` clients run background work started with `r.Background` before a
  test request returns, so assertions see it; queued jobs do not run unless faked or
  dispatched on `sync`.
- Morph aliases: the core package carries the shared registry (`api-go/core/morph.go`,
  the port of `Ulams\Core\Support\MorphMap`). A package that needs the alias → class
  mapping registers its aliases with `core.Register` during `Package.Register` (the
  Go counterpart of the PHP service providers' `MorphMap::register`; registering the
  same alias for the same class again is allowed, so it is idempotent) and reads and
  writes through `core.Canonical` (PHP `MorphMap::canonical`) and `core.ClassOf` (PHP
  `MorphMap::classOf`) — never a local copy. The pilot local copies
  (`api-go/tags/morph.go`, `api-go/bookmarksnotes/morph.go`) are gone; the alias
  tables now live in each package's `package.go` next to the registration.
- A change to a `contracts` interface ripples into every package: the gate runs
  `go vet ./...` over the whole repository, so a fake in another package's tests fails
  the gate of the task that changed the interface (the 100303 retry). Update every
  fake and run the full gate (`port/gates/go.sh`, no argument) in the same task.

NOTES-COMPLETE