package example_test

import (
	"net/http"
	"strconv"
	"testing"

	"app/tenancy/tenancytest"
	"app/tests"
)

// TestExampleNotesAreInvisibleAcrossTenants is the isolation test every new
// endpoint gets: a note stored on tenant a is invisible to tenant b — the
// list is empty and the note's id answers 404 on b's host. The two tenants
// run on separate databases the tenancytest helper provisions; the handlers
// carry no tenancy code, the Identify middleware binds the database.
func TestExampleNotesAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	_, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/example-notes", tenancytest.HostA, tokenA, map[string]any{
		"title": "A's note",
	}))
	created.AssertCreated()
	noteID := created.JSON[noteEnvelope]().Data.ID

	// The note is visible on tenant a...
	listA := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONPath("data.0.title", "A's note")
	listA.AssertJSONPath("meta.total", 1)

	// ...and invisible on tenant b: the list is empty...
	listB := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONPath("meta.total", 0)

	// ...and the note's id answers 404 there.
	missing := client.Do(apiRequest(http.MethodGet, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostB, tokenB, nil))
	missing.AssertNotFound()
}