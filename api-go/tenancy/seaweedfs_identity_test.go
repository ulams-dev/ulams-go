package tenancy_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/iam"

	"app/tenancy"
)

// The tests in this file port the PHP package's
// tests/Unit/SeaweedFsIdentityProvisionerTest.php and cover the SeaweedFS
// embedded-IAM identity provisioner.
//
// The PHP tests fake the SDK with a MockHandler that records the command
// names and arguments and answers queued results. The Go port points the real
// SDK client at an httptest server that speaks the minimal IAM query-protocol
// XML: the fake records every call as the action with its form arguments and
// answers the queued responses in order, so the tests walk the real signing,
// protocol and error-deserialisation path.
//
// The credentials-redaction test of the PHP file is already ported:
// TestStorageCredentialsRedactTheSecret in models_test.go covers the
// StorageCredentials serialisation, and
// TestSeaweedFsIdentityCredentialsDoNotShowTheSecret covers the credentials
// the provisioner issues.

// fakeIamCommand is one recorded IAM call: the action and the form arguments,
// the PHP test's ['name' => ..., 'args' => ...] entries.
type fakeIamCommand struct {
	name string
	args url.Values
}

// fakeIamResponse is one queued answer of the fake IAM API.
type fakeIamResponse struct {
	status int
	body   string
}

// fakeIam is the test double for the SeaweedFS embedded IAM API: an httptest
// server that records every call and answers the queued responses in order,
// the PHP test's MockHandler at the HTTP level.
type fakeIam struct {
	server *httptest.Server

	mu       sync.Mutex
	commands []fakeIamCommand
	answers  []fakeIamResponse
}

// newFakeIam starts the fake IAM API and stops it with the test.
func newFakeIam(t *testing.T) *fakeIam {
	t.Helper()

	f := &fakeIam{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parsing the IAM request: %v", err)
		}

		f.mu.Lock()
		f.commands = append(f.commands, fakeIamCommand{name: r.Form.Get("Action"), args: r.Form})

		var answer fakeIamResponse
		if len(f.answers) > 0 {
			answer, f.answers = f.answers[0], f.answers[1:]
		} else {
			t.Errorf("the fake IAM got %s with no queued response", f.commands[len(f.commands)-1].name)
			answer = fakeIamResponse{status: http.StatusInternalServerError}
		}
		f.mu.Unlock()

		w.Header().Set("Content-Type", "text/xml")
		w.WriteHeader(answer.status)
		_, _ = w.Write([]byte(answer.body))
	}))
	t.Cleanup(f.server.Close)

	return f
}

// then queues one answer for the next call.
func (f *fakeIam) then(status int, body string) *fakeIam {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.answers = append(f.answers, fakeIamResponse{status: status, body: body})

	return f
}

// Names returns the recorded action names, in order.
func (f *fakeIam) Names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	names := make([]string, 0, len(f.commands))
	for _, command := range f.commands {
		names = append(names, command.name)
	}

	return names
}

// Commands returns the recorded calls, in order.
func (f *fakeIam) Commands() []fakeIamCommand {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.commands)
}

// iamErrorBody is the error response body the PHP test's error() helper
// builds: the code the provisioner reports, and the secret the provisioner
// must never surface — it sits in both the message and a non-standard element
// so a leaked response body cannot hide.
func iamErrorBody(code string) string {
	return `<ErrorResponse><Error><Code>` + code + `</Code><Message>body: LEAKED-SECRET</Message><Secret>LEAKED-SECRET</Secret></Error><RequestId>abc</RequestId></ErrorResponse>`
}

// keysXML is the ListAccessKeys answer listing the user's keys, the PHP
// test's keys() helper.
func keysXML(ids ...string) string {
	var members strings.Builder
	for _, id := range ids {
		members.WriteString("<member><UserName>ulams-acme</UserName><AccessKeyId>" + id + "</AccessKeyId><Status>Active</Status></member>")
	}

	return `<ListAccessKeysResponse><ListAccessKeysResult><AccessKeyMetadata>` + members.String() + `</AccessKeyMetadata><IsTruncated>false</IsTruncated></ListAccessKeysResult></ListAccessKeysResponse>`
}

