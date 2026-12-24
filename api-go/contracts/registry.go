package contracts

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	laravel "go.laravel.com"
)

// Package installs the contracts registry. The application lists it in
// laravel.Options.Packages (bootstrap does), which guarantees the registry
// service exists even before any package provides an implementation.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register ensures the registry exists. Laravel may call it more than once;
// every call produces the same registration.
func (p *Package) Register(app *laravel.Registrar) error {
	registry(app)

	return nil
}

// Registry holds the implementations the installed packages provide for the
// interfaces declared in this package. The application registers it as a
// service of type *Registry while it builds: Provide writes to it during
// registration and Use reads from it during requests, so it guards its map
// with a mutex.
type Registry struct {
	mu    sync.RWMutex
	impls map[reflect.Type]any
}

// Provide registers impl as the application's provider of interface T. Call
// it from a package's Register method and name the interface explicitly, so
// the implementation registers under the interface and not under its
// concrete type:
//
//	contracts.Provide[contracts.Users](app, usersService{})
//
// A second Provide for one interface replaces the first, the way the PHP
// container's last binding wins.
func Provide[T any](app *laravel.Registrar, impl T) {
	registry(app).set(reflect.TypeFor[T](), impl)
}

// Use returns the implementation the application registered for interface T.
// Pass the context the handler, job or command already carries — it reaches
// the application the request belongs to, with its tenant's database, cache
// and storage. Use never panics: when no installed package provided the
// interface it answers a *MissingError naming the interface.
func Use[T any](ctx context.Context) (T, error) {
	var zero T

	reg, err := from(ctx)
	if err != nil {
		return zero, err
	}

	impl, ok := reg.lookup(reflect.TypeFor[T]())
	if !ok {
		return zero, &MissingError{Interface: reflect.TypeFor[T]().String()}
	}

	return impl.(T), nil
}

// Provider returns the implementation the application registered for
// interface T during package registration — the Register-time counterpart
// of Use, for code that runs while the application builds and no context
// exists yet (a package's Register method). It answers a *MissingError
// when no package that registered before it provided the interface, so a
// consumer that tolerates a missing provider — the PHP class_exists guard
// the auth settings provider ports — can check the error and skip.
//
// The implementation must have been provided by a package that registered
// earlier: laravel runs the packages' Register methods in the
// Options.Packages order, so list the providing package first.
func Provider[T any](app *laravel.Registrar) (T, error) {
	var zero T

	impl, ok := registry(app).lookup(reflect.TypeFor[T]())
	if !ok {
		return zero, &MissingError{Interface: reflect.TypeFor[T]().String()}
	}

	return impl.(T), nil
}

// MissingError reports that no installed package provided an interface.
type MissingError struct {
	// Interface names the interface that has no provider, for example
	// "contracts.Users". Interfaces are named after their providing
	// package, so the name says which package must call Provide.
	Interface string
}

// Error answers the message the error carries.
func (e *MissingError) Error() string {
	return fmt.Sprintf("contracts: no package provides %s: call contracts.Provide[%s](app, impl) in that package's Register and list the package in laravel.Options.Packages", e.Interface, e.Interface)
}

// set stores impl under t, replacing any earlier provider.
func (r *Registry) set(t reflect.Type, impl any) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.impls == nil {
		r.impls = map[reflect.Type]any{}
	}

	r.impls[t] = impl
}

// lookup returns the implementation stored under t.
func (r *Registry) lookup(t reflect.Type) (any, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	impl, ok := r.impls[t]

	return impl, ok
}

// registry returns the application's Registry, allocating it on first call.
// laravel.Builder registers it as a service of type *Registry once every
// package has registered, which is what Use reads back.
func registry(app *laravel.Registrar) *Registry {
	return laravel.Builder[Registry](app)
}

// from returns the application's Registry from ctx. laravel.ServicesOf
// panics when ctx carries no application or the contracts package is not
// installed; Use turns that panic into an error so a request never panics.
func from(ctx context.Context) (reg *Registry, err error) {
	defer func() {
		if p := recover(); p != nil {
			reg, err = nil, fmt.Errorf("contracts: the application carries no contracts registry: list contracts.New() in laravel.Options.Packages: %v", p)
		}
	}()

	return laravel.ServicesOf[*Registry](ctx), nil
}
