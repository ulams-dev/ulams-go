---
name: porting-ulams-package
description: Step-by-step recipe for porting a ULAMS PHP package to Laravel Go under api-go/: package layout and naming, the worked example package (api-go/example), translating PHP constructs (FormRequest, Resource, Policy, events, jobs, commands, notifications, uploads), porting PHPUnit feature tests, and the finish checklist with deviations.md. Use when a task in port/tasks/ asks to port a package or its models, migrations, services, handlers, routes, jobs or tests.
---

# Porting a ULAMS package to Laravel Go

One task ports one concern of one package: migrations+models, services,
handlers+routes, jobs+listeners+commands, or tests. The PHP code in `api/` is
the reference — same routes, same JSON field names, same status codes, same
database tables and columns. The target is about 90% of the PHP behaviour;
every deliberate difference is written down in
`port/packages/<package>/deviations.md`.

## Read first, in this order

1. `port/LARAVEL-GO-NOTES.md` — the framework map. Every section number
   referenced below ("notes §3") points at it. Never write a framework API
   from memory: copy patterns from the notes, the bundled docs and the code
   that already compiles in `api-go/`.
2. `port/CONTRACTS.md` — how ported packages call each other (the import
   rule and the `contracts` interfaces).
3. `port/TASK-FORMAT.md` — what your task file names (PHP files with line
   counts, Go files to create, tables, routes, JSON shapes, PHPUnit tests).
4. `port/packages/<package>/inventory.md` — the package's tables, routes and
   JSON shapes, taken from the PHP code.
5. The PHP files your task names. Read them; never change them.
6. The framework docs, when you need an API the notes do not cover:

       cd api-go && bash ../.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh

The code that already compiles in `api-go/` is the pattern source:
`tenancy/` (multi-tenancy), `passport/` (bearer tokens), `permissions/`
(Spatie-style roles and permissions), `compat/` (the PHP JSON envelopes,
translations, soft deletes), `contracts/` (cross-package interfaces) and
`example/` (the worked example below).

## 1. Where things go

A ported package is a Go package under `api-go/<pkg>/` that implements
`laravel.Package` and is listed in `Options.Packages` in
`api-go/bootstrap/app.go`. The Go package name is the PHP package name
without dashes or underscores, lower-cased: `bookmarks_notes` →
`bookmarksnotes`, `model-fields` → `modelfields`, `templates-email` →
`templatesemail`.

```
api-go/<pkg>/
├── package.go        the Package type, New(), Register: routes, migrations,
│                     listeners, jobs, commands, permissions.Define
├── models.go         model structs for the package's tables (one file per
│                     model is fine for large packages: note.go, tag.go, ...)
├── migrations/
│   └── migrations.go the db.Migration list (All), forward-only, PHP column
│                     names; one migration per table change
├── service.go        (service*.go) the package's queries and writes, behind
│                     the handlers; every function takes context.Context
├── handlers.go       (handlers*.go) input structs with Rules(), the HTTP
│                     handlers func(r *web.Request) *web.Response
├── routes.go         route registration: middleware + Resource or verbs
├── jobs.go           (jobs.go) queued jobs, only when the package has them
└── *_test.go         feature tests and the two-tenant isolation test
```

Naming rules:

- `package.go` holds `type Package struct{}`, `func New() *Package` and
  `func (p *Package) Register(app *laravel.Registrar) error`. Register must
  be idempotent — Laravel may call it more than once.
- Migrations live in `<pkg>/migrations/` and export `All []db.Migration`;
  each name is `<date>_<seq>_create_<table>` and sorts after the migrations
  it references (the migrator orders by name, so a foreign key to `users`
  resolves when the name sorts after `0001_01_01_000000_create_users_table`).
- Models embed `model.Model`; columns are explicit fields with `json` tags
  matching the PHP JSON exactly; nullable columns are pointers.
- Handlers are plain functions; input structs are named after the PHP
  FormRequest (`StoreTag`, `UpdateTag`, ...).
