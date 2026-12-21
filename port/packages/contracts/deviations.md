# Deviations: api-go/contracts

The contracts package has no PHP counterpart: it is new infrastructure the
Go port needs because Go forbids the import cycles the PHP application's 30
packages form. The entries below are the deliberate differences between the
task sketch (task 000100) and the implementation, and between the Go
registry and the PHP container's behaviour. Later tasks append to this file.

## 1. Provide and Use take the application and the context

- **Task sketch** — `contracts.Provide[T](impl)` and `contracts.Use[T]()`.
- **Implementation** — `contracts.Provide[T any](app *laravel.Registrar,
  impl T)` and `contracts.Use[T any](ctx context.Context) (T, error)`.
- **Why** — Laravel Go has no global container: services live on the
  application and resolve by type from the context (`laravel.ServicesOf`;
  framework docs `services.md` and `packages.md`). `Provide` runs where the
  registrar exists (a package's `Register`); `Use` reads from the context
  the caller already carries, which is also what reaches the tenant's
  database, cache and storage. The task allows this: "whichever fits the
  framework's container best".

## 2. Provide needs an explicit interface type argument

- **PHP** — the container binding names the interface once
  (`$app->bind(Users::class, UsersService::class)`); resolution sites never
  repeat it at the binding.
- **Go** — `contracts.Provide[contracts.Users](app, impl)`: Go infers the
  concrete type of a bare argument, so the interface must be named
  explicitly or the implementation registers under the wrong key.
- **Why** — Go generics cannot infer an interface type parameter from a
  concrete argument. The explicit type argument is checked by the compiler:
  the implementation must satisfy the interface.

## 3. Use answers an error, never a panic

- **PHP** — resolving an unbound interface throws
  `BindingResolutionException` at the call site.
- **Go** — `contracts.Use` answers a `*contracts.MissingError` naming the
  interface, and converts the framework's panic (no application on the
  context, or the contracts package not installed) into an error as well.
- **Why** — the task requires a clear error naming the missing provider and
  no panic in a request.

## 4. The last provider wins

- **PHP** — the container's last binding for one abstract replaces earlier
  ones.
- **Go** — a second `contracts.Provide` for one interface replaces the
  first.
- **Why** — matches the PHP behaviour; it is also what lets a test swap a
  fake in through `laraveltest.OptionFunc`.