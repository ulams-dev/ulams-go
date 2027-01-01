package files_test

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
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"app/files"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tests"
)

// newUpload builds a *web.Upload from a temp file holding content, the way
// the request decoder builds one from a multipart part. The Upload's path
// field is unexported, so the test sets it with reflect and unsafe.
func newUpload(t *testing.T, name, content string) *web.Upload {
	t.Helper()

	temp, err := os.CreateTemp(t.TempDir(), "upload-*")
	if err != nil {
		t.Fatalf("creating the temp upload: %v", err)
	}
	if _, err := temp.WriteString(content); err != nil {
		t.Fatalf("writing the temp upload: %v", err)
	}
	if err := temp.Close(); err != nil {
		t.Fatalf("closing the temp upload: %v", err)
	}

	upload := &web.Upload{Name: name, Size: int64(len(content))}
	field := reflect.ValueOf(upload).Elem().FieldByName("path")
	reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().SetString(temp.Name())

	return upload
}

// TestGetFilePath ports FileHelperTest::testGetFilePath: an upload is
// stored with its slugified name and original extension and the stored path
// is answered; a string the disk holds is answered unchanged; a string the
// disk does not hold answers the empty string (the PHP null).
func TestGetFilePath(t *testing.T) {
	client := tests.New(t, laraveltest.FakeDisk())
	ctx := client.Context()

	disk, err := tenancy.Disk(ctx)
	if err != nil {
		t.Fatalf("resolving the tenant disk: %v", err)
	}

	// The upload branch: the file is stored with its slugified name and
	// original extension, and the stored path is answered.
	stored, err := files.GetFilePath(ctx, newUpload(t, "new-file.jpg", "jpeg bytes"), "/")
	if err != nil {
		t.Fatalf("storing the upload: %v", err)
	}
	if path.Base(stored) != "new-file.jpg" {
		t.Errorf("the stored path %q does not end in new-file.jpg", stored)
	}
	if exists, err := disk.Exists(ctx, stored); err != nil || !exists {
		t.Errorf("the stored file %q is not on the disk: %v", stored, err)
	}

	// A name with spaces is slugified.
	stored, err = files.GetFilePath(ctx, newUpload(t, "name with space.jpg", "jpeg bytes"), "/")
	if err != nil {
		t.Fatalf("storing the upload: %v", err)
	}
	if path.Base(stored) != "name-with-space.jpg" {
		t.Errorf("the stored path %q does not end in name-with-space.jpg", stored)
	}
	if exists, err := disk.Exists(ctx, stored); err != nil || !exists {
		t.Errorf("the stored file %q is not on the disk: %v", stored, err)
	}

	// The string branch: a path the disk holds is answered unchanged.
	if err := disk.Put(ctx, "images/test.jpg", []byte("jpeg bytes")); err != nil {
		t.Fatalf("seeding the disk: %v", err)
	}
	answered, err := files.GetFilePath(ctx, "images/test.jpg", "/")
	if err != nil {
		t.Fatalf("resolving the existing path: %v", err)
	}
	if answered != "images/test.jpg" {
		t.Errorf("GetFilePath answered %q, want images/test.jpg", answered)
	}

	// A string the disk does not hold answers the empty string.
	missing, err := files.GetFilePath(ctx, "images/nope.jpg", "/")
	if err != nil {
		t.Fatalf("resolving the missing path: %v", err)
	}
	if missing != "" {
		t.Errorf("GetFilePath answered %q for a missing path, want the empty string", missing)
	}
}

// TestGetMimesRule ports FileHelper::getMimesRule: the "mimes:" rule string
// built from the files.mimes config value, or the empty string when the
// config holds no mimes.
func TestGetMimesRule(t *testing.T) {
	// The PHP default mimes list.
	if got, want := files.GetMimesRule(context.Background()), "mimes:"+defaultMimesForTest; got != want {
		t.Errorf("GetMimesRule = %q, want %q", got, want)
	}

	// FILES_MIMES overrides the default.
	t.Setenv(files.MimesEnv, "pdf,png")
	if got, want := files.GetMimesRule(context.Background()), "mimes:pdf,png"; got != want {
		t.Errorf("GetMimesRule = %q, want %q", got, want)
	}

	// An empty FILES_MIMES falls back to the default, so the rule is never
	// empty while the config holds mimes.
	t.Setenv(files.MimesEnv, "")
	if got, want := files.GetMimesRule(context.Background()), "mimes:"+defaultMimesForTest; got != want {
		t.Errorf("GetMimesRule = %q, want %q", got, want)
	}
}

// defaultMimesForTest is the PHP config's default files.mimes value, the
// same one files.Mimes answers when FILES_MIMES is unset.
const defaultMimesForTest = "avi,mov,mp3,mp4,wmv,pdf,doc,docx,ppt,png,jpg,jpeg,gif,webp,svg,xlsx,zip"

