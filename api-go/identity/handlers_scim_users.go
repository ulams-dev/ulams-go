package identity

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/auth"
)

// This file ports the seven actions of
// Ulams\Identity\Http\Controllers\Scim\ScimUsersController
// (api/packages/identity/src/Http/Controllers/Scim/ScimUsersController.php):
// the SCIM 2.0 Users endpoints (RFC 7644 3.2 to 3.6) — the list with
// filtering, pagination and the attributes/excludedAttributes projection, the
// POST search variant, the single user with the conditional-get, the create,
// the full replace (PUT), the RFC 7644 PATCH and the destroy. The
// provisioners are task 101409, the PATCH applier task 101408 and the
// controller base task 101415; the replace, patch and destroy actions port in
// task 101418.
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
	return scimUserSearch(r, scimQueryParams(r))
}

// ScimUserSearch is the Go port of ScimUsersController::search: the POST
// search variant. The body must list the SearchRequest schema URN; the
// attributes and excludedAttributes arrays are joined into the comma-separated
// strings the listing reads (the PHP searchBody).
func ScimUserSearch(r *web.Request) *web.Response {
	params, err := scimSearchBody(r)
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

// ScimUserReplace is the Go port of ScimUsersController::replace: PUT
// /Users/{id}, the full replace (RFC 7644 3.5.1). The If-Match precondition
// guards it; a body that carries a different id answers the mutability error;
// the body must list the User schema URN (UserMapper::parse with
// $requireSchema); the provisioner replaces what the document carries, and
// the answer is the updated resource.
func ScimUserReplace(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	user, ext, err := ScimUser(r, provider, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}

	base := ScimBase(r)

	current, err := ScimPresentUser(r, provider, user, ext, base)
	if err != nil {
		return web.Fail(err)
	}
	if err := ScimAssertMatch(r, current); err != nil {
		return web.Fail(err)
	}

	body, err := ScimBody(r)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP isset($body['id']) check: a null id is not set, and the id of
	// the resource cannot change (the PHP (string) casts on both sides).
	if raw, ok := body["id"]; ok && raw != nil && scimString(raw) != strconv.FormatInt(user.ID, 10) {
		return web.Fail(ScimMutability("The id cannot be changed."))
	}

	in, err := ScimParseUser(body, true)
	if err != nil {
		return web.Fail(err)
	}

	updated, err := NewUserProvisioner().Update(r, provider, user, ext, *in)
	if err != nil {
		return web.Fail(err)
	}

	fresh, err := ScimExternal(r, provider, ExternalIdUser, updated.ID)
	if err != nil {
		return web.Fail(err)
	}

	resource, err := ScimPresentUser(r, provider, &updated, fresh, base)
	if err != nil {
		return web.Fail(err)
	}

	return ScimResource(resource, http.StatusOK, nil)
}

// ScimUserPatch is the Go port of ScimUsersController::patch: PATCH
// /Users/{id}, the RFC 7644 3.5.2 partial update. The If-Match precondition
// guards it; every operation is applied to a copy of the current
// representation (nothing is written unless all of them work, the PHP
// comment); the changed representation is parsed without the schema
// requirement (UserMapper::parse with $requireSchema false — the applier's
// output carries the resource's own schemas) and written by the provisioner.
func ScimUserPatch(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	user, ext, err := ScimUser(r, provider, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}

	base := ScimBase(r)

	current, err := ScimPresentUser(r, provider, user, ext, base)
	if err != nil {
		return web.Fail(err)
	}
	if err := ScimAssertMatch(r, current); err != nil {
		return web.Fail(err)
	}

	body, err := ScimBody(r)
	if err != nil {
		return web.Fail(err)
	}

	changed, err := ScimUserPatchApplier().Apply(current, body)
	if err != nil {
		return web.Fail(err)
	}

	in, err := ScimParseUser(changed, false)
	if err != nil {
		return web.Fail(err)
	}

	updated, err := NewUserProvisioner().Update(r, provider, user, ext, *in)
	if err != nil {
		return web.Fail(err)
	}

	fresh, err := ScimExternal(r, provider, ExternalIdUser, updated.ID)
	if err != nil {
		return web.Fail(err)
	}

	resource, err := ScimPresentUser(r, provider, &updated, fresh, base)
	if err != nil {
		return web.Fail(err)
	}

	return ScimResource(resource, http.StatusOK, nil)
}

// ScimUserDestroy is the Go port of ScimUsersController::destroy: DELETE
// /Users/{id}. The If-Match precondition guards it; the provisioner deletes
// the user — deactivating and unlinking by default, or anonymising per
// ulams_identity.scim.delete_behaviour — and the answer is the empty 204 the
// PHP response('', 204) carries.
func ScimUserDestroy(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	user, ext, err := ScimUser(r, provider, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}

	current, err := ScimPresentUser(r, provider, user, ext, ScimBase(r))
	if err != nil {
		return web.Fail(err)
	}
	if err := ScimAssertMatch(r, current); err != nil {
		return web.Fail(err)
	}

	if err := NewUserProvisioner().Delete(r, provider, user, ext); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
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

// scimQueryParams answers the request's query string as the parameters map
// the listing reads: the PHP $request->query(), the first value of each key.
// The SCIM controllers' index actions all read their parameters this way.
func scimQueryParams(r *web.Request) map[string]any {
	values := r.URL.Query()
	params := make(map[string]any, len(values))
	for key, vals := range values {
		if len(vals) > 0 {
			params[key] = vals[0]
		}
	}

	return params
}

// scimSearchBody is the Go port of the SCIM controllers' searchBody
// (ScimUsersController and ScimGroupsController carry the same private
// method): the JSON object of the POST search body. The body must list the
// SearchRequest schema URN (the PHP in_array over the schemas, strict), and
// the attributes and excludedAttributes arrays are joined into
// comma-separated strings (the PHP implode of the string entries); a value
// that is already a string passes through untouched.
func scimSearchBody(r *web.Request) (map[string]any, error) {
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