package bookmarksnotes_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bookmarksnotes"
	"app/contracts"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
)

// The helpers set up the tenants the HTTP tests send requests to: a tenant
// with a Passport key pair, a personal access client, a user holding the
// four -own permissions the PHP student role carries for this package and a
// bearer token issued for it. The fixture helpers the service tests use
// (createUserNamed, seedBookmark, strPtr) live in service_test.go and
// models_test.go in this same package.

// bookmarkJSON mirrors the handler's bookmark response struct: the six
// BookmarkResource fields (id, value, user, bookmarkable, bookmarkable_id,
// bookmarkable_type), no timestamps.
type bookmarkJSON struct {
	ID               int64      `json:"id"`
	Value            *string    `json:"value"`
	User             userJSON   `json:"user"`
	Bookmarkable     *topicJSON `json:"bookmarkable"`
	BookmarkableID   int64      `json:"bookmarkable_id"`
	BookmarkableType string     `json:"bookmarkable_type"`
}

// userJSON mirrors the handler's user response struct: the three
// UserResource fields.
type userJSON struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

// topicJSON mirrors the handler's topic response struct: the six
// TopicResource fields.
type topicJSON struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	LessonID    *int64 `json:"lesson_id"`
	CourseID    *int64 `json:"course_id"`
	CourseTitle string `json:"course_title"`
}

// bookmarkEnvelope decodes the compat.OK body around a single bookmark.
type bookmarkEnvelope struct {
	Success bool         `json:"success"`
	Message string       `json:"message"`
	Data    bookmarkJSON `json:"data"`
}

// setupTenant prepares tenant for an HTTP test: it stores a fresh Passport
// key pair on the tenant, creates the personal access client passport.Issue
// issues tokens for, drops the registry's cached entry so requests resolve
// the tenant with its new keys, creates a user holding the four -own
// permissions the PHP BookmarkPolicy's learner checks carry (the student
// role grants them through the seeder; the Go setup grants them directly,
// the way the task names) and returns the user with a bearer token issued
// for it, plus the tenant struct carrying the new keys — later helpers need
// it to issue more tokens for the same tenant.
func setupTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) (models.User, string, tenancy.Tenant) {
	t.Helper()

	return setupTenantWithPermissions(t, client, tenant, name, email, []string{
		bookmarksnotes.PermissionCreateOwn,
		bookmarksnotes.PermissionUpdateOwn,
		bookmarksnotes.PermissionDeleteOwn,
		bookmarksnotes.PermissionListOwn,
	})
}

// setupAdmin prepares tenant for an admin HTTP test: like setupTenant but
// grants the four admin permissions the PHP BookmarkPolicy's admin checks
// carry (bookmark_create, bookmark_update, bookmark_delete, bookmark_list),
// not the -own ones. The admin role grants them through the seeder; the Go
// setup grants them directly, the way the task names.
func setupAdmin(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) (models.User, string, tenancy.Tenant) {
	t.Helper()

	return setupTenantWithPermissions(t, client, tenant, name, email, []string{
		bookmarksnotes.PermissionCreate,
		bookmarksnotes.PermissionUpdate,
		bookmarksnotes.PermissionDelete,
		bookmarksnotes.PermissionList,
	})
}

// setupTenantWithPermissions is the shared setup the two helpers above ride
// on: a fresh Passport key pair, a personal access client, a user holding the
// given permissions and a bearer token issued for it. It returns the user
// with the token and the tenant struct carrying the new keys.
func setupTenantWithPermissions(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string, perms []string) (models.User, string, tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	user := createUserWithNames(t, client, tenant, name, email)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		for _, permission := range perms {
			if err := permissions.GivePermission(ctx, &user, permission); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("granting the permissions: %v", err)
	}

	return user, issueToken(t, client, tenant, &user), tenant
}

// newToken creates a user of tenant and returns a bearer token issued for
// it, without granting any permission — the user the PHP makeUser builds
// for the forbidden tests.
func newToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) string {
	t.Helper()

	user := createUserWithNames(t, client, tenant, name, email)

	return issueToken(t, client, tenant, &user)
}