// newKeyXML is the CreateAccessKey answer issuing a new key, the PHP test's
// newKey() helper.
func newKeyXML(id, secret string) string {
	return `<CreateAccessKeyResponse><CreateAccessKeyResult><accessKey><UserName>ulams-acme</UserName><AccessKeyId>` + id + `</AccessKeyId><SecretAccessKey>` + secret + `</SecretAccessKey><Status>Active</Status></accessKey></CreateAccessKeyResult></CreateAccessKeyResponse>`
}

// okXML is the answer of a call whose result carries nothing.
func okXML(action string) string {
	return `<` + action + `Response><` + action + `Result></` + action + `Result></` + action + `Response>`
}

// newIamProvisioner returns the provisioner whose client talks to the fake
// IAM API, the PHP test's `new SeaweedFsIdentityProvisioner($client)` with
// its mock handler.
func newIamProvisioner(t *testing.T, store *fakeIam) *tenancy.SeaweedFsIdentityProvisioner {
	t.Helper()

	client := iam.New(iam.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(store.server.URL),
		Credentials:  credentials.NewStaticCredentialsProvider("admin", "admin-secret", ""),
	})

	return tenancy.NewSeaweedFsIdentityProvisioner(client)
}

// TestSeaweedFsIdentityEnsureCreatesTheIdentityPolicyAndKeyForANewTenant
// ports testEnsureCreatesTheIdentityPolicyAndKeyForANewTenant: the user
// creation, the policy, the key and the prune listing, in that order.
func TestSeaweedFsIdentityEnsureCreatesTheIdentityPolicyAndKeyForANewTenant(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusOK, okXML("CreateUser")).
		then(http.StatusOK, okXML("PutUserPolicy")).
		then(http.StatusOK, newKeyXML("AKIANEWKEY0123456789", "new-secret")).
		then(http.StatusOK, keysXML("AKIANEWKEY0123456789"))

	provisioner := newIamProvisioner(t, store)
	credentials, err := provisioner.Ensure(context.Background(), "acme", "ulams-acme", nil)
	if err != nil {
		t.Fatalf("ensuring the identity: %v", err)
	}

	if credentials.AccessKey != "AKIANEWKEY0123456789" {
		t.Errorf("the access key is %q, want %q", credentials.AccessKey, "AKIANEWKEY0123456789")
	}
	if credentials.Secret() != "new-secret" {
		t.Errorf("the secret is %q, want %q", credentials.Secret(), "new-secret")
	}

	want := []string{"CreateUser", "PutUserPolicy", "CreateAccessKey", "ListAccessKeys"}
	if got := store.Names(); !slices.Equal(got, want) {
		t.Fatalf("the actions are %v, want %v", got, want)
	}

	if got := store.Commands()[0].args.Get("UserName"); got != "ulams-acme" {
		t.Errorf("the user name is %q, want %q", got, "ulams-acme")
	}
}

