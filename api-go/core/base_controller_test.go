package core_test

// The port of BaseControllerTest (api/packages/core/tests/Features/BaseControllerTest.php):
// the UlamsBaseController envelopes the ported packages answer with. The PHP
// test drives a test controller that calls sendResponse, sendError,
// sendSuccess, sendResponseForResource and sendResponseWithMeta; the Go port
// has no UlamsBaseController type — the envelopes are the compat helpers
// (compat.OK, compat.Error, compat.Paginated, task 101005) — so the
// assertions below pin the helpers' bodies and statuses, and the core
// handlers' answers prove the envelope reaches a real HTTP response
// (port/packages/core/deviations.md).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/compat"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// assertGoldenBody fails the test unless got parses to the same JSON value
// as the golden, the same pin the compat envelope tests use. The comparison
// is order-independent: the framework serializes maps through
// encoding/json/v2, which does not sort map keys, so a map[string]any body's
// key order varies per run (the flaky TestSendResponseForResource failure);
// JSON object key order carries no meaning, so the pin is on the parsed
// value, not the bytes.
func assertGoldenBody(t *testing.T, got []byte, golden string) {
	t.Helper()

	var gotValue, goldenValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Errorf("body is not valid JSON: %v\n got: %s\nwant: %s", err, got, golden)
		return
	}
	if err := json.Unmarshal([]byte(golden), &goldenValue); err != nil {
		t.Fatalf("golden is not valid JSON: %v", err)
	}

	if !reflect.DeepEqual(gotValue, goldenValue) {
		t.Errorf("body mismatch\n got: %s\nwant: %s", got, golden)
	}
}

// TestSendResponse ports BaseControllerTest::testSendResponse: the
// sendResponse body carries success and the data at 200. The PHP sendResponse
// carries the data at any status with success derived from the status range;
// the Go port splits that into compat.OK (success true, data, 2xx use) and
// compat.Error (success false, no data, non-2xx use) — no ported handler
// answers data at a non-2xx (port/packages/core/deviations.md).
func TestSendResponse(t *testing.T) {
	ok := compat.OK(map[string]any{"test-key": "test-value"}, "test-message")
	if ok.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", ok.Status)
	}
	assertGoldenBody(t, ok.Body, `{"success":true,"message":"test-message","data":{"test-key":"test-value"}}`)

	bad := compat.Error(http.StatusBadRequest, "test-message", nil)
	if bad.Status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", bad.Status)
	}
	assertGoldenBody(t, bad.Body, `{"success":false,"message":"test-message"}`)
}

// TestSendError ports BaseControllerTest::testSendError: the sendError body
// carries success false and the message, and no data key.
func TestSendError(t *testing.T) {
	res := compat.Error(http.StatusNotFound, "test-message", nil)
	if res.Status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.Status)
	}
	assertGoldenBody(t, res.Body, `{"success":false,"message":"test-message"}`)
}

// TestSendSuccess ports BaseControllerTest::testSendSuccess: the sendSuccess
// body carries success true and the message, and the data key is left out
// when there is no data.
func TestSendSuccess(t *testing.T) {
	res := compat.OK(nil, "test-message")
	if res.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.Status)
	}
	assertGoldenBody(t, res.Body, `{"success":true,"message":"test-message"}`)
}

// TestSendResponseForResource ports BaseControllerTest::testSendResponseForResource:
// a resource that was not recently created answers 200 with the data.
func TestSendResponseForResource(t *testing.T) {
	res := compat.OK(map[string]any{"id": 1, "name": "resource"}, "test-message")
	if res.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.Status)
	}
	assertGoldenBody(t, res.Body, `{"success":true,"message":"test-message","data":{"id":1,"name":"resource"}}`)
}

