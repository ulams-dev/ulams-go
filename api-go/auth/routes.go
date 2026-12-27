package auth

import (
	"strconv"
	"strings"

	fauth "go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/rate"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/passport"
	"app/tenancy"
)

// This file is the auth package's route registration skeleton (task
// 101312): the API group the handler tasks (101313 onward) register the
// package's routes on, the route-group helpers they reuse, and the named
// rate limiters the PHP UlamsAuthServiceProvider::boot defines with
// RateLimiter::for (lines 118-127).
//
// The global middleware is not here: the provider (package.go) prepends
// StripTokenPrefix to the global stack and attaches the optional passport
// guard, RecordAgentAudit and EnforceTokenScopes to the API stack, the
// Go counterpart of the PHP RouteMatched listener that appends the two to
// every matched route. A route registered here therefore already runs
// behind them; it only adds what the package inventory's route table names
// for it — the auth guard (the AuthedRoute group), the permission check
// (permissions.Require / permissions.RequireAny) and the throttle.

// The named rate limiters. The framework has no named-limiter registry: a
// limiter is a middleware value whose bucket isolates its counter, attached
// to the routes the PHP throttle middleware names. The framework's
// middleware.Throttle counts in the application's shared cache under a
// bucket plus a signed-in-user-or-IP key — the same keying the PHP limiters
// use (->by('device-code:' . $r->ip()) for the public endpoints,
// ->by('device-approve:' . ($r->user('api')?->getAuthIdentifier() ??
// $r->ip())) for the signed-in ones) — but its key is static, so two
// tenants that share an address, or carry the same user id in their own
// databases, would share one counter. The PHP limiters keep their counters
// apart because every tenant's cache keys carry the tenant's redis prefix
// (ulams_{slug}_). TenantThrottle below adds the tenant to the key, the Go
// counterpart of that prefix, so the counters stay per tenant the way the
// PHP named limiters' do. The bucket names match the PHP limiter names. See
// port/packages/auth/deviations.md.

// TenantThrottle is the Go counterpart of the PHP named rate limiters
// (RateLimiter::for in UlamsAuthServiceProvider::boot). It counts requests
// under a named bucket, per tenant, per signed-in user or per IP address,
// following the framework's middleware.Throttle: a token bucket that
// answers 429 with a Retry-After header over the limit and
// X-RateLimit-Limit and X-RateLimit-Remaining headers on every response.
//
// The tenant joins the key because the framework counts in the
// application's shared cache: two tenants that share an address, or carry
// the same user id, would otherwise share one counter. The PHP limiters
// keep their counters apart the same way — every tenant's cache keys carry
// the tenant's redis prefix.
type TenantThrottle struct {
	// Bucket names the counter: the PHP limiter's name, so the counters
	// stay apart the way the PHP named limiters do.
	Bucket string
	// Limit is the rate limit, the PHP Limit::perMinute(N).
	Limit rate.Limit
}

// Handle counts the request against the bucket and answers the framework's
// 429 when the bucket is exhausted.
func (m TenantThrottle) Handle(r *web.Request, next web.Next) *web.Response {
	quota, err := rate.Attempt(r, m.key(r), m.Limit)
	if err != nil {
		return web.Fail(err)
	}

	res := next(r)

	// An inner throttle, or the handler's own rate limit, may have left
	// fewer requests than this one, and the client should see the fewest.
	if reported, err := strconv.Atoi(res.Header.Get("X-RateLimit-Remaining")); err == nil && reported <= quota.Remaining {
		return res
	}
	res.Header.Set("X-RateLimit-Limit", strconv.Itoa(quota.Limit))
	res.Header.Set("X-RateLimit-Remaining", strconv.Itoa(quota.Remaining))

	return res
}

