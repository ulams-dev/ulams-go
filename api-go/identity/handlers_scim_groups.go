package identity

import (
	"context"
	"net/http"
	"strconv"

	"go.laravel.com/web"

	"app/auth"
)

// This file ports the seven actions of
// Ulams\Identity\Http\Controllers\Scim\ScimGroupsController
// (api/packages/identity/src/Http/Controllers/Scim/ScimGroupsController.php):
// the SCIM 2.0 Groups endpoints (RFC 7644 3.2 to 3.6) — the list with
// filtering, pagination and the attributes/excludedAttributes projection, the
// POST search variant, the single group with the conditional-get, the create,
// the full replace (PUT), the RFC 7644 PATCH and the destroy. The group
// provisioner and mapper are task 101409 and the controller base task
// 101415; the replace, patch and destroy actions port in task 101420.
//
// The PHP controller extends ScimController and wraps every action in run(),
// which catches ScimError and renders it in the SCIM error format; the Go port
// needs no wrapper — ScimError implements web.Responder, so web.Fail renders
// every SCIM error as the SCIM document (port/packages/identity/deviations.md).
//
// The filterable map is ScimGroupFilterAttributes (scim_filter_compiler.go);
// the listing, the projection and the ETag preconditions are the SCIM
// controller base (scim_controller.go). The POST search body and the query
// parameters are the shared scimSearchBody and scimQueryParams
// (handlers_scim_users.go): the two PHP controllers carry the same private
// searchBody.

// ScimGroupIndex is the Go port of ScimGroupsController::index: the group
// list, the search with the query string as its parameters.
func ScimGroupIndex(r *web.Request) *web.Response {
	return scimGroupSearch(r, scimQueryParams(r))
}

// ScimGroupSearch is the Go port of ScimGroupsController::search: the POST
// search variant. The body must list the SearchRequest schema URN; the
// attributes and excludedAttributes arrays are joined into the comma-separated
// strings the listing reads (the PHP searchBody).
func ScimGroupSearch(r *web.Request) *web.Response {
	params, err := scimSearchBody(r)
	if err != nil {
		return web.Fail(err)
	}

	return scimGroupSearch(r, params)
}