// The helpers below set up the tenants the HTTP tests send requests to, the
// Go counterpart of the PHP files package's TestCase (api/packages/files/
// tests/TestCase.php): it fakes the default disk (Storage::fake()) and
// creates a user holding the file permissions. The Go harness fakes the
// default disk the same way and points the app's storage path at a temporary
// directory, so the tenants' local disks — the no-S3 fallback tenancy.Disk
// gives each tenant beneath storage/app/tenants — never touch the repository's
// storage tree and never leak files between tests (the tenancytest slugs are
// fixed, "a" and "b").

// newFilesClient builds the test client: the default disk faked (the PHP
// TestCase's Storage::fake()) and the app's storage path pointed at a
// temporary directory, so the tenants' local disks are isolated per test.
func newFilesClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t,
		laraveltest.FakeDisk(),
		laraveltest.Env(map[string]string{"APP_BASE_PATH": t.TempDir()}),
	)
}

// fileListEntry is one listing entry as the API answers it: the name, url,
// created_at, mime and isDir fields the PHP metadataToArray builds.
type fileListEntry = files.Entry

// fileListPage is the manual pagination envelope the list and find endpoints
// answer inside data: the PHP controller's hand-built array.
type fileListPage struct {
	CurrentPage int             `json:"current_page"`
	PerPage     int             `json:"per_page"`
	LastPage    int             `json:"last_page"`
	Total       int             `json:"total"`
	Data        []fileListEntry `json:"data"`
}

// fileListEnvelope decodes the compat.OK body around a manual pagination
// envelope.
type fileListEnvelope struct {
	Success bool         `json:"success"`
	Message string       `json:"message"`
	Data    fileListPage `json:"data"`
}

// setupTenant prepares tenant for an HTTP test: it stores a fresh Passport
// key pair on the tenant, creates the personal access client passport.Issue
// issues tokens for, drops the registry's cached entry so requests resolve
// the tenant with its new keys, creates a user holding the five file
// permissions (the PHP TestCase's user) and returns the user with a bearer
// token issued for it, plus the tenant struct carrying the new keys — later
// helpers need it to issue more tokens for the same tenant.
func setupTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) (models.User, string, tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	user := createUser(t, client, tenant, name, email)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, &user,
			files.PermissionFileList,
			files.PermissionFileListSelf,
			files.PermissionFileCreate,
			files.PermissionFileDelete,
			files.PermissionFileUpdate,
		)
	}); err != nil {
		t.Fatalf("granting the permissions: %v", err)
	}

	return user, issueToken(t, client, tenant, &user), tenant
}

// newToken creates a user of tenant and returns a bearer token issued for
// it, without granting any permission.
func newToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) string {
	t.Helper()

	user := createUser(t, client, tenant, name, email)

	return issueToken(t, client, tenant, &user)
}

// newSelfUser creates a user of tenant holding only the file_list_self
// permission and the given access_to_directories, and answers a bearer token
// for it — the PHP access_to_directories tests' user. The tenant must already
// carry the passport keys and the personal access client (setupTenant sets
// them up).
func newSelfUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string, directories []string) string {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{
			Name:                name,
			Email:               strPtr(email),
			AccessToDirectories: &db.JSON[[]string]{V: directories},
		}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		return permissions.GivePermission(ctx, &user, files.PermissionFileListSelf)
	}); err != nil {
		t.Fatalf("creating the file_list_self user: %v", err)
	}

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

// createUser creates a user in tenant's database and returns it.
func createUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: strPtr(email)}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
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

// withTenantDisk runs fn against tenant's disk inside the tenant's context.
func withTenantDisk(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, fn func(ctx context.Context, disk *storage.Disk)) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return err
		}
		fn(ctx, disk)

		return nil
	}); err != nil {
		t.Fatalf("the tenant disk operation: %v", err)
	}
}

// diskPut writes contents to path on tenant's disk, the Go counterpart of
// the PHP test's $this->disk->putFileAs.
func diskPut(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, path string, contents []byte) {
	t.Helper()

	withTenantDisk(t, client, tenant, func(ctx context.Context, disk *storage.Disk) {
		if err := disk.Put(ctx, path, contents); err != nil {
			t.Fatalf("writing the file to the tenant disk: %v", err)
		}
	})
}

// diskMakeDirectory creates path on tenant's disk, the Go counterpart of
// the PHP test's $this->disk->makeDirectory.
func diskMakeDirectory(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, path string) {
	t.Helper()

	withTenantDisk(t, client, tenant, func(ctx context.Context, disk *storage.Disk) {
		if err := disk.MakeDirectory(ctx, path); err != nil {
			t.Fatalf("creating the directory on the tenant disk: %v", err)
		}
	})
}
