package identity

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/web"

	"app/auth"
)

// This file ports the first four actions of
// Ulams\Identity\Http\Controllers\Scim\ScimUsersController
// (api/packages/identity/src/Http/Controllers/Scim/ScimUsersController.php):
// the SCIM 2.0 Users endpoints (RFC 7644 3.2 to 3.4) — the list with
// filtering, pagination and the attributes/excludedAttributes projection, the
// POST search variant, the single user with the conditional-get, and the
// create. The replace, patch and destroy actions are a later task; the
// provisioners are task 101409 and the controller base is task 101415.
//
// The PHP controller extends ScimController and wraps every action in run(),
// which catches ScimError and renders it in the SCIM error format; the Go port
// needs no wrapper — ScimError implements web.Responder, so web.Fail renders
// every SCIM error as the SCIM document (port/packages/identity/deviations.md).
//
// The FILTERABLE constant is ported as ScimUserFilterAttributes
// (scim_filter_compiler.go); the listing, the projection and the ETag
// preconditions are the SCIM controller base (scim_controller.go).

// ScimUserIndex is the Go port of ScimUsersController::index: the user list,
// the search with the query string as its parameters.
func ScimUserIndex(r *web.Request) *web.Response {
	return scimUserSearch(r, scimUserQueryParams(r))
}

// ScimUserSearch is the Go port of ScimUsersController::search: the POST
// search variant. The body must list the SearchRequest schema URN; the
// attributes and excludedAttributes arrays are joined into the comma-separated
// strings the listing reads (the PHP searchBody).
func ScimUserSearch(r *web.Request) *web.Response {
	params, err := scimUserSearchBody(r)
	if err != nil {
		return web.Fail(err)
	}

	return scimUserSearch(r, params)
}

// ScimUserShow is the Go port of ScimUsersController::show: one user of the
// provider, with the conditional-get (If-None-Match / ETag) and the
// attributes/excludedAttributes projection. An id the provider did not
// provision answers the 404 ScimDirectory::user throws.
func ScimUserShow(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	user, ext, err := ScimUser(r, provider, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}

	resource, err := ScimPresentUser(r, provider, user, ext, ScimBase(r))
	if err != nil {
		return web.Fail(err)
	}

	if ScimNotModified(r, resource) {
		return web.NoContent().
			WithStatus(http.StatusNotModified).
			WithHeader("ETag", scimResourceVersion(resource))
	}

	query := r.URL.Query()

	return ScimResource(ScimProject(resource, query.Get("attributes"), query.Get("excludedAttributes")), http.StatusOK, nil)
}

// ScimUserStore is the Go port of ScimUsersController::store: the create. The
// body must list the User schema URN (UserMapper::parse with $requireSchema);
// the provisioner writes the account and its external id row, and the answer
// is the created resource as 201 with its Location and ETag headers (the PHP
// resource() for a created model).
func ScimUserStore(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	body, err := ScimBody(r)
	if err != nil {
		return web.Fail(err)
	}

	in, err := ScimParseUser(body, true)
	if err != nil {
		return web.Fail(err)
	}

	user, ext, _, err := NewUserProvisioner().Create(r, provider, *in)
	if err != nil {
		return web.Fail(err)
	}

	resource, err := ScimPresentUser(r, provider, &user, &ext, ScimBase(r))
	if err != nil {
		return web.Fail(err)
	}

	return ScimResource(resource, http.StatusCreated, nil)
}

// scimUserSearch is the Go port of the ScimUsersController::search body: the
// listing over the users the provider provisioned, ordered by users.id, each
// row presented with its external id row (the PHP ScimDirectory::external
// firstOrFail; the Go ScimExternal answers the db.NotFoundError that renders
// as the same 404).
func scimUserSearch(r *web.Request, params map[string]any) *web.Response {
	provider := ScimProvider(r)
	base := ScimBase(r)

	res, err := ScimListing(r, ScimUsers(provider), ScimUserFilterAttributes(), params, "users.id",
		func(ctx context.Context, user auth.User) (map[string]any, error) {
			ext, err := ScimExternal(ctx, provider, ExternalIdUser, user.ID)
			if err != nil {
				return nil, err
			}

			return ScimPresentUser(ctx, provider, &user, ext, base)
		})
	if err != nil {
		return web.Fail(err)
	}

	return res
}

// scimUserQueryParams answers the request's query string as the parameters map
// the listing reads: the PHP $request->query(), the first value of each key.
func scimUserQueryParams(r *web.Request) map[string]any {
	values := r.URL.Query()
	params := make(map[string]any, len(values))
	for key, vals := range values {
		if len(vals) > 0 {
			params[key] = vals[0]
		}
	}

	return params
}

// scimUserSearchBody is the Go port of ScimUsersController::searchBody: the
// JSON object of the POST search body. The body must list the SearchRequest
// schema URN (the PHP in_array over the schemas, strict), and the attributes
// and excludedAttributes arrays are joined into comma-separated strings (the
// PHP implode of the string entries); a value that is already a string passes
// through untouched.
func scimUserSearchBody(r *web.Request) (map[string]any, error) {
	body, err := ScimBody(r)
	if err != nil {
		return nil, err
	}

	listed := false
	if schemas, ok := body["schemas"].([]any); ok {
		for _, entry := range schemas {
			if text, ok := entry.(string); ok && text == ScimSearchRequestSchema {
				listed = true

				break
			}
		}
	}
	if !listed {
		return nil, ScimInvalidSyntax("The request must list " + ScimSearchRequestSchema + " in schemas.")
	}

	for _, key := range []string{"attributes", "excludedAttributes"} {
		if list, ok := body[key].([]any); ok {
			var names []string
			for _, entry := range list {
				if text, ok := entry.(string); ok {
					names = append(names, text)
				}
			}
			body[key] = strings.Join(names, ",")
		}
	}

	return body, nil
}