- Tests are `package <pkg>_test` and live next to the code.

The import rule (notes §1, `port/CONTRACTS.md`): a ported package may import
only the shared packages — `app/compat`, `app/tenancy`, `app/passport`,
`app/permissions`, `app/contracts` — the framework (`go.laravel.com/...`)
and the standard library. To call another ported package, use or add an
interface in `api-go/contracts` and read it with `contracts.Use` from the
context you already carry.

## 2. The worked example: `api-go/example/`

`api-go/example/` is a tiny CRUD resource (notes) written the house way and
registered in `bootstrap/app.go`. It passes `port/gates/go.sh example`. Copy
its shape for every package task. The code below is the final, compiling
version.

### 2.1 Registration — `package.go`

The package declares its permission, registers its routes and migration, and
declares the permission name so `permissions:sync` inserts it into the tenant
databases.

```go
// Package example is the worked example every ported package follows: a tiny
// CRUD resource over the example_notes table, written the house way — a
// migration with the PHP column names, a model, a service, handlers that
// validate their input, routes behind passport.Auth and permissions.Require,
// responses through the compat envelopes, and tests that include the
// two-tenant isolation proof. Read this package before porting a package;
// .agents/skills/porting-ulams-package/SKILL.md walks through it.
package example

import (
	laravel "go.laravel.com"

	"app/example/migrations"
	"app/permissions"
)

// Permission is the permission the package's routes require, the name the
// PHP application's permission seeder would carry for this resource.
const Permission = "example_notes"

// Package installs the example package: its routes, its migration and its
// permission declaration.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations.
func (p *Package) Register(app *laravel.Registrar) error {
	app.API(routes)
	app.Migrations(migrations.All...)
	permissions.Define(Permission)

	return nil
}
```

`bootstrap/app.go` lists the package (the orchestrator's task does this for
every ported package):

```go
Packages: []laravel.Package{tenancy.New(), permissions.New(), compat.New(), contracts.New(), example.New()},
```

### 2.2 Migration — `migrations/migrations.go`

Forward-only, guarded on the table's absence so it is a no-op against a
database the PHP application already migrated, PHP column names.

```go
// Package migrations holds the example package's database migration. The
// columns follow the PHP schema's naming exactly. The migration guards on the
// table's absence, the way the tenancy and permissions packages' migrations
// do, so running it against a database the PHP application already migrated
// is a no-op.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createExampleNotesTable creates the example_notes table: an auto-increment
// id, a user_id foreign key to the users table, a title, a nullable body and
// the timestamps.
func createExampleNotesTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "example_notes")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "example_notes", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained()
		table.String("title")
		table.Text("body").Nullable()
		table.Timestamps()
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The migrator orders migrations by name, so this one
// runs after the users table exists and its foreign key resolves.
var All = []db.Migration{
	{Name: "2026_12_21_000000_create_example_notes_table", Run: createExampleNotesTable},
}
```

Read the PHP migration for the exact column names, types and nullability —
never rename a table or column. Column helpers (notes §4): `ID`, `BigId`,
`Integer`, `String`, `Text`, `Boolean`, `Timestamp`, `Timestamps`,
`JSON`/`JSONB`, `Decimal`, `Morphs`, `SoftDeletes`, `ForeignID(...).
Constrained(...)`, `Index`, `Unique`.

### 2.3 Model — `models.go`

```go
package example

import (
	"time"

	"go.laravel.com/model"
)

// Note is a row of the tenant database's example_notes table. The columns
// follow the PHP schema's naming: snake_case, a user_id foreign key to the
// users table, and created_at/updated_at timestamps. Nullable columns are
// pointers.
type Note struct {
	model.Model

	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Title     string    `json:"title"`
	Body      *string   `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName is the table name; the convention would infer "example_notes"
