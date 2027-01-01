# Contracts

How the ported packages in `api-go/` call each other.

Go forbids import cycles, and the PHP application's 30 packages depend on
each other in a cycle. A ported package therefore never imports another
ported package. It declares what it needs as an interface in
`api-go/contracts/`, the providing package registers its implementation
while the application builds, and the consumer reads the implementation back
from the context it is given.

## The rules

1. `api-go/contracts/` imports nothing from other `api-go` packages: only
   the standard library and the framework (`go.laravel.com`).
2. It holds small data structs shared between packages (`UserRef`) and
   interfaces named after the providing package (`Users`; later `Courses`,
   `Files`, `Settings`, ...), each with only the methods another package
   really calls.
3. A package provides its implementation with `contracts.Provide` in its
   `Register` method. A package that needs it reads it back with
   `contracts.Use` from the context it already carries. `Use` of something
   not provided answers a `*contracts.MissingError` naming the interface;
   it never panics in a request.
4. The default import rule: a ported package may import `compat`, `tenancy`,
   `passport`, `permissions`, `contracts`, the framework and the standard
   library, and nothing else from `api-go`. Any exception is listed in the
   table below.

## The default import rule

A ported package (a Go package that implements `laravel.Package` and is
listed in `Options.Packages`) may import from `api-go`:

- the shared packages: `app/compat`, `app/tenancy`, `app/passport`,
  `app/permissions`, `app/contracts`;
- the framework (`go.laravel.com/...`) and the standard library.

It may not import any other `api-go` package — not another ported package,
not `app/models`, not `app/services`. To call another package, add an
interface here (or use one that already exists). The application-level
packages (`bootstrap`, `routes`, `services`, `main`) are not ported packages
and wire everything together as they need.

### Exceptions

| Package | Also imports | Why |
| --- | --- | --- |
| `app/core` | `app/models` | The core package carries the BaseRepository, criteria and morph registry that operate on the app's `models.User`, so it imports `app/models`, which ported packages may not otherwise import. |
| `core` | `app/core` | Foundation package every ported package extends (MorphMap, BaseRepository, DTOs, criteria, enums, SafeHttp, EventStream, LocalCopy, SchemaColumns); the auth package imports it and `app/models` for its embedded `models.User`, as tags, bookmarksnotes and settings do, and core imports no ported package, so no cycle. |
| `identity` | `app/auth` | The identity package calls the auth user, group and token services directly instead of a contracts interface: the auth surface it calls is large and acyclic (auth imports no identity code), so no cycle. |
| `files` | `app/models` | The files service reads and writes the user's access_to_directories column through models.User, the Go counterpart of UserRepositoryContract::update (task 101702). |
| `files` | `app/auth` | The files package's AccountConfirmed listener imports the auth package's AccountConfirmed event type (task 101706); auth imports no files code, so no cycle, and the identity package already imports app/auth. |

Add a row when a task needs one; keep the reason to one sentence.

## How to add an interface

1. Name the interface after the providing package: `Courses` for the courses
   package, `Files` for the files package. The name says who must provide it.
2. Add only the methods a caller really needs — not the whole PHP service.
   Every method takes `ctx context.Context` first; the context carries the
   tenant's database, cache and storage.
3. When callers need data across the boundary, add a small struct for it
   (`UserRef`, `CourseRef`): exported fields, plain types, `json` tags only
   when the struct itself is serialized. Never put a model in a contract;
   the provider copies the fields the caller needs.
4. Document the interface and every method: what it answers, and which error
   it answers when the row is missing.
5. The providing package implements the interface in its own task and calls
   `contracts.Provide` in its `Register`; until then `contracts.Use`
   answers the missing-provider error.

## How a package provides its implementation

In the providing package's `Register`:

```go
package courses

import (
	"context"

	laravel "go.laravel.com"

	"app/contracts"
)

type coursesService struct{}

func (coursesService) List(ctx context.Context) ([]contracts.CourseRef, error) {
	// queries with ctx run on the tenant's database
	return nil, nil
}

func (p *Package) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.Courses](app, coursesService{})

	return nil
}
```

- Name the interface explicitly (`Provide[contracts.Courses]`): Go infers
  the concrete type of a bare argument, and the implementation would
  register under the wrong key. The compiler checks that the implementation
  satisfies the interface.
