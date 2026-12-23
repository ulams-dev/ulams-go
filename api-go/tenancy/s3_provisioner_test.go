package tenancy_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"app/tenancy"
)

// The tests in this file port the PHP package's
// tests/Unit/S3BucketProvisionerTest.php and cover the S3 bucket
// provisioner.
//
// The PHP tests fake the SDK with a MockHandler that records the command
// names and answers queued results. The Go port points the real SDK client at
// an httptest server that speaks the minimal S3 XML: the fake records every
// request as the command name the PHP handler records ("HeadBucket:<bucket>"
// and friends) and answers the queued responses in order, so the tests walk
// the real signing, protocol and error-deserialisation path.

// fakeS3Response is one queued answer of the fake object store.
type fakeS3Response struct {
	status int
	body   string
}

// fakeS3 is the test double for the object store: an httptest server that
// records every request as a command and answers the queued responses in
// order, the PHP test's MockHandler at the HTTP level.
type fakeS3 struct {
	server *httptest.Server

	mu       sync.Mutex
	commands []string
	policies []string
	answers  []fakeS3Response
}

// newFakeS3 starts the fake object store and stops it with the test.
func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()

	f := &fakeS3{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		command, policy := s3Command(r)

		f.mu.Lock()
		f.commands = append(f.commands, command)
		if policy != "" {
			f.policies = append(f.policies, policy)
		}

		var answer fakeS3Response
		if len(f.answers) > 0 {
			answer, f.answers = f.answers[0], f.answers[1:]
		} else {
			t.Errorf("the fake store got %s with no queued response", command)
			answer = fakeS3Response{status: http.StatusInternalServerError}
		}
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(answer.status)
		_, _ = w.Write([]byte(answer.body))
	}))
	t.Cleanup(f.server.Close)

	return f
}

// then queues one answer for the next command.
func (f *fakeS3) then(status int, body string) *fakeS3 {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.answers = append(f.answers, fakeS3Response{status: status, body: body})

	return f
}

// Commands returns the recorded command names, in order.
func (f *fakeS3) Commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.commands)
}

// Policies returns the recorded policy documents, in order.
func (f *fakeS3) Policies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.policies)
}

// s3Command maps a request to the command name the PHP test records, path
// style requests only, and returns the policy document of a PutBucketPolicy.
func s3Command(r *http.Request) (string, string) {
	bucket := strings.TrimPrefix(r.URL.Path, "/")
	query := r.URL.Query()
	_, isPolicy := query["policy"]
	_, isList := query["list-type"]
	_, isDelete := query["delete"]

	switch {
	case r.Method == http.MethodHead:
		return "HeadBucket:" + bucket, ""
	case r.Method == http.MethodPut && isPolicy:
		body, _ := io.ReadAll(r.Body)

		return "PutBucketPolicy:" + bucket, string(body)
	case r.Method == http.MethodPut:
		return "CreateBucket:" + bucket, ""
	case r.Method == http.MethodDelete:
		return "DeleteBucket:" + bucket, ""
	case r.Method == http.MethodGet && isList:
		return "ListObjectsV2:" + bucket, ""
	case r.Method == http.MethodPost && isDelete:
		return "DeleteObjects:" + bucket, ""
	default:
		return r.Method + " " + r.URL.Path, ""
	}
}

// newS3Provisioner returns the provisioner whose client talks to the fake
// store, the PHP test's `new S3BucketProvisioner($client)` with its mock
// handler.
func newS3Provisioner(t *testing.T, store *fakeS3, publicReadPolicy bool) *tenancy.S3BucketProvisioner {
	t.Helper()

	client := s3.New(s3.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(store.server.URL),
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider("k", "s", ""),
	})

	return tenancy.NewS3BucketProvisioner(client, publicReadPolicy)
}

// listObjectsXML is the ListObjectsV2 answer listing the keys.
func listObjectsXML(bucket string, keys ...string) string {
	var contents strings.Builder
	for _, key := range keys {
		contents.WriteString("<Contents><Key>" + key + "</Key><Size>1</Size><StorageClass>STANDARD</StorageClass></Contents>")
	}

	return `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>` + bucket + `</Name><Prefix></Prefix><KeyCount>` + strconv.Itoa(len(keys)) + `</KeyCount><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>` + contents.String() + `</ListBucketResult>`
}

// deleteObjectsXML is the DeleteObjects answer confirming the keys.
func deleteObjectsXML(keys ...string) string {
	var deleted strings.Builder
	for _, key := range keys {
		deleted.WriteString("<Deleted><Key>" + key + "</Key></Deleted>")
	}

	return `<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">` + deleted.String() + `</DeleteResult>`
}

// TestS3BucketProvisionerCreatesTheMissingBucketWithThePolicy ports
// testCreatesMissingBucketWithPublicReadPolicy: the headBucket 404, the
// createBucket and the public-read policy in that order.
func TestS3BucketProvisionerCreatesTheMissingBucketWithThePolicy(t *testing.T) {
	store := newFakeS3(t)
	store.then(http.StatusNotFound, "").then(http.StatusOK, "").then(http.StatusOK, "")

	provisioner := newS3Provisioner(t, store, true)
	if err := provisioner.Ensure(context.Background(), "ulams-coffee"); err != nil {
		t.Fatalf("ensuring the bucket: %v", err)
	}

	want := []string{"HeadBucket:ulams-coffee", "CreateBucket:ulams-coffee", "PutBucketPolicy:ulams-coffee"}
	if got := store.Commands(); !slices.Equal(got, want) {
		t.Fatalf("the commands are %v, want %v", got, want)
	}

	policies := store.Policies()
	if len(policies) != 1 {
		t.Fatalf("the store got %d policies, want 1", len(policies))
	}

	var policy tenancy.PolicyDocument
	if err := json.Unmarshal([]byte(policies[0]), &policy); err != nil {
		t.Fatalf("decoding the policy: %v", err)
	}

	if len(policy.Statement) != 1 || len(policy.Statement[0].Action) != 1 || policy.Statement[0].Action[0] != "s3:GetObject" {
		t.Errorf("the policy actions are %v, want [s3:GetObject]", policy.Statement)
	}

	if want := []string{"arn:aws:s3:::ulams-coffee/*"}; !slices.Equal(policy.Statement[0].Resource, want) {
		t.Errorf("the policy resources are %v, want %v", policy.Statement[0].Resource, want)
	}
}

