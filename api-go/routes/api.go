package routes

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/passport"
)

func API(route *routing.Router, cfg *config.Config) {
	route.Get("/version", version)

	// The minimal route the passport request guard is proved against: it
	// answers with the user the bearer token authenticated, the way the PHP
	// auth:api routes answer for the signed-in user.
	route.Middleware(passport.Auth).Get("/me", me).Name("me")
}

func version(*web.Request) *web.Response {
	return web.JSON(map[string]string{"laravel": laravel.Version})
}

func me(r *web.Request) *web.Response {
	return web.JSON(passport.User(r))
}