- The application lists the package in `Options.Packages` (bootstrap does
  this for every ported package) and lists `contracts.New()`, which
  installs the registry.
- A second `Provide` for one interface replaces the first, the way the PHP
  container's last binding wins.
- `Register` must be idempotent; `Provide` is — it writes to the same
  registry.

## How a package uses an interface

Pass the context the handler, job or command already carries:

```go
func Index(r *web.Request) *web.Response {
	courses, err := contracts.Use[contracts.Courses](r)
	if err != nil {
		return web.Fail(err)
	}

	refs, err := courses.List(r)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(refs)
}
```

- Never `context.Background()`: the context is what reaches the
  application, with the tenant's database, cache and storage.
- `Use` never panics. When no package provided the interface it answers a
  `*contracts.MissingError` naming the interface, and `web.Fail` renders it
  as a 500. A missing provider is a wiring bug: fix the `Packages` list.

## How a test supplies a fake

Every test builds its own application, so a fake never leaks between tests.
Install a package that provides the fake with `laraveltest.OptionFunc`:

```go
type fakeCourses struct{}

func (fakeCourses) List(ctx context.Context) ([]contracts.CourseRef, error) {
	return []contracts.CourseRef{{ID: 1, Title: "Go course"}}, nil
}

type fakeCoursesPackage struct{}

func (fakeCoursesPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.Courses](app, fakeCourses{})

	return nil
}

client := tests.New(t, laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
	options.Packages = append(options.Packages, fakeCoursesPackage{})
}))
```

The consumer code under test stays untouched: it reads the fake through
`contracts.Use` exactly like the real implementation.

## Why Provide and Use take an app and a context

Laravel Go has no global container. Services live on the application and
are resolved by type from the context (`laravel.ServicesOf`; framework docs
`services.md` and `packages.md`). So `Provide` runs where the registrar
exists — a package's `Register` — and `Use` reads from the context the
caller already carries. The registry itself is a framework builder service
(`laravel.Builder`): the contracts package's `Register` allocates it, every
`Provide` writes to it, and once all packages have registered it becomes
the application's `*contracts.Registry` service.

## What lives here today

| Contract | Provided by | Status |
| --- | --- | --- |
| `UserRef` | — | data struct |
| `Users` (`Find`) | the auth package (the users package IS auth) | interface and provider (`api-go/auth`, task 101303) |
| `Courses` (`PublishedIDs`) | the courses package | interface only; the courses task provides the implementation |
| `Tags` (`UniqueTagsFromActiveCourses`) | the tags package | interface and provider (`api-go/tags`) |
| `PageRef`, `PageUpdate` | — | data structs |
| `Pages` (`InsertPage`, `UpdatePage`, `DeletePage`, `GetBySlug`) | the pages package | interface and provider (`api-go/pages`) |
| `CommerceChannelProvisioner` (`Enabled`, `Ensure`, `Disable`) | the commerce-sylius package | interface; the tenancy package registers the null implementation (task 101105), commerce-sylius replaces it |
| `Settings` (`Has`, `Put`) | the settings package | interface; the tenancy `ulams:tenant:seed-demo` command consumes it (task 101114), the settings task provides the implementation |
| `AdministrableConfig` (`RegisterConfig`, `GetConfig`) | the settings package | interface and provider (`api-go/settings`, task 101309); the auth package's settings provider registers its config keys through `contracts.Provider` at registration and the auth config reads the values through `contracts.Use` |
| `CategoryRef` | — | data struct |
| `Categories` (`Exists`, `Data`) | the categories package | interface; the auth user service and user resources consume it (task 101302), the categories task provides the implementation |
| `FieldMeta` | — | data struct |
| `ModelFields` (`FieldTypes`, `ValuesForUser`, `SetValuesForUser`) | the model-fields package | interface; the auth user resources, user service and user-list filter consume it (task 101302), the model-fields task provides the implementation |
| `Files` (`StorePublicly`) | the files package | interface and provider (`api-go/files`, task 101703); no ported package consumes it yet — the unported packages (topic-types, courses, categories, stationary-events, webinar, cart, consultations) call it once they are ported |

Later package tasks add the interfaces they need (`Courses`, `Files`,
`Settings`, ...) together with their providers.