// key names whose requests count together: the bucket, the tenant, and the
// signed-in user or the IP address — the framework Throttle's key with the
// tenant added, the Go counterpart of the PHP per-tenant cache prefix.
func (m TenantThrottle) key(r *web.Request) string {
	var key strings.Builder
	key.WriteString("throttle|bucket:")
	key.WriteString(strconv.Quote(m.Bucket))
	if tenant, ok := tenancy.From(r.Context()); ok {
		key.WriteString("|tenant:")
		key.WriteString(strconv.FormatInt(tenant.ID, 10))
	}
	if user := fauth.ID(r); user != "" {
		key.WriteString("|user:")
		key.WriteString(user)
	} else {
		key.WriteString("|ip:")
		key.WriteString(r.IP())
	}

	return key.String()
}

// DeviceCodeThrottle is the Go counterpart of the PHP named rate limiter
// 'ulams-device-code' (RateLimiter::for in UlamsAuthServiceProvider::boot):
// 10 requests per minute, counted per IP address. The PHP comment explains
// the bucket: unnamed throttle:N,M limiters on the same host and IP share
// one counter, so the CLI's 5 s polling would eat the code budget of every
// other login from the same address.
func DeviceCodeThrottle() TenantThrottle {
	return TenantThrottle{Bucket: "ulams-device-code", Limit: rate.PerMinute(10)}
}

// DeviceTokenThrottle is the Go counterpart of the PHP named rate limiter
// 'ulams-device-token': 60 requests per minute, counted per IP address.
func DeviceTokenThrottle() TenantThrottle {
	return TenantThrottle{Bucket: "ulams-device-token", Limit: rate.PerMinute(60)}
}

// SocialLoginThrottle is the Go counterpart of the PHP named rate limiter
// 'ulams-social-login' (ADR 0121): 30 requests per minute, counted per IP
// address. The redirect and the callback share the bucket, the PHP comment
// says.
func SocialLoginThrottle() TenantThrottle {
	return TenantThrottle{Bucket: "ulams-social-login", Limit: rate.PerMinute(30)}
}

// SocialExchangeThrottle is the Go counterpart of the PHP named rate
// limiter 'ulams-social-exchange': 30 requests per minute, counted per IP
// address. The code exchange has its own bucket, apart from the login one.
func SocialExchangeThrottle() TenantThrottle {
	return TenantThrottle{Bucket: "ulams-social-exchange", Limit: rate.PerMinute(30)}
}

// DeviceApproveThrottle is the Go counterpart of the PHP named rate
// limiter 'ulams-device-approve': the ulams_auth.device_approve_per_minute
// config (the env AUTH_DEVICE_APPROVE_PER_MINUTE, 5 by default) requests
// per minute, counted per signed-in user — the lookups and the answers
// share the bucket. The limit is read at registration, after the provider
// has read the static config (loadStaticConfig), the way the PHP limiter
// reads config() at boot.
func DeviceApproveThrottle() TenantThrottle {
	return TenantThrottle{Bucket: "ulams-device-approve", Limit: rate.PerMinute(DeviceApprovePerMinute())}
}

// PublicRoute returns the router for the package's public routes: the
// routes the PHP routes.php registers without the auth:api guard — meta,
// the device code and token endpoints, register, login, registerable-groups,
// the password and social routes, the email verification route and the
// profile deletion confirmation. They still run behind the global
// middleware (StripTokenPrefix, the optional passport guard,
// RecordAgentAudit, EnforceTokenScopes, attached by the provider) and add
// only the throttle the inventory's route table names for them.
func PublicRoute(route *routing.Router) *routing.Router {
	return route
}

// AuthedRoute returns the router for the package's authenticated routes:
// the routes the PHP routes.php registers behind the auth:api guard. The
// guard authenticates the bearer token and answers the 401
// {"message":"Unauthenticated."} without one; the permission check
// (permissions.Require / permissions.RequireAny) and the throttle follow
// it, the PHP order — the guard first, then the RouteMatched-appended
// middleware, then the route's own checks.
//
// The guard is the required passport.Auth, not the optional one the API
// stack carries: the API stack's optional guard lets guests through so
// RecordAgentAudit and EnforceTokenScopes never panic on a context no
// guard has touched, and this group is what answers the 401 for them.
func AuthedRoute(route *routing.Router) *routing.Router {
	return route.Middleware(passport.Auth)
}