// TestSendResponseForACreatedUserAnswers201 ports
// BaseControllerTest::testSendResponseForResourceUser: a created resource
// answers 201 with the resource's fields. The PHP sendResponseForResource
// reads the model's wasRecentlyCreated; the Go port signals the same through
// compat.StatusCreated, which the creating handler sets (the framework's
// model.Create stamps the created row, the way Eloquent does). The PHP user
// resource appends avatar_url and email_verified through $appends; the Go
// model serializes the columns and the accessors are methods
// (port/packages/core/deviations.md).
func TestSendResponseForACreatedUserAnswers201(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var user models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user = models.User{
			Name:      "Test User",
			Email:     strPtr("user@a.test"),
			FirstName: "Test",
			LastName:  "User",
			IsActive:  true,
		}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	res := compat.OK(user, "test-message").WithStatus(compat.StatusCreated)
	if res.Status != http.StatusCreated {
		t.Fatalf("status = %d, want 201", res.Status)
	}

	var envelope struct {
		Success bool           `json:"success"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(res.Body, &envelope); err != nil {
		t.Fatalf("decoding the envelope: %v", err)
	}

	if !envelope.Success {
		t.Error("success = false, want true")
	}
	if envelope.Message != "test-message" {
		t.Errorf("message = %q, want test-message", envelope.Message)
	}
	if fmt.Sprint(envelope.Data["id"]) != fmt.Sprint(user.ID) {
		t.Errorf("data.id = %v, want %d", envelope.Data["id"], user.ID)
	}
	if envelope.Data["email"] != "user@a.test" {
		t.Errorf("data.email = %v, want user@a.test", envelope.Data["email"])
	}
	if envelope.Data["first_name"] != "Test" || envelope.Data["last_name"] != "User" {
		t.Errorf("data names = %v %v, want Test User", envelope.Data["first_name"], envelope.Data["last_name"])
	}
	if envelope.Data["is_active"] != true {
		t.Errorf("data.is_active = %v, want true", envelope.Data["is_active"])
	}
	for _, key := range []string{"created_at", "updated_at", "email_verified_at"} {
		if _, ok := envelope.Data[key]; !ok {
			t.Errorf("the data carries no %s key", key)
		}
	}
}

// TestSendResponseForAPaginatorAnswersTheMetaEnvelope ports
// BaseControllerTest::testSendResponseForResourcePaginator: ten users
// paginated answer the sendResponseWithMeta shape — the items under data,
// the paginator state under meta — at 200.
func TestSendResponseForAPaginatorAnswersTheMetaEnvelope(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	compat.SetLangDir("../lang")

	var paginator *pagination.Paginator[models.User]
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		users := make([]models.User, 0, 10)
		for i := range 10 {
			email := fmt.Sprintf("user%d@a.test", i)
			users = append(users, models.User{
				Name:      fmt.Sprintf("User %d", i),
				Email:     &email,
				FirstName: "Test",
				LastName:  "User",
				IsActive:  true,
			})
		}

		if err := model.CreateMany(ctx, users); err != nil {
			return err
		}

		var err error
		paginator, err = model.Query[models.User]().Paginate(ctx, pagination.Page{Number: 1, Size: 15})

		return err
	}); err != nil {
		t.Fatalf("creating the users and paginating: %v", err)
	}

	res := compat.Paginated(client.Context(), paginator, "test-message")
	if res.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.Status)
	}

	var envelope struct {
		Success bool              `json:"success"`
		Message string            `json:"message"`
		Data    []json.RawMessage `json:"data"`
		Meta    struct {
			Total       int `json:"total"`
			PerPage     int `json:"per_page"`
			CurrentPage int `json:"current_page"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(res.Body, &envelope); err != nil {
		t.Fatalf("decoding the envelope: %v", err)
	}

	if !envelope.Success {
		t.Error("success = false, want true")
	}
	if envelope.Message != "test-message" {
		t.Errorf("message = %q, want test-message", envelope.Message)
	}
	if len(envelope.Data) != 10 {
		t.Errorf("data count = %d, want 10", len(envelope.Data))
	}
	if envelope.Meta.Total != 10 {
		t.Errorf("meta.total = %d, want 10", envelope.Meta.Total)
	}
	if envelope.Meta.PerPage != 15 {
		t.Errorf("meta.per_page = %d, want 15", envelope.Meta.PerPage)
	}
	if envelope.Meta.CurrentPage != 1 {
		t.Errorf("meta.current_page = %d, want 1", envelope.Meta.CurrentPage)
	}
}

// TestUserAttribute ports BaseControllerTest::testUserAttribute: the PHP
// User's accessors — the name accessor joins the first and last names, the
// avatar URL is null without an avatar and the email verified flag follows
// the email_verified_at column. The Go port carries them as methods on
// models.User (port/packages/core/deviations.md).
func TestUserAttribute(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var users []models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		verifiedAt := date.Now(ctx)
		users = []models.User{
			{Name: "Test User", Email: strPtr("user@a.test"), FirstName: "Test", LastName: "User", IsActive: true},
			{Name: "Verified User", Email: strPtr("verified@a.test"), FirstName: "Verified", LastName: "User", IsActive: true, EmailVerifiedAt: &verifiedAt},
		}

		return model.CreateMany(ctx, users)
	}); err != nil {
		t.Fatalf("creating the users: %v", err)
	}

	user := users[0]
	if user.FullName() != "Test User" {
		t.Errorf("FullName() = %q, want Test User", user.FullName())
	}

	avatarURL, err := user.AvatarURL(client.Context())
	if err != nil {
		t.Fatalf("AvatarURL: %v", err)
	}
	if avatarURL != nil {
		t.Errorf("AvatarURL() = %v, want nil", *avatarURL)
	}

	if user.EmailVerified() {
		t.Error("EmailVerified() = true, want false")
	}

	if !users[1].EmailVerified() {
		t.Error("the verified user's EmailVerified() = false, want true")
	}
}

// TestTheCoreHandlersAnswerTheSendResponseEnvelope proves the envelope
// reaches a real HTTP answer: the core health-check handler answers the
// sendResponse body over the wire, the way the PHP controller does.
func TestTheCoreHandlersAnswerTheSendResponseEnvelope(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	res := client.Do(apiRequest(http.MethodGet, "/api/core/health-check", tenancytest.HostA, "", nil))
	res.AssertOK()

	var envelope struct {
		Success *bool            `json:"success"`
		Message *string          `json:"message"`
		Data    *json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Body), &envelope); err != nil {
		t.Fatalf("decoding the envelope: %v", err)
	}

	if envelope.Success == nil || !*envelope.Success {
		t.Error("the health check's envelope carries no success true")
	}
	if envelope.Message == nil {
		t.Error("the health check's envelope carries no message key")
	}
	if envelope.Data == nil {
		t.Error("the health check's envelope carries no data key")
	}
}