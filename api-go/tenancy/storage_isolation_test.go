package tenancy_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/storage"

	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports api/packages/tenancy/tests/Integration/StorageIsolationTest.php
// against what the Go stack supports today. The PHP test runs the real
// provisioning commands against a real SeaweedFS and proves the keys that land
// in each tenant's env file work on that tenant's bucket and are refused on the
// other's. The Go port has no real object store in the test environment, so it
// runs against a fake S3 store (the seam task 101106's provisioner tests use):
// the keys-work-on-own-bucket property becomes "the tenant disk resolves to the
// tenant's bucket and credentials, and the store refuses the other tenant's
// keys". What could not be proved without a real store is recorded in
// port/packages/tenancy/deviations.md.

// fakeObjectStore is an httptest server that speaks the minimal S3 REST: it
// keeps objects per bucket, records the bucket and the access key each request
// signs with, and — for the buckets in allowed — refuses a request whose key is
// not the bucket's own with the 403 the real store's bucket policy answers. It
// is the Go counterpart of the PHP test's real SeaweedFS.
type fakeObjectStore struct {
	server *httptest.Server

	mu       sync.Mutex
	objects  map[string]map[string][]byte // bucket => key => body
	allowed  map[string]string            // bucket => the only access key it accepts
	requests []objectStoreRequest
}

// objectStoreRequest is one recorded request: the method, the bucket and key it
// touched, and the access key id it signed with.
type objectStoreRequest struct {
	method    string
	bucket    string
	key       string
	accessKey string
}

// newObjectStore starts the fake object store and stops it with the test.
func newObjectStore(t *testing.T) *fakeObjectStore {
	t.Helper()

	f := &fakeObjectStore{
		objects: map[string]map[string][]byte{},
		allowed: map[string]string{},
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)

	return f
}