// routes registers the auth package's routes on the API group. The PHP
// routes.php wraps every route in Route::group(['prefix' => 'api']); the
// Go API group carries the /api prefix already, so the package's routes
// register here directly.
//
// The handler tasks (101313 onward) add the routes the inventory's route
// table names, on the groups above and behind the middleware helpers in
// this file:
//
//   - the public routes (meta, the device code and token, register, login,
//     registerable-groups, the password, social and email-verification
//     routes, the profile deletion confirmation) on PublicRoute, each
//     behind its throttle (DeviceCodeThrottle, DeviceTokenThrottle,
//     SocialLoginThrottle, SocialExchangeThrottle) and, for register, the
//     RegistrationEnabled middleware;
//   - the authenticated routes (the token and admin-token endpoints, the
//     device approval, the profile, the admin users and user groups,
//     logout, refresh, email resend, impersonate) on AuthedRoute, behind
//     DeviceApproveThrottle where the PHP throttle names it and the
//     permission checks the policies carry
//     (permissions.Require / permissions.RequireAny).
//
// The standard unnamed throttle:60,1 the PHP routes carry is a
// TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)}: every
// route carrying it shares one counter per tenant, per user or IP — the
// same sharing the PHP unnamed limiters have, and per tenant the way the
// PHP per-tenant cache prefix keeps them.
func routes(route *routing.Router, cfg *config.Config) {
	// The public routes the PHP routes.php registers on the api group
	// without the auth:api guard (task 101313): the capability document
	// behind the unnamed throttle:60,1 limiter, and the register and login
	// endpoints. The register route carries the RegistrationEnabled
	// middleware the PHP route carries (Ulams\Auth\Http\Middleware\
	// RegistrationEnabled); the login route carries none.
	PublicRoute(route).Get("/meta", Meta).
		Name("meta").
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})
	PublicRoute(route).Post("/auth/register", Register).
		Name("register.api").
		Middleware(RegistrationEnabled{})
	PublicRoute(route).Post("/auth/login", Login).
		Name("login.api")

	// The authenticated route the PHP routes.php registers behind the
	// auth:api guard on the auth prefix (task 101313): the logout endpoint,
	// which revokes the caller's token and fires the Logout event.
	AuthedRoute(route).Post("/auth/logout", Logout).
		Name("logout.api")

	// The password and e-mail verification routes the PHP routes.php
	// registers on the auth prefix (task 101314): the forgot and reset
	// password endpoints (public; the forgot handler carries the guest-only
	// authorize() check itself), the e-mail verification endpoint (public;
	// the id and hash path parameters are the manual signature the
	// controller checks) and the resend endpoint behind the auth:api guard
	// and the unnamed throttle:6,1 limiter, the PHP middleware pair.
	//
	// The reset endpoint carries no route name, unlike the PHP route's
	// password.reset: the framework reserves that name for the reset page
	// route and refuses to start when the route it finds lacks the {token}
	// parameter the reset links fill (the framework's authguard page
	// check). This endpoint takes the token in the body, and the reset mail
	// links to the front's reset page (ResetPasswordURL), so no page route
	// carries the name; the framework's naming-pages guide names only the
	// pages an application has. See port/packages/auth/deviations.md.
	PublicRoute(route).Post("/auth/password/forgot", ForgotPassword)
	PublicRoute(route).Post("/auth/password/reset", ResetPassword)
	PublicRoute(route).Get("/auth/email/verify/{id}/{hash}", VerifyEmail).
		Name("verification.verify")
	AuthedRoute(route).Post("/auth/email/resend", ResendEmailVerification).
		Name("verification.send").
		Middleware(TenantThrottle{Bucket: "throttle:6,1", Limit: rate.PerMinute(6)})

	// The social login routes the PHP routes.php registers on the auth
	// prefix's social group (task 101316): the provider redirect and the
	// callback behind the ulams-social-login limiter (they share the bucket,
	// the PHP comment says), the one-time code exchange behind the
	// ulams-social-exchange limiter — redeemed by the front end's server with
	// the verifier of the browser that started the login — and the pre-user
	// completion behind no throttle, the PHP route's middleware. None of the
	// four carries a route name, unlike the PHP routes: the social group
	// names none of them.
	PublicRoute(route).Get("/auth/social/{provider}", SocialRedirect).
		Middleware(SocialLoginThrottle())
	PublicRoute(route).Get("/auth/social/{provider}/callback", SocialCallback).
		Middleware(SocialLoginThrottle())
	PublicRoute(route).Post("/auth/social/exchange", SocialExchange).
		Middleware(SocialExchangeThrottle())
	PublicRoute(route).Post("/auth/social/complete/{token}", CompleteSocialData)

	// The registerable-groups and refresh endpoints the PHP routes.php
	// registers on the auth prefix (task 101317): the public list of the
	// registerable groups, behind no guard and no throttle — the PHP route
	// carries neither — and the token refresh behind the auth:api guard,
	// the PHP middleware pair on the refresh route. Neither carries a route
	// name, unlike the PHP routes.
	PublicRoute(route).Get("/auth/registerable-groups", RegisterableGroups)
	AuthedRoute(route).Get("/auth/refresh", Refresh)

	// The impersonate endpoint the PHP routes.php registers on the
	// admin/auth prefix behind the auth:api guard (task 101337): the
	// signed-in user's impersonation of another user. The UserPolicy@
	// impersonate check runs inside the handler (handlers_public.go), the
	// PHP ImpersonateRequest::authorize() does.
	AuthedRoute(route).Post("/admin/auth/impersonate", Impersonate).
		Name("impersonate")

	// The profile self-management routes the PHP routes.php registers behind
	// the auth:api guard on the profile prefix (task 101318): the signed-in
	// user's profile (GET and PUT /profile/me), the auth data update
	// (PUT /profile/me-auth) and the password change (PUT /profile/password).
	// None carries a route name or a throttle, the PHP routes' middleware.
	// The UserPolicy@view and @update (self) checks run inside the handlers
	// (handlers_profile.go), the PHP FormRequests' authorize() methods.
	AuthedRoute(route).Get("/profile/me", Me)
	AuthedRoute(route).Put("/profile/me", Update)
	AuthedRoute(route).Put("/profile/me-auth", UpdateAuthData)
	AuthedRoute(route).Put("/profile/password", UpdatePassword)

	// The profile interests and settings routes the PHP routes.php
	// registers behind the auth:api guard on the profile prefix (task
	// 101319): the interests replacement (PUT /profile/interests) and the
	// settings read and write (GET and PUT /profile/settings). None
	// carries a route name or a throttle, the PHP routes' middleware. The
	// UserPolicy@updateInterests and @updateSettings (self) checks run
	// inside the handlers (handlers_profile_interests.go), the PHP
	// FormRequests' authorize() methods; the settings read carries no
	// policy check, the PHP route's middleware.
	AuthedRoute(route).Put("/profile/interests", Interests)
	AuthedRoute(route).Get("/profile/settings", Settings)
	AuthedRoute(route).Put("/profile/settings", SettingsUpdate)

	// The profile self-deletion routes the PHP routes.php registers on the
	// profile prefix (task 101320): the signed-in user's deletion
	// (DELETE /profile, the soft delete plus the AccountDeleted event) and
	// the deletion request (POST /profile/delete/init, the
	// delete_user_token plus the AccountDeletionRequested confirmation
	// e-mail) behind the auth:api guard. The UserPolicy@delete checks run
	// inside the handlers (handlers_profile_deletion.go), the PHP
	// FormRequests' authorize() methods. None carries a route name or a
	// throttle, the PHP routes' middleware.
	AuthedRoute(route).Delete("/profile", DeleteProfile)
	AuthedRoute(route).Post("/profile/delete/init", InitProfileDeletion)

	// The profile deletion confirmation the PHP routes.php registers
	// without the auth:api guard (task 101320): the public route that
	// carries the user id and the deletion token in the URL. It carries
	// the PHP route's whereNumber('userId') constraint through the Where
	// constraint — a non-numeric user id answers the 404 the route mismatch
	// does — and the PHP route's name, profile.delete.confirmation.
	PublicRoute(route).Get("/profile/delete/{userId}/{token}", ConfirmDeletionProfile).
		Where("userId", routing.Number).
		Name("profile.delete.confirmation")

	// The avatar routes the PHP routes.php registers behind the auth:api
	// guard (task 101321): the signed-in user's avatar upload and deletion
	// on the profile prefix, and the admin's upload and deletion of another
	// user's avatar on the admin users prefix. The UserPolicy@update checks
	// run inside the handlers (handlers_avatar.go), the PHP FormRequests'
	// authorize() methods; the profile deletion carries no policy check,
	// the PHP route's plain Request. None carries a route name or a
	// throttle, the PHP routes' middleware.
	AuthedRoute(route).Post("/profile/upload-avatar", UploadAvatar)
	AuthedRoute(route).Delete("/profile/delete-avatar", DeleteAvatar)
	AuthedRoute(route).Post("/admin/users/{id}/avatar", AdminUserAvatarUpload)
	AuthedRoute(route).Delete("/admin/users/{id}/avatar", AdminUserAvatarDelete)

	// The signed-in user's own scoped token routes the PHP routes.php
	// registers behind the auth:api guard and the unnamed throttle:60,1
	// limiter (task 101322, ADR 0074): the token list (GET /auth/tokens),
	// the token issuance (POST /auth/tokens) and the current token
	// description (GET /auth/tokens/current). None carries a route name,
	// the PHP routes' middleware. The ApiTokenPolicy@viewAny and @create
	// checks run inside the handlers (handlers_user_tokens.go), the PHP
	// FormRequests' authorize() methods; the current route carries no
	// policy check, the PHP request's authorize() only requires a
	// signed-in user.
	AuthedRoute(route).Get("/auth/tokens", ListTokens).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})
	AuthedRoute(route).Post("/auth/tokens", CreateToken).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})
	AuthedRoute(route).Get("/auth/tokens/current", CurrentToken).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})

	// The user scoped-token management routes the PHP routes.php registers
	// behind the auth:api guard and the unnamed throttle:60,1 limiter
	// (task 101323, ADR 0074): the revocation (DELETE /auth/tokens/{id}),
	// the rate-limit update (PATCH /auth/tokens/{id}) and the usage read
	// (GET /auth/tokens/{id}/usage). None carries a route name, the PHP
	// routes' middleware. The ApiTokenPolicy@delete, @update and
	// @viewUsage checks run inside the handlers
	// (handlers_user_token_manage.go), the PHP FormRequests' authorize()
	// methods; the {id} parameter carries no route constraint — the PHP
	// route has none either — the handler checks it against the PHP
	// TokenInRouteRequest's pattern and answers the 404.
	AuthedRoute(route).Delete("/auth/tokens/{id}", RevokeToken).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})
	AuthedRoute(route).Patch("/auth/tokens/{id}", UpdateToken).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})
	AuthedRoute(route).Get("/auth/tokens/{id}/usage", TokenUsage).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})

	// The admin scoped-token routes the PHP routes.php registers behind
	// the auth:api guard and the unnamed throttle:60,1 limiter (task
	// 101324, ADR 0074): the admin list (GET /admin/tokens), the admin
	// revocation (DELETE /admin/tokens/{id}) and the admin rate-limit
	// update (PATCH /admin/tokens/{id}). None carries a route name, the
	// PHP routes' middleware. The ApiTokenPolicy@manage, @delete and
	// @update checks run inside the handlers
	// (handlers_admin_tokens.go), the PHP FormRequests' authorize()
	// methods; the {id} parameter carries no route constraint — the PHP
	// route has none either — the handler checks it against the PHP
	// TokenInRouteRequest's pattern and answers the 404.
	AuthedRoute(route).Get("/admin/tokens", AdminListTokens).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})
	AuthedRoute(route).Delete("/admin/tokens/{id}", AdminRevokeToken).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})
	AuthedRoute(route).Patch("/admin/tokens/{id}", AdminUpdateToken).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})

	// The admin token audit routes the PHP routes.php registers behind
	// the auth:api guard and the unnamed throttle:60,1 limiter (task
	// 101325, ADR 0074): the token's usage read (GET
	// /admin/tokens/{id}/usage), the token's agent audit log (GET
	// /admin/tokens/{id}/audit) and the whole agent audit log (GET
	// /admin/agent-audit). None carries a route name, the PHP routes'
	// middleware. The ApiTokenPolicy@viewUsage, @viewAudit and @manage
	// checks run inside the handlers
	// (handlers_admin_token_audit.go), the PHP FormRequests' authorize()
	// methods; the {id} parameter carries no route constraint — the PHP
	// route has none either — the handler checks it against the PHP
	// TokenInRouteRequest's pattern and answers the 404.
	AuthedRoute(route).Get("/admin/tokens/{id}/usage", AdminTokenUsage).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})
	AuthedRoute(route).Get("/admin/tokens/{id}/audit", AdminTokenAudit).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})
	AuthedRoute(route).Get("/admin/agent-audit", AgentAudit).
		Middleware(TenantThrottle{Bucket: "throttle:60,1", Limit: rate.PerMinute(60)})

	// The admin user read and create routes the PHP routes.php registers
	// behind the auth:api guard on the admin users prefix (task 101326):
	// the user list (GET /admin/users), the user create (POST
	// /admin/users) and the single user read (GET /admin/users/{id}).
	// None carries a route name or a throttle, the PHP routes' middleware.
	// The UserPolicy@viewAny, @create and @view checks run inside the
	// handlers (handlers_admin_users_read.go), the PHP FormRequests'
	// authorize() methods; the getUser route resolves the route user
	// before the policy check, the PHP UserGetRequest::authorize() does.
	AuthedRoute(route).Get("/admin/users", ListUsers)
	AuthedRoute(route).Post("/admin/users", AdminCreateUser)
	AuthedRoute(route).Get("/admin/users/{id}", AdminGetUser)

	// The admin user update and delete routes the PHP routes.php registers
	// behind the auth:api guard on the admin users prefix (task 101327):
	// the partial update (PATCH /admin/users/{id}), the full update (PUT
	// /admin/users/{id}) and the delete (DELETE /admin/users/{id}, the soft
	// delete plus the AccountDeleted event). None carries a route name or a
	// throttle, the PHP routes' middleware. The UserPolicy@update and
	// @delete checks run inside the handlers
	// (handlers_admin_users_write.go), the PHP FormRequests' authorize()
	// methods; the route user resolves before the policy check, the PHP
	// AbstractUserIdInRouteRequest::getRouteUser does.
	AuthedRoute(route).Patch("/admin/users/{id}", AdminPartialUpdateUser)
	AuthedRoute(route).Put("/admin/users/{id}", AdminUpdateUser)
	AuthedRoute(route).Delete("/admin/users/{id}", AdminDeleteUser)

	// The admin user settings routes the PHP routes.php registers behind
	// the auth:api guard on the admin users prefix (task 101328): the
	// settings read (GET /admin/users/{id}/settings), the partial update
	// (PATCH /admin/users/{id}/settings) and the replacement (PUT
	// /admin/users/{id}/settings). None carries a route name or a
	// throttle, the PHP routes' middleware. The UserPolicy@view and
	// @updateSettings checks run inside the handlers
	// (handlers_admin_user_settings.go), the PHP FormRequests'
	// authorize() methods; the route user resolves before the policy
	// check, the PHP AbstractUserIdInRouteRequest::getRouteUser does.
	AuthedRoute(route).Get("/admin/users/{id}/settings", AdminListUserSettings)
	AuthedRoute(route).Patch("/admin/users/{id}/settings", AdminPatchUserSettings)
	AuthedRoute(route).Put("/admin/users/{id}/settings", AdminPutUserSettings)

	// The admin user interests routes the PHP routes.php registers behind
	// the auth:api guard on the admin users prefix (task 101329): the
	// interests list (GET /admin/users/{id}/interests), the interests
	// replacement (PUT /admin/users/{id}/interests), the single interest
	// add (POST /admin/users/{id}/interests) and the single interest
	// delete (DELETE /admin/users/{id}/interests/{interest_id}). None
	// carries a route name or a throttle, the PHP routes' middleware. The
	// UserPolicy@view and @updateInterests checks run inside the handlers
	// (handlers_admin_user_interests.go), the PHP FormRequests'
	// authorize() methods; the route user resolves before the policy
	// check, the PHP AbstractUserIdInRouteRequest::getRouteUser does.
	AuthedRoute(route).Get("/admin/users/{id}/interests", AdminListUserInterests)
	AuthedRoute(route).Put("/admin/users/{id}/interests", AdminUpdateUserInterests)
	AuthedRoute(route).Post("/admin/users/{id}/interests", AdminAddUserInterest)
	AuthedRoute(route).Delete("/admin/users/{id}/interests/{interest_id}", AdminDeleteUserInterest)

	// The admin user group read routes the PHP routes.php registers behind
	// the auth:api guard on the admin user-groups prefix (task 101330): the
	// group list (GET /admin/user-groups), the group tree (GET
	// /admin/user-groups/tree), the groups with their users (GET
	// /admin/user-groups/users) and the single group read (GET
	// /admin/user-groups/{id}). None carries a route name or a throttle,
	// the PHP routes' middleware. The GroupPolicy@viewAny and @view checks
	// run inside the handlers (handlers_user_groups_read.go), the PHP
	// FormRequests' authorize() methods; the getGroup route resolves the
	// route group before the policy check, the PHP
	// AbstractGroupIdInRouteRequest::getGroupFromRoute does. The static
	// tree and users segments register before the {id} segment so they
	// never match it.
	AuthedRoute(route).Get("/admin/user-groups", ListUserGroups)
	AuthedRoute(route).Get("/admin/user-groups/tree", ListUserGroupsTree)
	AuthedRoute(route).Get("/admin/user-groups/users", ListUserGroupsWithUsers)
	AuthedRoute(route).Get("/admin/user-groups/{id}", GetUserGroup)

	// The admin user group write routes the PHP routes.php registers behind
	// the auth:api guard on the admin user-groups prefix (task 101331): the
	// group create (POST /admin/user-groups), the group update (PUT and
	// PATCH /admin/user-groups/{id} — the PHP routes map both verbs to the
	// same updateGroup handler and the port maps them to the same handler
	// too) and the group delete (DELETE /admin/user-groups/{id}, the soft
	// delete). None carries a route name or a throttle, the PHP routes'
	// middleware. The GroupPolicy@create, @update and @delete checks run
	// inside the handlers (handlers_user_groups_write.go), the PHP
	// FormRequests' authorize() methods; the update and delete routes
	// resolve the route group before the policy check, the PHP
	// AbstractGroupIdInRouteRequest::getGroupFromRoute does.
	AuthedRoute(route).Post("/admin/user-groups", CreateUserGroup)
	AuthedRoute(route).Put("/admin/user-groups/{id}", UpdateUserGroup)
	AuthedRoute(route).Patch("/admin/user-groups/{id}", UpdateUserGroup)
	AuthedRoute(route).Delete("/admin/user-groups/{id}", DeleteUserGroup)

	// The admin user group member routes the PHP routes.php registers
	// behind the auth:api guard on the admin user-groups prefix (task
	// 101332): the member add (POST /admin/user-groups/{id}/members/) and
	// the member remove (DELETE /admin/user-groups/{id}/members/
	// {user_id}). None carries a route name or a throttle, the PHP routes'
	// middleware. The GroupPolicy@addMember and @removeMember checks run
	// inside the handlers (handlers_user_groups_members.go), the PHP
	// FormRequests' authorize() methods; the route group resolves before
	// the policy check, the PHP
	// AbstractGroupIdInRouteRequest::getGroupFromRoute does. The PHP add
	// route carries the trailing slash; the Go kernel drops a trailing
	// slash from the request path, so the route registers without it and
	// both /members and /members/ reach the handler (see
	// port/packages/auth/deviations.md).
	AuthedRoute(route).Post("/admin/user-groups/{id}/members", AddUserGroupMember)
	AuthedRoute(route).Delete("/admin/user-groups/{id}/members/{user_id}", RemoveUserGroupMember)

	// The RFC 8628 device login public routes the PHP routes.php registers
	// without the auth:api guard (task 101333, ADR 0075): the device
	// authorization start (POST /auth/device/code) behind the
	// ulams-device-code limiter and the token poll (POST /auth/device/token)
	// behind the ulams-device-token limiter. Both carry the PHP route names,
	// auth.device.code and auth.device.token — the meta endpoint's deviceLogin
	// flag reads auth.device.code through urls.Has. The handlers
	// (handlers_device_public.go) answer the flat RFC 8628 JSON, not the
	// compat envelope.
	PublicRoute(route).Post("/auth/device/code", DeviceCode).
		Name("auth.device.code").
		Middleware(DeviceCodeThrottle())
	PublicRoute(route).Post("/auth/device/token", DeviceToken).
		Name("auth.device.token").
		Middleware(DeviceTokenThrottle())

	// The RFC 8628 device login approval routes the PHP routes.php
	// registers behind the auth:api guard and the ulams-device-approve
	// limiter (task 101334, ADR 0075): the pending request read (GET
	// /auth/device/requests/{user_code}), the approval (POST …/approve) and
	// the denial (POST …/deny). All three carry the PHP route names,
	// auth.device.show, auth.device.approve and auth.device.deny, and the
	// PHP route group's user_code constraint ([A-Za-z0-9-]{4,16}) through
	// the Where constraint — a user code outside the constraint answers the
	// 404 the route mismatch does, the PHP route's behaviour. The
	// DeviceAuthorizationPolicy@view, @approve and @deny checks (the
	// isPending gate) run inside the handlers
	// (handlers_device_approval.go), the PHP FormRequests' authorize()
	// methods; the pending request resolves before the policy check, the
	// PHP DeviceRequestInRouteRequest::authorization() does.
	deviceRequests := AuthedRoute(route).Where("user_code", routing.Matches("[A-Za-z0-9-]{4,16}"))
	deviceRequests.Get("/auth/device/requests/{user_code}", ShowDeviceRequest).
		Name("auth.device.show").
		Middleware(DeviceApproveThrottle())
	deviceRequests.Post("/auth/device/requests/{user_code}/approve", ApproveDeviceRequest).
		Name("auth.device.approve").
		Middleware(DeviceApproveThrottle())
	deviceRequests.Post("/auth/device/requests/{user_code}/deny", DenyDeviceRequest).
		Name("auth.device.deny").
		Middleware(DeviceApproveThrottle())
}