// anyway, and the explicit name keeps the pair with the migration obvious.
func (Note) TableName() string { return "example_notes" }
```

The `json` tags are the API contract: they must match the PHP JsonResource
field names exactly. Nullable columns are pointers; `json:"-"` hides a
column; relationships are fields tagged `model:"belongs_to"` /
`model:"has_many"` / ... with `json:"...,omitzero"` (notes §4).

### 2.4 Service — `service.go`

The service holds the queries and writes, the way the PHP packages keep
their repositories behind their services. Handlers validate and authorize;
the service touches the database; handlers shape the response. Every
function takes the context the caller carries, so its queries run on the
tenant's database — the service never chooses a connection.

```go
package example

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
)

// The service holds the package's queries and writes, the way the PHP
// packages keep their repositories behind their services: handlers validate
// and authorize, the service touches the database, handlers shape the
// response. Every function takes the context the caller carries, so its
// queries run on the tenant's database — the service never chooses a
// connection.

// AllNotes returns every note of the tenant, newest first, for the endpoints
// that answer the whole collection when per_page asks for it.
func AllNotes(ctx context.Context) ([]Note, error) {
	return model.Query[Note]().
		OrderBy("created_at").
		OrderByDesc("id").
		Get(ctx)
}

// ListNotes returns one page of the tenant's notes, newest first.
func ListNotes(ctx context.Context, page pagination.Page) (*pagination.Paginator[Note], error) {
	return model.Query[Note]().
		OrderBy("created_at").
		OrderByDesc("id").
		Paginate(ctx, page)
}

// CreateNote stores a note of the user with the given id and returns it.
func CreateNote(ctx context.Context, userID int64, title string, body *string) (Note, error) {
	note := Note{UserID: userID, Title: title, Body: body}
	if err := model.Create(ctx, &note); err != nil {
		return Note{}, err
	}

	return note, nil
}

// UpdateNote writes the note's title and body. model.Update writes only the
// columns whose values differ from the model's fields, and stamps
// updated_at.
func UpdateNote(ctx context.Context, note *Note, title string, body *string) error {
	return model.Update(ctx, note, db.Values{"title": title, "body": body})
}

// DeleteNote removes the note.
func DeleteNote(ctx context.Context, note *Note) error {
	return model.Delete(ctx, note)
}
```

### 2.5 Handlers — `handlers.go`

An input struct replaces the PHP FormRequest: `json` tags name the request
fields, `Rules()` holds the validation. Responses go through `compat`, the
PHP envelopes (notes §12).

```go
package example

import (
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// A handler is func(r *web.Request) *web.Response. The request is also a
// context.Context: pass it to every query and service call so the tenant's
// database flows through. Read input, act, respond through compat.

// SaveNote is the input Store and Update validate into, the Go counterpart
// of the PHP FormRequest: json tags name the request fields, Rules holds the
// validation rules.
type SaveNote struct {
	Title string  `json:"title"`
	Body  *string `json:"body"`
}

// Rules validates the input: the title is required text, the body is
// optional text. A failed validation makes web.Fail answer the 422 the PHP
// exception handler renders: {"message": ..., "errors": {field: [...]}}.
func (f *SaveNote) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Required, rule.String),
		rule.Field(&f.Body, rule.String),
	)
}

// Index lists the tenant's notes. per_page of zero or less answers the whole
// collection, the way the PHP services do when they return a Collection
// instead of a paginator.
func Index(r *web.Request) *web.Response {
	perPage := compat.PerPage(r, compat.DefaultPerPage)

	if perPage <= 0 {
		notes, err := AllNotes(r)
		if err != nil {
			return web.Fail(err)
		}

		return compat.OK(notes, "Notes fetched successfully")
	}

	notes, err := ListNotes(r, r.Page(perPage))
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, notes, "Notes fetched successfully")
}

// Show answers one note. model.FromRoute loads the model from the route
// parameter and answers a 404 through web.Fail when no row matches.
func Show(r *web.Request) *web.Response {
	note, err := model.FromRoute[Note](r)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(note, "Note fetched successfully")
}