// TestS3BucketProvisionerNoPolicyWhenTheStoreHasNone ports
// testNoPolicyIsAttachedWhenTheStoreHasNone: a store without bucket policies
// (Cloudflare R2) gets the bucket and nothing else.
func TestS3BucketProvisionerNoPolicyWhenTheStoreHasNone(t *testing.T) {
	store := newFakeS3(t)
	store.then(http.StatusNotFound, "").then(http.StatusOK, "")

	provisioner := newS3Provisioner(t, store, false)
	if err := provisioner.Ensure(context.Background(), "ulams-coffee"); err != nil {
		t.Fatalf("ensuring the bucket: %v", err)
	}

	want := []string{"HeadBucket:ulams-coffee", "CreateBucket:ulams-coffee"}
	if got := store.Commands(); !slices.Equal(got, want) {
		t.Errorf("the commands are %v, want %v", got, want)
	}
}

// TestS3FromConfigTurnsThePolicyOff ports testConfigTurnsThePolicyOff: the
// ulams_tenancy.s3 configuration reaches the provisioner, and a store
// configured without the public-read policy gets no policy.
func TestS3FromConfigTurnsThePolicyOff(t *testing.T) {
	store := newFakeS3(t)
	t.Setenv("TENANCY_S3_ENDPOINT", store.server.URL)
	t.Setenv("AWS_USE_PATH_STYLE_ENDPOINT", "true")
	t.Setenv("TENANCY_S3_PUBLIC_READ_POLICY", "false")
	store.then(http.StatusNotFound, "").then(http.StatusOK, "")

	provisioner := tenancy.S3FromConfig(context.Background())
	if provisioner == nil {
		t.Fatal("S3FromConfig answered no provisioner")
	}

	if err := provisioner.Ensure(context.Background(), "ulams-coffee"); err != nil {
		t.Fatalf("ensuring the bucket: %v", err)
	}

	want := []string{"HeadBucket:ulams-coffee", "CreateBucket:ulams-coffee"}
	if got := store.Commands(); !slices.Equal(got, want) {
		t.Errorf("the commands are %v, want %v", got, want)
	}
}

// TestS3BucketProvisionerExistingBucketIsNotCreatedAgain ports
// testExistingBucketIsNotCreatedAgain: the headBucket 200 skips the
// createBucket.
func TestS3BucketProvisionerExistingBucketIsNotCreatedAgain(t *testing.T) {
	store := newFakeS3(t)
	store.then(http.StatusOK, "").then(http.StatusOK, "")

	provisioner := newS3Provisioner(t, store, true)
	if err := provisioner.Ensure(context.Background(), "ulams-coffee"); err != nil {
		t.Fatalf("ensuring the bucket: %v", err)
	}

	want := []string{"HeadBucket:ulams-coffee", "PutBucketPolicy:ulams-coffee"}
	if got := store.Commands(); !slices.Equal(got, want) {
		t.Errorf("the commands are %v, want %v", got, want)
	}
}

// TestS3BucketProvisionerDeleteIgnoresMissingBucket ports
// testDeleteIgnoresMissingBucket: the headBucket 404 ends the delete without
// an error.
func TestS3BucketProvisionerDeleteIgnoresMissingBucket(t *testing.T) {
	store := newFakeS3(t)
	store.then(http.StatusNotFound, "")

	provisioner := newS3Provisioner(t, store, true)
	if err := provisioner.Delete(context.Background(), "ulams-gone"); err != nil {
		t.Fatalf("deleting the missing bucket: %v", err)
	}

	want := []string{"HeadBucket:ulams-gone"}
	if got := store.Commands(); !slices.Equal(got, want) {
		t.Errorf("the commands are %v, want %v", got, want)
	}
}

// TestS3BucketProvisionerDeleteEmptiesAndRemovesTheBucket ports
// testDeleteEmptiesAndRemovesTheBucket: the headBucket, the listing, the
// multi-object delete and the deleteBucket, in that order.
func TestS3BucketProvisionerDeleteEmptiesAndRemovesTheBucket(t *testing.T) {
	store := newFakeS3(t)
	store.then(http.StatusOK, "").
		then(http.StatusOK, listObjectsXML("ulams-old", "a.png", "b.png")).
		then(http.StatusOK, deleteObjectsXML("a.png", "b.png")).
		then(http.StatusOK, "")

	provisioner := newS3Provisioner(t, store, true)
	if err := provisioner.Delete(context.Background(), "ulams-old"); err != nil {
		t.Fatalf("deleting the bucket: %v", err)
	}

	commands := store.Commands()
	if len(commands) == 0 || commands[0] != "HeadBucket:ulams-old" {
		t.Fatalf("the first command is %q, want %q", commands[0], "HeadBucket:ulams-old")
	}

	if !slices.Contains(commands, "DeleteObjects:ulams-old") {
		t.Errorf("the commands %v carry no DeleteObjects", commands)
	}

	if last := commands[len(commands)-1]; last != "DeleteBucket:ulams-old" {
		t.Errorf("the last command is %q, want %q", last, "DeleteBucket:ulams-old")
	}
}