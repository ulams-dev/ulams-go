package identity

import (
	"net/http"

	"go.laravel.com/web"
)

// This file ports Ulams\Identity\Http\Controllers\Scim\ScimDiscoveryController
// (api/packages/identity/src/Http/Controllers/Scim/ScimDiscoveryController.php):
// the SCIM discovery endpoints (RFC 7644 4) — ServiceProviderConfig,
// ResourceTypes and Schemas. The documents themselves are built by the Schemas
// service (scim_schemas.go); the handlers answer them as
// application/scim+json through the SCIM controller base (scim_controller.go).
//
// The PHP controller extends ScimController and wraps every action in run(),
// which catches ScimError and renders it in the SCIM error format; the Go port
// needs no wrapper — ScimError implements web.Responder, so web.Fail renders
// the 404 of an unknown id as the SCIM document (port/packages/identity/
// deviations.md).
//
// The PHP listOf() and one() private helpers carry over as scimDiscoveryList
// and scimDiscoveryOne. The PHP one() throws ScimError::notFound($type,
// mb_substr($id, 0, 100)); the Go port answers the same error through
// web.Fail, truncating the id with the existing scimTruncate.

// ScimDiscoveryConfig is the Go port of ScimDiscoveryController::config: the
// ServiceProviderConfig discovery document (RFC 7644 4), built from the SCIM
// service's base URI and the ulams_identity.scim.docs_url setting.
func ScimDiscoveryConfig(r *web.Request) *web.Response {
	cfg := ConfigFrom(r)

	return ScimResource(ScimServiceProviderConfig(ScimBase(r), cfg.SCIM.DocsURL), http.StatusOK, nil)
}

// ScimDiscoveryResourceTypes is the Go port of ScimDiscoveryController::
// resourceTypes: the ResourceTypes list (RFC 7643 6) — the User and Group
// resource types the server implements.
func ScimDiscoveryResourceTypes(r *web.Request) *web.Response {
	return scimDiscoveryList(ScimResourceTypes(ScimBase(r)))
}

// ScimDiscoveryResourceType is the Go port of ScimDiscoveryController::
// resourceType: one resource type by its id ("User" or "Group"), or the 404
// ScimError::notFound the PHP throws for an unknown id.
func ScimDiscoveryResourceType(r *web.Request) *web.Response {
	return scimDiscoveryOne(ScimResourceTypes(ScimBase(r)), r.PathValue("id"), "ResourceType")
}

// ScimDiscoverySchemas is the Go port of ScimDiscoveryController::schemas:
// the Schemas list (RFC 7643 7) — the User, EnterpriseUser and Group schema
// definitions the server implements.
func ScimDiscoverySchemas(r *web.Request) *web.Response {
	return scimDiscoveryList(ScimSchemas(ScimBase(r)))
}

// ScimDiscoverySchema is the Go port of ScimDiscoveryController::schema: one
// schema by its URN (the PHP route constrains the id with `.*` because a URN
// carries colons; the Go route parameter matches any text in its segment, the
// same), or the 404 ScimError::notFound the PHP throws for an unknown URN.
func ScimDiscoverySchema(r *web.Request) *web.Response {
	return scimDiscoveryOne(ScimSchemas(ScimBase(r)), r.PathValue("id"), "Schema")
}

// scimDiscoveryList is the Go port of ScimDiscoveryController::listOf: the
// RFC 7644 3.4.2 ListResponse envelope around the discovery documents — the
// ListResponse schema URN, the counts and the items.
func scimDiscoveryList(items []map[string]any) *web.Response {
	body := map[string]any{
		"schemas":      []string{ScimListResponseSchema},
		"totalResults": len(items),
		"startIndex":   1,
		"itemsPerPage": len(items),
		"Resources":    items,
	}

	return ScimResource(body, http.StatusOK, nil)
}

// scimDiscoveryOne is the Go port of ScimDiscoveryController::one: the item
// whose id matches, as a SCIM resource, or the 404 the PHP
// ScimError::notFound($type, mb_substr($id, 0, 100)) throws. The id is
// truncated to 100 characters in the detail, the PHP mb_substr.
func scimDiscoveryOne(items []map[string]any, id, resourceType string) *web.Response {
	for _, item := range items {
		if scimString(item["id"]) == id {
			return ScimResource(item, http.StatusOK, nil)
		}
	}

	return web.Fail(ScimNotFound(resourceType, scimTruncate(id, 100)))
}