// TestSeaweedFsIdentityPolicyGrantsTheTenantBucketAndNothingElse ports
// testThePolicyGrantsTheTenantBucketAndNothingElse: one Allow statement on
// the tenant's bucket and its objects, no bucket-level action.
func TestSeaweedFsIdentityPolicyGrantsTheTenantBucketAndNothingElse(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusOK, okXML("CreateUser")).
		then(http.StatusOK, okXML("PutUserPolicy")).
		then(http.StatusOK, newKeyXML("AKIANEWKEY0123456789", "new-secret")).
		then(http.StatusOK, keysXML("AKIANEWKEY0123456789"))

	provisioner := newIamProvisioner(t, store)
	if _, err := provisioner.Ensure(context.Background(), "acme", "ulams-acme", nil); err != nil {
		t.Fatalf("ensuring the identity: %v", err)
	}

	var policy tenancy.PolicyDocument
	if err := json.Unmarshal([]byte(store.Commands()[1].args.Get("PolicyDocument")), &policy); err != nil {
		t.Fatalf("decoding the policy document: %v", err)
	}

	if len(policy.Statement) != 1 {
		t.Fatalf("the policy has %d statements, want 1", len(policy.Statement))
	}

	statement := policy.Statement[0]
	if statement.Effect != "Allow" {
		t.Errorf("the statement effect is %q, want %q", statement.Effect, "Allow")
	}

	if want := []string{"arn:aws:s3:::ulams-acme", "arn:aws:s3:::ulams-acme/*"}; !slices.Equal(statement.Resource, want) {
		t.Errorf("the statement resources are %v, want %v", statement.Resource, want)
	}

	for _, forbidden := range []string{"s3:*", "s3:PutBucketPolicy", "s3:DeleteBucket", "s3:CreateBucket"} {
		if slices.Contains(statement.Action, forbidden) {
			t.Errorf("the policy grants %s", forbidden)
		}
	}

	for _, needed := range []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:ListBucket", "s3:AbortMultipartUpload"} {
		if !slices.Contains(statement.Action, needed) {
			t.Errorf("the policy lacks %s", needed)
		}
	}
}

// TestSeaweedFsIdentityEnsureKeepsAKeyTheStoreStillKnows ports
// testEnsureKeepsAKeyTheStoreStillKnows: the existing user, the re-applied
// policy and the known key come back unchanged.
func TestSeaweedFsIdentityEnsureKeepsAKeyTheStoreStillKnows(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusConflict, iamErrorBody("EntityAlreadyExists")).
		then(http.StatusOK, okXML("PutUserPolicy")).
		then(http.StatusOK, keysXML("AKIAOLDKEY0123456789"))

	provisioner := newIamProvisioner(t, store)
	current := tenancy.NewStorageCredentials("AKIAOLDKEY0123456789", "old-secret")

	kept, err := provisioner.Ensure(context.Background(), "acme", "ulams-acme", &current)
	if err != nil {
		t.Fatalf("ensuring the identity: %v", err)
	}

	if kept.AccessKey != "AKIAOLDKEY0123456789" {
		t.Errorf("the access key is %q, want %q", kept.AccessKey, "AKIAOLDKEY0123456789")
	}
	if kept.Secret() != "old-secret" {
		t.Errorf("the secret is %q, want %q", kept.Secret(), "old-secret")
	}

	names := store.Names()
	if slices.Contains(names, "CreateAccessKey") {
		t.Errorf("the actions %v issue a new key", names)
	}
	if slices.Contains(names, "DeleteAccessKey") {
		t.Errorf("the actions %v delete a key", names)
	}
}

// TestSeaweedFsIdentityEnsureIssuesANewKeyWhenTheStoredOneIsUnknownAndDropsTheRest
// ports testEnsureIssuesANewKeyWhenTheStoredOneIsUnknownAndDropsTheRest: the
// lost key is unknown, so a fresh one is issued and the stale one pruned.
func TestSeaweedFsIdentityEnsureIssuesANewKeyWhenTheStoredOneIsUnknownAndDropsTheRest(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusConflict, iamErrorBody("EntityAlreadyExists")).
		then(http.StatusOK, okXML("PutUserPolicy")).
		then(http.StatusOK, keysXML("AKIASTALE0123456789")).
		then(http.StatusOK, newKeyXML("AKIAFRESH0123456789", "fresh-secret")).
		then(http.StatusOK, keysXML("AKIASTALE0123456789", "AKIAFRESH0123456789")).
		then(http.StatusOK, okXML("DeleteAccessKey"))

	provisioner := newIamProvisioner(t, store)
	current := tenancy.NewStorageCredentials("AKIALOST0123456789", "lost")

	issued, err := provisioner.Ensure(context.Background(), "acme", "ulams-acme", &current)
	if err != nil {
		t.Fatalf("ensuring the identity: %v", err)
	}

	if issued.AccessKey != "AKIAFRESH0123456789" {
		t.Errorf("the access key is %q, want %q", issued.AccessKey, "AKIAFRESH0123456789")
	}

	var deleted []string
	for _, command := range store.Commands() {
		if command.name == "DeleteAccessKey" {
			deleted = append(deleted, command.args.Get("AccessKeyId"))
		}
	}

	if want := []string{"AKIASTALE0123456789"}; !slices.Equal(deleted, want) {
		t.Errorf("the deleted keys are %v, want %v", deleted, want)
	}
}