// Store creates a note of the authenticated user and answers the 201 the
// PHP sendResponseForResource uses for a created model.
func Store(r *web.Request) *web.Response {
	form, err := r.Validate[SaveNote]()
	if err != nil {
		return web.Fail(err)
	}

	note, err := CreateNote(r, models.CurrentUser(r).ID, form.Title, form.Body)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(note, "Note created successfully").WithStatus(compat.StatusCreated)
}

// Update replaces a note's title and body.
func Update(r *web.Request) *web.Response {
	form, err := r.Validate[SaveNote]()
	if err != nil {
		return web.Fail(err)
	}

	note, err := model.FromRoute[Note](r)
	if err != nil {
		return web.Fail(err)
	}

	if err := UpdateNote(r, &note, form.Title, form.Body); err != nil {
		return web.Fail(err)
	}

	return compat.OK(note, "Note updated successfully")
}

// Destroy deletes a note. compat.OK with nil data answers the PHP
// sendResponse body without a data key.
func Destroy(r *web.Request) *web.Response {
	note, err := model.FromRoute[Note](r)
	if err != nil {
		return web.Fail(err)
	}

	if err := DeleteNote(r, &note); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, "Note deleted successfully")
}
```

Error rendering: `web.Fail(err)` answers the status the error carries —
`*db.NotFoundError` answers 404, a failed `r.Validate` answers the 422
`{"message": ..., "errors": {...}}` the PHP exception handler renders. When
the PHP endpoint answers the `sendError` envelope for an expected failure
instead, return `compat.Error(status, message, nil)` (`{"success": false,
"message": ...}`).

### 2.6 Routes — `routes.go`

The tenant is already resolved by the time a package's routes run: the
tenancy package installs the `Identify` middleware globally
(`m.Global.Append(Identify{...})` in its `Register`), so a package's routes
only add the authentication (`passport.Auth`) and the permission check
(`permissions.Require`).

```go
package example

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/passport"
	"app/permissions"
)

// routes registers the package's routes on the API group. The tenant is
// already resolved by the time they run: the tenancy package's Identify
// middleware is global, so a package's routes only add the authentication
// (passport.Auth) and the permission check (permissions.Require).
//
// Resource registers the CRUD actions at once; Parameter names the member
// path segment, /api/example-notes/{note}, so model.FromRoute[Note] finds
// its parameter under the default name.
func routes(route *routing.Router, cfg *config.Config) {
	guarded := route.Middleware(passport.Auth, permissions.Require(Permission))

	guarded.Resource("example-notes", routing.Resource{
		Parameter: "note",
		Index:     Index,
		Show:      Show,
		Store:     Store,
		Update:    Update,
		Destroy:   Destroy,
	})
}
```

`route.Middleware(...)` returns a new router; chain `Prefix`, `Name`,
`Domain` the same way (notes §2). Read the PHP routes file for the exact
paths, verbs, middleware and route names, and register them the same.

### 2.7 Tests — `helpers_test.go`

Every guarded route needs a tenant with a Passport key pair, a personal
access client, a user and a bearer token. These helpers set that up; copy
them into the package's test files.

```go
package example_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/example"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
)

// noteEnvelope decodes the compat.OK body around a single note.
type noteEnvelope struct {
	Success bool         `json:"success"`
	Message string       `json:"message"`
	Data    example.Note `json:"data"`
}

// setupTenant prepares tenant for an HTTP test: it stores a fresh Passport
// key pair on the tenant, creates the personal access client passport.Issue
// issues tokens for, drops the registry's cached entry so requests resolve
// the tenant with its new keys, creates a user holding the package's
// permission and returns the user with a bearer token issued for it, plus
// the tenant struct carrying the new keys — later helpers need it to issue
// more tokens for the same tenant.
func setupTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) (models.User, string, tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	user := createUser(t, client, tenant, name, email)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, &user, example.Permission)
	}); err != nil {
		t.Fatalf("granting the permission: %v", err)
	}

	return user, issueToken(t, client, tenant, &user), tenant
}

