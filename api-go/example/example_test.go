package example_test

import (
	"net/http"
	"strconv"
	"testing"

	"app/tenancy/tenancytest"
	"app/tests"
)

// TestExampleNotesCRUD walks the package's routes over HTTP: an
// authenticated user holding the permission creates, lists, reads, updates
// and deletes a note, each answer in the envelope compat builds.
func TestExampleNotesCRUD(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	// Store answers the 201 the PHP sendResponseForResource uses and the
	// created note under data.
	created := client.Do(apiRequest(http.MethodPost, "/api/example-notes", tenancytest.HostA, token, map[string]any{
		"title": "First note",
		"body":  "Hello",
	}))
	created.AssertCreated()
	created.AssertJSONPath("success", true)
	created.AssertJSONPath("message", "Note created successfully")
	created.AssertJSONPath("data.title", "First note")
	created.AssertJSONPath("data.body", "Hello")
	created.AssertJSONPath("data.user_id", user.ID)

	noteID := created.JSON[noteEnvelope]().Data.ID

	// Index lists the note under the PHP pagination envelope: the items
	// under data, the paginator state under meta.
	list := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("data.0.title", "First note")
	list.AssertJSONPath("meta.total", 1)

	// Show reads one note back.
	show := client.Do(apiRequest(http.MethodGet, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostA, token, nil))
	show.AssertOK()
	show.AssertJSONPath("data.title", "First note")

	// Update replaces the note's title and body.
	updated := client.Do(apiRequest(http.MethodPut, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostA, token, map[string]any{
		"title": "Second title",
	}))
	updated.AssertOK()
	updated.AssertJSONPath("message", "Note updated successfully")
	updated.AssertJSONPath("data.title", "Second title")
	updated.AssertJSONPath("data.body", nil)

	// Destroy deletes the note; the data key is left out, as PHP leaves it
	// out for null.
	destroyed := client.Do(apiRequest(http.MethodDelete, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostA, token, nil))
	destroyed.AssertOK()
	destroyed.AssertJSONPath("message", "Note deleted successfully")
	destroyed.AssertJSONMissingPath("data")

	// The note is gone.
	gone := client.Do(apiRequest(http.MethodGet, "/api/example-notes/"+strconv.FormatInt(noteID, 10), tenancytest.HostA, token, nil))
	gone.AssertNotFound()
}

// TestExampleNotesValidateTheirInput proves a failed validation answers the
// 422 the PHP exception handler renders: the message and the errors keyed
// by field.
func TestExampleNotesValidateTheirInput(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	invalid := client.Do(apiRequest(http.MethodPost, "/api/example-notes", tenancytest.HostA, token, map[string]any{
		"body": "No title",
	}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.title", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestExampleNotesRequireAuthenticationAndPermission proves the route guard:
// a request without a bearer token gets the 401 the API guard answers, and a
// user without the permission gets the 403 the PHP exception handler renders
// for a denied check.
func TestExampleNotesRequireAuthenticationAndPermission(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")

	// No token: the passport guard answers 401 on the API route.
	anonymous := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()

	// A user without the permission: 403 with the PHP message.
	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, other, nil))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	// The token-bearing user still reaches the handler.
	allowed := client.Do(apiRequest(http.MethodGet, "/api/example-notes", tenancytest.HostA, token, nil))
	allowed.AssertOK()
}