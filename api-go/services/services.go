// Package services builds the application-level services. laravel.Options
// wires New as its Services constructor, and the framework appends the single
// value New answers to the application's service list.
//
// The application registers itself: New answers the *laravel.App it is handed,
// so package code that runs in-process can reach the application and call
// console commands on it. The tenancy command runner (task 101105) does
// exactly that — it resolves the tenant by host, binds it with tenancy.Run and
// invokes laravel.App.Call — reading the application back with
// laravel.ServicesOf[*laravel.App]. There is no global container; services
// resolve by type from the context.
package services

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
)

// New builds the application-level services and answers the value
// laravel.Options.Services registers. It registers the application itself, so
// package code can reach *laravel.App from the context it carries.
func New(_ *config.Env, app *laravel.App) any {
	return app
}