// newToken creates a user of tenant and returns a bearer token issued for
// it, without granting any permission.
func newToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) string {
	t.Helper()

	user := createUser(t, client, tenant, name, email)

	return issueToken(t, client, tenant, &user)
}

// setPassportKeys stores a fresh RSA key pair on tenant: the private key PEM
// signs the tokens passport.Issue issues and the public key PEM is what
// passport.Verify checks them against. Both the tenant row and the struct
// are updated, the row first: model.Update drops a column whose field
// already holds the value.
func setPassportKeys(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	privatePEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(private),
	}))

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	if err := model.Update(client.Context(), tenant, db.Values{
		"passport_private_key": privatePEM,
		"passport_public_key":  publicPEM,
	}); err != nil {
		t.Fatalf("persisting the %s tenant's passport keys: %v", tenant.Slug, err)
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}
}

// createPersonalAccessClient writes the oauth_clients row
// `php artisan passport:client --personal` creates for the tenant: the
// client passport.Issue issues tokens for.
func createPersonalAccessClient(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}

	provider := "users"
	secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	row := passport.Client{
		ID:           clientID,
		Name:         tenant.Name + " Personal Access Client",
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s personal access client: %v", tenant.Slug, err)
	}
}

// createUser creates a user in tenant's database and returns it.
func createUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: email}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return user
}

// issueToken issues a personal access token for user in tenant's context.
func issueToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	return issued.Token
}

// apiRequest builds a request to path on the given host, carrying token as
// a bearer token when it is not empty and body as a JSON request body when
// it is not nil. The test client has no host option, so the isolation tests
// send requests this way and hand them to client.Do.
func apiRequest(method, path, host, token string, body any) *http.Request {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}

		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}
```

### 2.8 Feature test — `example_test.go`

```go
package example_test

import (
	"net/http"
	"strconv"
	"testing"

	"app/tenancy/tenancytest"
	"app/tests"
)

// TestExampleNotesCRUD walks the package's routes over HTTP: an
// authenticated user holding the permission creates, lists, reads, updates
// and deletes a note, each answer in the envelope compat builds.
func TestExampleNotesCRUD(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	// Store answers the 201 the PHP sendResponseForResource uses and the
	// created note under data.
	created := client.Do(apiRequest(http.MethodPost, "/api/example-notes", tenancytest.HostA, token, map[string]any{
		"title": "First note",
		"body":  "Hello",
	}))
	created.AssertCreated()
	created.AssertJSONPath("success", true)
	created.AssertJSONPath("message", "Note created successfully")
	created.AssertJSONPath("data.title", "First note")
	created.AssertJSONPath("data.body", "Hello")
	created.AssertJSONPath("data.user_id", user.ID)

	noteID := created.JSON[noteEnvelope]().Data.ID

	// Index lists the note under the PHP pagination envelope: the items
	// under data, the paginator state under meta.
	list := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("data.0.title", "First note")
	list.AssertJSONPath("meta.total", 1)

	// Show reads one note back.
	show := client.Do(apiRequest(http.MethodGet, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostA, token, nil))
	show.AssertOK()
	show.AssertJSONPath("data.title", "First note")

	// Update replaces the note's title and body.
	updated := client.Do(apiRequest(http.MethodPut, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostA, token, map[string]any{
		"title": "Second title",
	}))
	updated.AssertOK()
	updated.AssertJSONPath("message", "Note updated successfully")
	updated.AssertJSONPath("data.title", "Second title")
	updated.AssertJSONPath("data.body", nil)

	// Destroy deletes the note; the data key is left out, as PHP leaves it
	// out for null.
	destroyed := client.Do(apiRequest(http.MethodDelete, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostA, token, nil))
	destroyed.AssertOK()
	destroyed.AssertJSONPath("message", "Note deleted successfully")
	destroyed.AssertJSONMissingPath("data")

	// The note is gone.
	gone := client.Do(apiRequest(http.MethodGet, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostA, token, nil))
	gone.AssertNotFound()
}

