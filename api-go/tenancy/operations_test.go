package tenancy_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/tenancy"
)

// The platform operations API's read endpoints (task 101118), proved over
// HTTP on the platform host: the operations list newest first under the
// sendResponse envelope, one operation by its 26-character id, the 404 for
// an unknown id, and the routing 404 for an id outside the pattern. The
// tenant-host test proves the platform analogue of the two-tenant isolation
// test: a tenant host never sees the platform operations.

// createOperation records a tenant operation of the given kind for the slug
// and returns it, the way the platform API's write endpoints do.
func createOperation(t *testing.T, ctx context.Context, kind, slug string) tenancy.TenantOperation {
	t.Helper()

	operation, err := tenancy.StartOperation(ctx, kind, slug, []string{"prepare"}, nil, map[string]any{"users": 5})
	if err != nil {
		t.Fatalf("creating the %s operation: %v", kind, err)
	}

	return operation
}

// TestPlatformOperationsIndexAndShow walks the operation endpoints: the index
// lists the operations newest first under the sendResponse envelope with the
// PHP message, the show endpoint answers one operation under its own message,
// an unknown id answers the 404 the PHP NotFoundHttpException carries, and an
// id outside the [0-9a-z]{26} pattern never reaches the handler.
func TestPlatformOperationsIndexAndShow(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	first := createOperation(t, ctx, "create", "alpha")
	client.Travel(time.Second)
	second := createOperation(t, ctx, "delete", "beta")

	_, token := platformUser(ctx, t, client, keys, true)

	// The index lists the operations newest first under the sendResponse
	// envelope with the PHP message.
	index := platformGet(t, client, "/api/platform/operations", platformHost, token)
	index.AssertOK()
	index.AssertJSONPath("success", true)
	index.AssertJSONPath("message", "Tenant operations")
	index.AssertJSONPath("data.0.id", second.ID)
	index.AssertJSONPath("data.1.id", first.ID)
	index.AssertJSONPath("data.0.kind", "delete")
	index.AssertJSONPath("data.0.status", "queued")
	index.AssertJSONPath("data.0.tenant", "beta")
	index.AssertJSONPath("data.1.kind", "create")
	index.AssertJSONPath("data.1.tenant", "alpha")

	// The show endpoint answers one operation under its own message, shaped
	// like the TenantOperationResource.
	show := platformGet(t, client, "/api/platform/operations/"+first.ID, platformHost, token)
	show.AssertOK()
	show.AssertJSONPath("success", true)
	show.AssertJSONPath("message", "Tenant operation")
	show.AssertJSONPath("data.id", first.ID)
	show.AssertJSONPath("data.kind", "create")
	show.AssertJSONPath("data.status", "queued")
	show.AssertJSONPath("data.tenant", "alpha")

	// An unknown id answers the 404 the PHP NotFoundHttpException renders.
	unknown := platformGet(t, client, "/api/platform/operations/"+strings.Repeat("0", 26), platformHost, token)
	unknown.AssertNotFound()
	unknown.AssertExactJSON(map[string]any{
		"success": false,
		"message": "Operation not found.",
	})

	// An id outside the [0-9a-z]{26} pattern never reaches the handler: the
	// route constraint answers the routing 404, the PHP route's where().
	malformed := platformGet(t, client, "/api/platform/operations/not-an-operation-id", platformHost, token)
	malformed.AssertNotFound()
}

// TestPlatformOperationsAnswer404OnATenantHost proves the platform analogue
// of the two-tenant isolation test for the operation endpoints: the same
// requests on a tenant host answer the EnsurePlatformApi 404 before
// authentication, so a tenant never sees the platform operations.
func TestPlatformOperationsAnswer404OnATenantHost(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	createPlatformTenant(ctx, t, client, "acme", "acme.localhost", nil, nil)
	createOperation(t, ctx, "create", "acme")
	_, token := platformUser(ctx, t, client, keys, true)

	for _, path := range []string{
		"/api/platform/operations",
		"/api/platform/operations/" + strings.Repeat("0", 26),
	} {
		// On the tenant host the request answers the 404 even with a valid
		// platform token: EnsurePlatformApi runs before passport.Auth.
		platformGet(t, client, path, "acme.localhost", token).
			AssertStatus(http.StatusNotFound).
			AssertExactJSON(map[string]any{
				"success": false,
				"message": "Not found.",
			})
	}
}