// TestSeaweedFsIdentityRotateAddsAKeyAndLeavesTheOldOnesWorking ports
// testRotateAddsAKeyAndLeavesTheOldOnesWorking: the rotation issues one key
// and deletes none.
func TestSeaweedFsIdentityRotateAddsAKeyAndLeavesTheOldOnesWorking(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusConflict, iamErrorBody("EntityAlreadyExists")).
		then(http.StatusOK, okXML("PutUserPolicy")).
		then(http.StatusOK, newKeyXML("AKIAROTATED0123456789", "rotated-secret"))

	provisioner := newIamProvisioner(t, store)
	issued, err := provisioner.Rotate(context.Background(), "acme", "ulams-acme")
	if err != nil {
		t.Fatalf("rotating the identity: %v", err)
	}

	if issued.AccessKey != "AKIAROTATED0123456789" {
		t.Errorf("the access key is %q, want %q", issued.AccessKey, "AKIAROTATED0123456789")
	}

	if slices.Contains(store.Names(), "DeleteAccessKey") {
		t.Errorf("the rotation deleted a key: %v", store.Names())
	}
}

// TestSeaweedFsIdentityPruneDeletesEveryKeyExceptTheOneInUse ports
// testPruneDeletesEveryKeyExceptTheOneInUse: the two old keys go, the current
// one stays.
func TestSeaweedFsIdentityPruneDeletesEveryKeyExceptTheOneInUse(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusOK, keysXML("AKIAOLDKEY0123456789ONE0123456789", "AKIACURRENT0123456789", "AKIAOLDKEY0123456789TWO0123456789")).
		then(http.StatusOK, okXML("DeleteAccessKey")).
		then(http.StatusOK, okXML("DeleteAccessKey"))

	provisioner := newIamProvisioner(t, store)
	err := provisioner.Prune(context.Background(), "acme", tenancy.NewStorageCredentials("AKIACURRENT0123456789", "s"))
	if err != nil {
		t.Fatalf("pruning the identity: %v", err)
	}

	var deleted []string
	for _, command := range store.Commands() {
		if command.name == "DeleteAccessKey" {
			deleted = append(deleted, command.args.Get("AccessKeyId"))
		}
	}

	want := []string{"AKIAOLDKEY0123456789ONE0123456789", "AKIAOLDKEY0123456789TWO0123456789"}
	if !slices.Equal(deleted, want) {
		t.Errorf("the deleted keys are %v, want %v", deleted, want)
	}
}

// TestSeaweedFsIdentityRevokeRemovesKeysPolicyAndIdentity ports
// testRevokeRemovesKeysPolicyAndIdentity: the keys, the policy and the user,
// in that order.
func TestSeaweedFsIdentityRevokeRemovesKeysPolicyAndIdentity(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusOK, keysXML("AKIAONE01234567890")).
		then(http.StatusOK, okXML("DeleteAccessKey")).
		then(http.StatusOK, okXML("DeleteUserPolicy")).
		then(http.StatusOK, okXML("DeleteUser"))

	provisioner := newIamProvisioner(t, store)
	if err := provisioner.Revoke(context.Background(), "acme"); err != nil {
		t.Fatalf("revoking the identity: %v", err)
	}

	want := []string{"ListAccessKeys", "DeleteAccessKey", "DeleteUserPolicy", "DeleteUser"}
	if got := store.Names(); !slices.Equal(got, want) {
		t.Errorf("the actions are %v, want %v", got, want)
	}
}