// TestExampleNotesValidateTheirInput proves a failed validation answers the
// 422 the PHP exception handler renders: the message and the errors keyed
// by field.
func TestExampleNotesValidateTheirInput(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	invalid := client.Do(apiRequest(http.MethodPost, "/api/example-notes", tenancytest.HostA, token, map[string]any{
		"body": "No title",
	}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.title", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestExampleNotesRequireAuthenticationAndPermission proves the route guard:
// a request without a bearer token gets the 401 the API guard answers, and a
// user without the permission gets the 403 the PHP exception handler renders
// for a denied check.
func TestExampleNotesRequireAuthenticationAndPermission(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")

	// No token: the passport guard answers 401 on the API route.
	anonymous := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()

	// A user without the permission: 403 with the PHP message.
	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, other, nil))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	// The token-bearing user still reaches the handler.
	allowed := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, token, nil))
	allowed.AssertOK()
}
```

### 2.9 The two-tenant isolation test — `isolation_test.go`

Every new endpoint gets a test that data of tenant A is invisible to tenant
B. `tenancytest.TwoTenants` provisions two real tenant databases; the
handlers carry no tenancy code — the global `Identify` middleware binds the
database from the request's host.

```go
package example_test

import (
	"net/http"
	"strconv"
	"testing"

	"app/tenancy/tenancytest"
	"app/tests"
)