// handle answers one S3 request: it records it, enforces the bucket's allowed
// key when one is set, then serves the object store.
func (f *fakeObjectStore) handle(w http.ResponseWriter, r *http.Request) {
	bucket, key := splitBucketKey(r.URL.Path)
	accessKey := accessKeyOf(r.Header.Get("Authorization"))

	f.mu.Lock()
	f.requests = append(f.requests, objectStoreRequest{method: r.Method, bucket: bucket, key: key, accessKey: accessKey})
	allowed, enforced := f.allowed[bucket]
	f.mu.Unlock()

	if enforced && allowed != accessKey {
		writeS3Error(w, http.StatusForbidden, "AccessDenied", "Access Denied")
		return
	}

	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		if f.objects[bucket] == nil {
			f.objects[bucket] = map[string][]byte{}
		}
		f.objects[bucket][key] = body
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		f.mu.Lock()
		body, ok := f.objects[bucket][key]
		f.mu.Unlock()
		if !ok {
			writeS3Error(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.")
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	case http.MethodHead:
		f.mu.Lock()
		_, ok := f.objects[bucket][key]
		f.mu.Unlock()
		if ok {
			w.WriteHeader(http.StatusOK)
			return
		}
		writeS3Error(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.")
	case http.MethodDelete:
		f.mu.Lock()
		delete(f.objects[bucket], key)
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// allow records the only access key a bucket accepts; a bucket without one
// accepts any key.
func (f *fakeObjectStore) allow(bucket, accessKey string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.allowed[bucket] = accessKey
}

// requestsFor returns the recorded requests that touched a bucket.
func (f *fakeObjectStore) requestsFor(bucket string) []objectStoreRequest {
	f.mu.Lock()
	defer f.mu.Unlock()

	var out []objectStoreRequest
	for _, r := range f.requests {
		if r.bucket == bucket {
			out = append(out, r)
		}
	}

	return out
}

// has reports whether a bucket holds a key.
func (f *fakeObjectStore) has(bucket, key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	_, ok := f.objects[bucket][key]

	return ok
}

// disk returns an S3 disk config pointed at the fake store, with the given
// bucket and credentials.
func (f *fakeObjectStore) disk(bucket, accessKey, secretKey string) config.S3Disk {
	return config.S3Disk{
		Bucket:      bucket,
		Region:      "us-east-1",
		Endpoint:    f.server.URL,
		PathStyle:   true,
		Credentials: config.AWSCredentials{AccessKeyID: accessKey, SecretAccessKey: secretKey},
	}
}

// splitBucketKey splits a path-style S3 path into its bucket and key.
func splitBucketKey(path string) (string, string) {
	bucket, key, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")

	return bucket, key
}

// accessKeyOf reads the access key id out of a SigV4 Authorization header:
// "AWS4-HMAC-SHA256 Credential=<key>/<date>/<region>/s3/aws4_request, ...".
func accessKeyOf(authorization string) string {
	_, rest, ok := strings.Cut(authorization, "Credential=")
	if !ok {
		return ""
	}

	key, _, _ := strings.Cut(rest, "/")

	return key
}

// writeS3Error answers an S3 error document, the shape the SDK deserialises.
func writeS3Error(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, message)
}

// setStorageKeys stores a storage key pair on the tenant: it writes the
// encrypted columns and updates the struct, the way provisioning stores the
// keys it issues.
func setStorageKeys(t *testing.T, ctx context.Context, tenant *tenancy.Tenant, key, secret string) {
	t.Helper()

	if err := model.Update(ctx, tenant, db.Values{
		"storage_key":    key,
		"storage_secret": secret,
	}); err != nil {
		t.Fatalf("storing the %s storage keys: %v", tenant.Slug, err)
	}

	tenant.StorageKey = &crypt.Encrypted[string]{Value: key}
	tenant.StorageSecret = &crypt.Encrypted[string]{Value: secret}
}

// writeViaDisk writes contents to name through the tenant's disk.
func writeViaDisk(t *testing.T, ctx context.Context, tenant tenancy.Tenant, name, contents string) {
	t.Helper()

	if err := tenancy.Run(ctx, tenant, func(ctx context.Context) error {
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return err
		}

		return disk.Put(ctx, name, []byte(contents))
	}); err != nil {
		t.Fatalf("writing %s on the %s disk: %v", name, tenant.Slug, err)
	}
}

// readViaDisk reads name through the tenant's disk and checks the contents.
func readViaDisk(t *testing.T, ctx context.Context, tenant tenancy.Tenant, name, want string) {
	t.Helper()

	if err := tenancy.Run(ctx, tenant, func(ctx context.Context) error {
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return err
		}

		got, err := disk.Get(ctx, name)
		if err != nil {
			return err
		}
		if string(got) != want {
			t.Errorf("the %s disk read %q, want %q", tenant.Slug, got, want)
		}

		return nil
	}); err != nil {
		t.Fatalf("reading %s on the %s disk: %v", name, tenant.Slug, err)
	}
}

// s3Env points the platform's S3 disk at the fake store with the platform keys.
func s3Env(endpoint string) map[string]string {
	return map[string]string{
		"AWS_BUCKET":                  "platform-bucket",
		"AWS_ENDPOINT":                endpoint,
		"AWS_USE_PATH_STYLE_ENDPOINT": "true",
		"AWS_DEFAULT_REGION":          "us-east-1",
		"AWS_ACCESS_KEY_ID":           "platform-key",
		"AWS_SECRET_ACCESS_KEY":       "platform-secret",
	}
}

// TestTenantDisksResolveToTheTenantBucketAndCredentials ports the PHP
// testATenantsKeysWorkOnItsOwnBucketAndAreRefusedOnTheOthers resolution half:
// the tenant disk resolves to the tenant's own bucket and signs with the
// tenant's own credentials — never the platform's — and the object lands in the
// tenant's bucket, invisible to the other tenant's bucket.
func TestTenantDisksResolveToTheTenantBucketAndCredentials(t *testing.T) {
	store := newObjectStore(t)

	client := tests.New(t, laraveltest.Env(s3Env(store.server.URL)))
	ctx, cancel := context.WithTimeout(client.Context(), isolationTimeout)
	defer cancel()

	a, b := tenancytest.TwoTenants(t, client)

	// Provisioning gives each tenant its own storage key pair.
	setStorageKeys(t, ctx, &a, "a-key", "a-secret")
	setStorageKeys(t, ctx, &b, "b-key", "b-secret")

	// Write through each tenant's disk.
	writeViaDisk(t, ctx, a, "a.txt", "A's file")
	writeViaDisk(t, ctx, b, "b.txt", "B's file")

	// Tenant a's object landed in a's bucket, signed with a's key...
	if !store.has("ulams-a", "a.txt") {
		t.Error("tenant a's object is not in a's bucket")
	}
	// ...and not in b's bucket; the other way round too.
	if store.has("ulams-b", "a.txt") {
		t.Error("tenant a's object leaked into b's bucket")
	}
	if !store.has("ulams-b", "b.txt") {
		t.Error("tenant b's object is not in b's bucket")
	}
	if store.has("ulams-a", "b.txt") {
		t.Error("tenant b's object leaked into a's bucket")
	}

	// The requests to a's bucket all signed with a's key, and to b's with
	// b's — neither tenant got the platform key, the PHP assertion that "a
	// tenant does not get the platform key".
	for _, r := range store.requestsFor("ulams-a") {
		if r.accessKey != "a-key" {
			t.Errorf("a request to a's bucket signed with %q, want a-key", r.accessKey)
		}
	}
	for _, r := range store.requestsFor("ulams-b") {
		if r.accessKey != "b-key" {
			t.Errorf("a request to b's bucket signed with %q, want b-key", r.accessKey)
		}
	}
	for _, r := range store.requests {
		if r.accessKey == "platform-key" {
			t.Error("a tenant request used the platform key")
		}
	}
}

// TestATenantsKeysAreRefusedOnTheOthersBucket ports the PHP
// testATenantsKeysWorkOnItsOwnBucketAndAreRefusedOnTheOthers refusal half: the
// keys that work on a tenant's own bucket are refused on the other tenant's
// bucket. The real store enforces this with the bucket policy; the fake
// enforces it with the allowed-key map, and the refusal is the 403 the policy
// answers.
func TestATenantsKeysAreRefusedOnTheOthersBucket(t *testing.T) {
	store := newObjectStore(t)
	store.allow("ulams-a", "a-key")
	store.allow("ulams-b", "b-key")

	client := tests.New(t, laraveltest.Env(s3Env(store.server.URL)))
	ctx, cancel := context.WithTimeout(client.Context(), isolationTimeout)
	defer cancel()

	a, b := tenancytest.TwoTenants(t, client)
	setStorageKeys(t, ctx, &a, "a-key", "a-secret")
	setStorageKeys(t, ctx, &b, "b-key", "b-secret")

	// Each tenant writes and reads its own bucket: the owner works.
	writeViaDisk(t, ctx, a, "a.txt", "A's file")
	readViaDisk(t, ctx, a, "a.txt", "A's file")
	writeViaDisk(t, ctx, b, "b.txt", "B's file")
	readViaDisk(t, ctx, b, "b.txt", "B's file")

	// Tenant a's key on tenant b's bucket is refused: the disk a's key signs
	// with, pointed at b's bucket, gets the 403 for a write and a read.
	crossDisk, err := storage.Build(ctx, store.disk("ulams-b", "a-key", "a-secret"))
	if err != nil {
		t.Fatalf("building the cross disk: %v", err)
	}
	if err := crossDisk.Put(ctx, "planted.txt", []byte("x")); err == nil {
		t.Error("tenant a's key wrote to b's bucket, want the 403 refusal")
	}
	if _, err := crossDisk.Get(ctx, "a.txt"); err == nil {
		t.Error("tenant a's key read b's bucket, want the 403 refusal")
	}

	// The other way round: b's key on a's bucket is refused too.
	otherDisk, err := storage.Build(ctx, store.disk("ulams-a", "b-key", "b-secret"))
	if err != nil {
		t.Fatalf("building the other disk: %v", err)
	}
	if err := otherDisk.Delete(ctx, "a.txt"); err == nil {
		t.Error("tenant b's key deleted from a's bucket, want the 403 refusal")
	}

	// The refusals reached the store with the right keys: a's write to b's
	// bucket signed with a's key, b's delete of a's bucket with b's.
	if reqs := store.requestsFor("ulams-b"); len(reqs) == 0 || reqs[len(reqs)-1].accessKey != "a-key" {
		t.Errorf("the refused write to b's bucket did not sign with a's key: %v", reqs)
	}
}

// TestTenantDisksWithoutS3FallBackToTheTenantDirectory covers the local
// fallback (deviation 14): without S3 configured, the tenant disk is a local
// directory of its own beneath storage/app/tenants, and the files stay in it —
// invisible to the other tenant's directory.
func TestTenantDisksWithoutS3FallBackToTheTenantDirectory(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), isolationTimeout)
	defer cancel()

	a, b := tenancytest.TwoTenants(t, client)

	base := config.From(ctx).App
	dirA := base.StoragePath("app", "tenants", a.Slug)
	dirB := base.StoragePath("app", "tenants", b.Slug)
	t.Cleanup(func() {
		_ = os.RemoveAll(dirA)
		_ = os.RemoveAll(dirB)
	})

	writeViaDisk(t, ctx, a, "a.txt", "A's file")

	// The file landed in a's own directory...
	if _, err := os.Stat(filepath.Join(dirA, "a.txt")); err != nil {
		t.Errorf("a's file is not in a's tenant directory: %v", err)
	}
	// ...and not in b's.
	if _, err := os.Stat(filepath.Join(dirB, "a.txt")); err == nil {
		t.Error("a's file leaked into b's tenant directory")
	}

	// b's disk resolves to b's own directory: a's file is invisible there.
	if err := tenancy.Run(ctx, b, func(ctx context.Context) error {
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return err
		}

		exists, err := disk.Exists(ctx, "a.txt")
		if err != nil {
			return err
		}
		if exists {
			t.Error("b's disk sees a's file, want it invisible")
		}

		return nil
	}); err != nil {
		t.Fatalf("checking b's disk: %v", err)
	}
}