// setPassportKeys stores a fresh RSA key pair on tenant: the private key PEM
// signs the tokens passport.Issue issues and the public key PEM is what
// passport.Verify checks them against. Both the tenant row and the struct
// are updated, the row first: model.Update drops a column whose field
// already holds the value.
func setPassportKeys(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	privatePEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(private),
	}))

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	if err := model.Update(client.Context(), tenant, db.Values{
		"passport_private_key": privatePEM,
		"passport_public_key":  publicPEM,
	}); err != nil {
		t.Fatalf("persisting the %s tenant's passport keys: %v", tenant.Slug, err)
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}
}

// createPersonalAccessClient writes the oauth_clients row
// `php artisan passport:client --personal` creates for the tenant: the
// client passport.Issue issues tokens for.
func createPersonalAccessClient(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}

	provider := "users"
	secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	row := passport.Client{
		ID:           clientID,
		Name:         tenant.Name + " Personal Access Client",
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s personal access client: %v", tenant.Slug, err)
	}
}

// createUserWithNames creates a user in tenant's database carrying the
// first and last name the PHP user factory carries — the bookmarks
// UserResource renders them — and returns it.
func createUserWithNames(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email, FirstName: name, LastName: "Lastname"}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user %s: %v", email, err)
	}

	return user
}

// issueToken issues a personal access token for user in tenant's context.
func issueToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	return issued.Token
}

// apiRequest builds a request to path on the given host, carrying token as
// a bearer token when it is not empty and body as a JSON request body when
// it is not nil. The test client has no host option, so the tenant tests
// send requests this way and hand them to client.Do.
func apiRequest(method, path, host, token string, body any) *http.Request {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}

		reader = strings.NewReader(string(encoded))
	}

	request := httptest.NewRequest(method, path, reader)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request
}

// bookmarkPayload builds the request body the PHP BookmarkTesting trait
// builds (bookmarkPayload): a value, a bookmarkable id and a
// bookmarkable_type carrying a class name. The PHP trait fills them with
// faker values; the Go helper carries fixed ones so the assertions are
// deterministic. The overrides replace individual fields, the way the
// trait's array_merge does.
func bookmarkPayload(overrides map[string]any) map[string]any {
	payload := map[string]any{
		"value":             "a useful lesson",
		"bookmarkable_id":   7,
		"bookmarkable_type": `Ulams\Example\Models\Example`,
	}

	for key, value := range overrides {
		payload[key] = value
	}

	return payload
}

// findBookmark reads one bookmark row from tenant's database, the way the
// PHP assertDatabaseHas reads the row: the query runs inside tenancy.Run so
// it hits the tenant's connection. A missing row answers the not-found
// error the caller checks with errors.As.
func findBookmark(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, id int64) (bookmarksnotes.Bookmark, error) {
	t.Helper()

	var row bookmarksnotes.Bookmark
	var queryErr error
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		row, queryErr = model.Find[bookmarksnotes.Bookmark](ctx, id)

		return nil
	}); err != nil {
		t.Fatalf("reading the bookmark %d: %v", id, err)
	}

	return row, queryErr
}

// fakeCourses stands in for the unported courses package: it answers the
// topic data the bookmarks handler renders through the contracts.Courses
// interface. The tests supply it the way port/CONTRACTS.md describes; a
// topic the fake does not hold answers the not-found error, which the
// handler renders as a null bookmarkable.
type fakeCourses struct {
	topics map[int64]contracts.TopicRef
}

func (f fakeCourses) PublishedIDs(ctx context.Context) ([]int64, error) {
	return nil, nil
}

func (f fakeCourses) TopicData(ctx context.Context, id int64) (contracts.TopicRef, error) {
	if ref, ok := f.topics[id]; ok {
		return ref, nil
	}

	return contracts.TopicRef{}, &db.NotFoundError{Table: "topics"}
}

// fakeCoursesPackage provides the fake the way a ported package provides
// its implementation: contracts.Provide in Register.
type fakeCoursesPackage struct {
	topics map[int64]contracts.TopicRef
}

func (p fakeCoursesPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.Courses](app, fakeCourses{topics: p.topics})

	return nil
}

// withFakeCourses installs a package that provides the fake Courses
// answering the given topics. Every test builds its own application, so the
// fake never leaks between tests.
func withFakeCourses(topics map[int64]contracts.TopicRef) laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		options.Packages = append(options.Packages, fakeCoursesPackage{topics: topics})
	})
}