// TestExampleNotesAreInvisibleAcrossTenants is the isolation test every new
// endpoint gets: a note stored on tenant a is invisible to tenant b — the
// list is empty and the note's id answers 404 on b's host. The two tenants
// run on separate databases the tenancytest helper provisions; the handlers
// carry no tenancy code, the Identify middleware binds the database.
func TestExampleNotesAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	_, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/example-notes", tenancytest.HostA, tokenA, map[string]any{
		"title": "A's note",
	}))
	created.AssertCreated()
	noteID := created.JSON[noteEnvelope]().Data.ID

	// The note is visible on tenant a...
	listA := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONPath("data.0.title", "A's note")
	listA.AssertJSONPath("meta.total", 1)

	// ...and invisible on tenant b: the list is empty...
	listB := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONPath("meta.total", 0)

	// ...and the note's id answers 404 there.
	missing := client.Do(apiRequest(http.MethodGet, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostB, tokenB, nil))
	missing.AssertNotFound()
}
```

## 3. Translating PHP constructs

The full mapping table is notes §11. The constructs a package task meets,
and where to read:

| PHP construct | Go | Read |
| --- | --- | --- |
| FormRequest | input struct with `json` tags and a `Rules() validation.Rules` method, read with `r.Validate[T]()`; `authorize()` becomes `auth.Authorize(r, ability)` or the `permissions.Require` middleware | notes §3 |
| JsonResource / ApiResource | no resource layer: the model's `json` tags are the response, or a response struct when the PHP resource reshapes fields; answer through `compat.OK` / `compat.Paginated` | notes §11, §12 |
| `sendResponse` / `sendError` / `sendResponseWithMeta` envelopes | `compat.OK(data, message)`, `compat.Error(status, message, errors)`, `compat.Paginated(r, paginator, message)` | notes §12 |
| Policy (`Gate::define`, `$user->can(...)`) | Spatie permission names: `permissions.Require("name")` on the route; a per-model rule the middleware cannot express: `auth.Ability[models.User]` + `auth.Authorize(r, ability)`. A PHP request often runs `findOrFail` inside `authorize()` before the Gate check, so a user without the permission gets a 404 for a missing id; `permissions.Require` answers 403 first. The accepted resolution (pages, bookmarks_notes): keep the middleware; the handler loads the row first (`model.FromRoute`) when the user holds the permission, then checks ownership; record the edge as a deviation | notes §6 |
| Event + listener | `event.Dispatch(r, events.X{...})`; listeners are explicit: `laravel.Listen(fn)`, `laravel.ListenQueued[E, J](fn)`, `laravel.ListenAtDispatch(fn)` in `listeners.All` (or the package's `Register`) | notes §7 |
| Job (`ShouldQueue`, `dispatch()`) | struct with exported data fields and `Handle(ctx context.Context) error`, listed in `jobs.All` (or `Registrar.Jobs`); dispatch with `queue.Dispatch(ctx, job)`; a job that serves one tenant adds `func (j Job) Middleware() []queue.Middleware { return []queue.Middleware{tenancy.Bind} }`; a platform job carries the tenant id and binds it with `tenancy.Run` | notes §5, §7 |
| Command (`php artisan`) | type with `Name() string`, `Description() string`, `Run(ctx context.Context, c *console.Console) error`, listed in `commands.All` (or `Registrar.Commands`) | notes §9 |
| Notification (`send()`, mail/database channels) | `notification.Notification[N]` with a `Messages(notifiable)` method + a `notification.Notifier`; a plain mailable is a type with `Build() mail.Message` + `mail.Send`/`mail.Queue` | notes §8 |
| Excel export (maatwebsite/excel) | not in the framework: write a per-package helper that streams the workbook (the package task designs it); serve it with `web.Download` / `web.DiskDownload` | notes §11, §3 |
| File upload | `*web.Upload` field on the input struct with `rule.File`, `rule.Image`, `rule.Mimes(...)`, `rule.Max(kb)`; store with `form.File.Store(r, disk, dir)`; the tenant's disk is `tenancy.Disk(ctx)` | notes §3, §5, §8 |
| Soft deletes | `compat.NotDeleted[T]()` scope, `compat.SoftDelete`, `compat.Restore`, `compat.OnlyTrashed`, `compat.WithTrashed` | notes §12 |
| Translations `__()` | `compat.T(ctx, "group.key", map[string]string{...})`; the language files are converted by `go run . lang:convert` | notes §12 |
| `per_page` / `order_by` / `order` query parameters | `compat.PerPage`, `compat.Page`, `compat.Order`; a FormRequest that validates them keeps the rules in the input struct | notes §12 |
| Implicit route model binding | `model.FromRoute[T](r)` (404 when missing); `{post:slug}` binds by column | notes §2 |
| `Route::resource` | `route.Resource(name, routing.Resource{...})` / `route.Singleton` | notes §2 |
| Morph aliases (`topic`, `course` in `*_type` columns) | the PHP app stores aliases, the API shows class names; check the contracts map before storing or reading a `*_type` column. Use the core registry, never a local copy: register the package's aliases with `core.Register` during `Package.Register` (the Go counterpart of the PHP service providers' `MorphMap::register`; the same alias for the same class again is allowed, so registration is idempotent), and read/write through `core.Canonical` (PHP `MorphMap::canonical`, on write) and `core.ClassOf` (PHP `MorphMap::classOf`, on read). Pattern: `api-go/tags/package.go`, `api-go/bookmarksnotes/package.go` | notes §4, §11, §13 |

## 4. Porting a PHPUnit feature test

Read the PHPUnit test first: it names the route, the input, the expected
status and the expected JSON. The Go test proves the same over HTTP
(notes §10).

1. Build the client: `client := tests.New(t)`. It applies the committed test
   environment and `RefreshDatabase` — every test runs in a transaction that
   rolls back; never clean tables by hand.
2. Provision tenants when the endpoints are tenant-bound (always):
   `a, b := tenancytest.TwoTenants(t, client)`.
3. Set up authentication with the §2.7 helpers: passport keys, personal
   access client, user, permission, `passport.Issue` token.
4. Send the request. For a tenant host, build it with `apiRequest` and hand
   it to `client.Do` — the client has no host option. For platform-host
   tests, `client.GetJSON` / `client.PostJSON` / `client.PatchJSON` /
   `client.DeleteJSON` and `client.ActingAs(&user)` for session auth work
   directly.
5. Assert the PHP answer: `AssertCreated`, `AssertOK`, `AssertStatus`,
   `AssertNotFound`, `AssertForbidden`, `AssertUnprocessable`,
   `AssertJSONPath("data.0.field", ...)`, `AssertExactJSON`,
   `AssertJSONMissingPath`. The envelope keys (`success`, `message`, `data`,
   `meta`) are part of the contract — assert them.
6. Assert the database when the PHPUnit test does: `client.AssertDatabaseHas`,
   `AssertDatabaseMissing`, `AssertDatabaseCount`, or `model.Query[T]()`
   inside `tenancy.Run(client.Context(), a, ...)`.
7. Jobs, mail, notifications, events: `queuetest.New(client)`
   (`AssertPushed`), `mailtest.New(client)`, `notificationtest.New(client)`,
   `eventtest.New(client)`; run one job attempt with
   `client.Attempt(jobs.X{...}).AssertSucceeded()`; run a command with
   `client.Command("name").AssertSuccessful()`; call a service directly with
   `client.Context()` — never `context.Background()`.
8. Write the isolation test (§2.9) for every new endpoint.

Test names describe the behaviour, the way the ported suite does it:
`TestAUserCanCreateATag`, `TestTagsAreInvisibleAcrossTenants`.

## 5. Before you finish

Run the gate and fix what it reports:

    port/gates/go.sh <pkg>        # build, vet, the package's tests
    port/gates/go.sh              # the whole suite, when you touched shared code

Checklist:

- [ ] Every route the inventory names exists, with the same path, verb,
      middleware, route name, JSON field names and status codes as the PHP.
- [ ] Migrations use the PHP column names; each guards on the table's
      absence; none edits a migration that ran elsewhere; no `down`.
- [ ] Models map every column the package touches (an unmapped column makes
      queries on it panic); nullable columns are pointers; `json` tags match
      the PHP resource fields.
- [ ] The package is listed in `Options.Packages` in `bootstrap/app.go`;
      `Register` is idempotent.
- [ ] Imports stay inside the rule: `compat`, `tenancy`, `passport`,
      `permissions`, `contracts`, the framework, the standard library.
      Cross-package calls go through `contracts` interfaces.
- [ ] Every job carries its tenant (`tenancy.Bind` middleware or a tenant id
      bound with `tenancy.Run`); every command and scheduled task uses
      `tenancy.Each` / `tenancy.Schedule` when it serves all tenants.
- [ ] Permissions the package declares go through `permissions.Define`.
- [ ] Every new endpoint has a feature test and a two-tenant isolation test.
- [ ] You added or changed a method on a `contracts` interface: every fake in
      every package implements it (grep the interface name across `*_test.go`)
      and the full gate (`port/gates/go.sh`, no argument) passes —
      `go vet ./...` covers the whole repository, so another package's fake
      fails your gate (the 100303 retry cost a full attempt).
- [ ] A demo-data seeder: port it when it is self-contained (the package
      itself plus shared models); defer it with a deviation naming the
      contract method it needs when it depends on an unported package (the
      tags and pages decisions, tags deviation 19, pages deviation 19).
- [ ] `port/packages/<package>/deviations.md` exists and records every
      deliberate difference; the review task (99) checks it.
- [ ] No AI attribution anywhere; code, comments and documents in English.

### What goes in `deviations.md`

One entry per deliberate difference, in the shape
`port/packages/compat/deviations.md` uses:

- **PHP** — what the PHP application does, with the file and method.
- **Go** — what the port does instead.
- **Why** — the reason: a framework limit, a simpler native way, a task
  decision.

A difference is a deviation when a client could tell: a different status
code, a different JSON shape, a missing endpoint, a changed error message,
different validation bounds. Things that match the PHP (the envelopes, the
403 message, the 422 shape, the pagination meta keys) are parity, not
deviations — list them under a "Parity" heading when it helps the reviewer.
Deferred work (an endpoint a later task ports) goes under "Not yet ported".
Swagger/OpenAPI annotations: the port has no OpenAPI layer yet; record the
operationIds under "Not yet ported" for a future OpenAPI task, once per
package (tags 13, pages 12, bookmarks 13 and 21).

SKILL-COMPLETE