// TestSeaweedFsIdentityRevokeOfAMissingIdentityIsIgnored ports
// testRevokeOfAMissingIdentityIsIgnored: the NoSuchEntity of the listing ends
// the revoke without an error.
func TestSeaweedFsIdentityRevokeOfAMissingIdentityIsIgnored(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusNotFound, iamErrorBody("NoSuchEntity"))

	provisioner := newIamProvisioner(t, store)
	if err := provisioner.Revoke(context.Background(), "gone"); err != nil {
		t.Fatalf("revoking the missing identity: %v", err)
	}

	want := []string{"ListAccessKeys"}
	if got := store.Names(); !slices.Equal(got, want) {
		t.Errorf("the actions are %v, want %v", got, want)
	}
}

// TestSeaweedFsIdentityAnApiFailureNamesTheActionAndCodeButNeverTheResponseBody
// ports testAnApiFailureNamesTheActionAndCodeButNeverTheResponseBody: the
// error carries the action and the code, and neither the response body's
// secret nor the SDK error travels with it.
func TestSeaweedFsIdentityAnApiFailureNamesTheActionAndCodeButNeverTheResponseBody(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusOK, okXML("CreateUser")).
		then(http.StatusOK, okXML("PutUserPolicy")).
		then(http.StatusForbidden, iamErrorBody("AccessDenied"))

	provisioner := newIamProvisioner(t, store)
	_, err := provisioner.Ensure(context.Background(), "acme", "ulams-acme", nil)
	if err == nil {
		t.Fatal("the failure must surface")
	}

	want := "Object store IAM CreateAccessKey failed: AccessDenied (HTTP 403)."
	if err.Error() != want {
		t.Errorf("the error is %q, want %q", err.Error(), want)
	}

	if strings.Contains(err.Error(), "LEAKED-SECRET") {
		t.Errorf("the error reveals the response body: %q", err.Error())
	}

	// the SDK error carries the request and response; the PHP call() drops
	// it, and so does the Go port
	if errors.Unwrap(err) != nil {
		t.Error("the error wraps the SDK error, which carries the response body")
	}
}

// TestSeaweedFsIdentityCredentialsDoNotShowTheSecretWhenDumpedOrEncoded
// ports testCredentialsDoNotShowTheSecretWhenDumpedOrEncoded for the
// credentials the provisioner issues: every serialisation path shows the
// access key only.
func TestSeaweedFsIdentityCredentialsDoNotShowTheSecretWhenDumpedOrEncoded(t *testing.T) {
	store := newFakeIam(t)
	store.then(http.StatusOK, okXML("CreateUser")).
		then(http.StatusOK, okXML("PutUserPolicy")).
		then(http.StatusOK, newKeyXML("AKIAKEY", "very-secret-value")).
		then(http.StatusOK, keysXML("AKIAKEY"))

	provisioner := newIamProvisioner(t, store)
	issued, err := provisioner.Ensure(context.Background(), "acme", "ulams-acme", nil)
	if err != nil {
		t.Fatalf("ensuring the identity: %v", err)
	}

	for name, rendered := range map[string]string{
		"String": issued.String(),
		"%v":     fmt.Sprintf("%v", *issued),
		"%#v":    fmt.Sprintf("%#v", *issued),
	} {
		if strings.Contains(rendered, "very-secret-value") {
			t.Errorf("the %s rendering reveals the secret: %q", name, rendered)
		}
	}

	encoded, err := json.Marshal(*issued)
	if err != nil {
		t.Fatalf("encoding the credentials: %v", err)
	}
	if strings.Contains(string(encoded), "very-secret-value") {
		t.Errorf("the encoded credentials reveal the secret: %s", encoded)
	}

	if issued.Secret() != "very-secret-value" {
		t.Errorf("Secret() answers %q, want %q", issued.Secret(), "very-secret-value")
	}
}

// TestSeaweedFsUserNameIsDerivedFromTheSlug ports
// testTheUserNameIsDerivedFromTheSlug.
func TestSeaweedFsUserNameIsDerivedFromTheSlug(t *testing.T) {
	if got := tenancy.SeaweedFsUserName("acme"); got != "ulams-acme" {
		t.Errorf("the user name is %q, want %q", got, "ulams-acme")
	}
}