// ScimGroupShow is the Go port of ScimGroupsController::show: one group of
// the provider, with the conditional-get (If-None-Match / ETag) and the
// attributes/excludedAttributes projection. An id the provider did not
// provision answers the 404 ScimDirectory::group throws.
func ScimGroupShow(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	group, ext, err := ScimGroup(r, provider, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}

	resource, err := ScimPresentGroup(r, provider, group, ext, ScimBase(r))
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

// ScimGroupStore is the Go port of ScimGroupsController::store: the create.
// The body must list the Group schema URN (GroupMapper::parse with
// $requireSchema); the provisioner writes the group, flags it as managed by
// the provider and adds its members, and the answer is the created resource
// as 201 with its Location and ETag headers (the PHP resource() for a
// created model).
func ScimGroupStore(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	body, err := ScimBody(r)
	if err != nil {
		return web.Fail(err)
	}

	in, err := ScimParseGroup(body, true)
	if err != nil {
		return web.Fail(err)
	}

	group, ext, err := NewGroupProvisioner().Create(r, provider, *in)
	if err != nil {
		return web.Fail(err)
	}

	resource, err := ScimPresentGroup(r, provider, &group, &ext, ScimBase(r))
	if err != nil {
		return web.Fail(err)
	}

	return ScimResource(resource, http.StatusCreated, nil)
}

// ScimGroupReplace is the Go port of ScimGroupsController::replace: PUT
// /Groups/{id}, the full replace (RFC 7644 3.5.1). The If-Match precondition
// guards it; a body that carries a different id answers the mutability error;
// the body must list the Group schema URN (GroupMapper::parse with
// $requireSchema); the provisioner replaces what the document carries — a
// missing members key keeps the membership, an empty list empties the group —
// and the answer is the updated resource.
func ScimGroupReplace(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	group, ext, err := ScimGroup(r, provider, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}

	base := ScimBase(r)

	current, err := ScimPresentGroup(r, provider, group, ext, base)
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
	if raw, ok := body["id"]; ok && raw != nil && scimString(raw) != strconv.FormatInt(group.ID, 10) {
		return web.Fail(ScimMutability("The id cannot be changed."))
	}

	in, err := ScimParseGroup(body, true)
	if err != nil {
		return web.Fail(err)
	}

	updated, err := NewGroupProvisioner().Update(r, provider, group, ext, *in)
	if err != nil {
		return web.Fail(err)
	}

	fresh, err := ScimExternal(r, provider, ExternalIdGroup, updated.ID)
	if err != nil {
		return web.Fail(err)
	}

	resource, err := ScimPresentGroup(r, provider, &updated, fresh, base)
	if err != nil {
		return web.Fail(err)
	}

	return ScimResource(resource, http.StatusOK, nil)
}

// ScimGroupPatch is the Go port of ScimGroupsController::patch: PATCH
// /Groups/{id}, the RFC 7644 3.5.2 partial update. The If-Match precondition
// guards it; every operation is applied to a copy of the current
// representation (nothing is written unless all of them work, the PHP
// comment); the changed representation is parsed without the schema
// requirement (GroupMapper::parse with $requireSchema false — the applier's
// output carries the resource's own schemas) and written by the provisioner.
// A PATCH that empties the members must say so: a missing members key means
// "keep", an empty list means "none" (the PHP ?? [] on the changed members).
func ScimGroupPatch(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	group, ext, err := ScimGroup(r, provider, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}

	base := ScimBase(r)

	current, err := ScimPresentGroup(r, provider, group, ext, base)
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

	changed, err := ScimGroupPatchApplier().Apply(current, body)
	if err != nil {
		return web.Fail(err)
	}

	if members, ok := changed["members"]; !ok || members == nil {
		changed["members"] = []any{}
	}

	in, err := ScimParseGroup(changed, false)
	if err != nil {
		return web.Fail(err)
	}

	updated, err := NewGroupProvisioner().Update(r, provider, group, ext, *in)
	if err != nil {
		return web.Fail(err)
	}

	fresh, err := ScimExternal(r, provider, ExternalIdGroup, updated.ID)
	if err != nil {
		return web.Fail(err)
	}

	resource, err := ScimPresentGroup(r, provider, &updated, fresh, base)
	if err != nil {
		return web.Fail(err)
	}

	return ScimResource(resource, http.StatusOK, nil)
}

// ScimGroupDestroy is the Go port of ScimGroupsController::destroy: DELETE
// /Groups/{id}. The If-Match precondition guards it; the provisioner deletes
// the group — soft delete, as in the admin API — and so does the access it
// gave; the people stay. The answer is the empty 204 the PHP
// response('', 204) carries.
func ScimGroupDestroy(r *web.Request) *web.Response {
	provider := ScimProvider(r)

	group, ext, err := ScimGroup(r, provider, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}

	current, err := ScimPresentGroup(r, provider, group, ext, ScimBase(r))
	if err != nil {
		return web.Fail(err)
	}
	if err := ScimAssertMatch(r, current); err != nil {
		return web.Fail(err)
	}

	if err := NewGroupProvisioner().Delete(r, provider, group, ext); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// scimGroupSearch is the Go port of the ScimGroupsController::search body:
// the listing over the groups the provider provisioned, ordered by groups.id,
// each row presented with its external id row (the PHP ScimDirectory::external
// firstOrFail; the Go ScimExternal answers the db.NotFoundError that renders
// as the same 404).
func scimGroupSearch(r *web.Request, params map[string]any) *web.Response {
	provider := ScimProvider(r)
	base := ScimBase(r)

	res, err := ScimListing(r, ScimGroups(provider), ScimGroupFilterAttributes(provider), params, "groups.id",
		func(ctx context.Context, group auth.Group) (map[string]any, error) {
			ext, err := ScimExternal(ctx, provider, ExternalIdGroup, group.ID)
			if err != nil {
				return nil, err
			}

			return ScimPresentGroup(ctx, provider, &group, ext, base)
		})
	if err != nil {
		return web.Fail(err)
	}

	return res
}