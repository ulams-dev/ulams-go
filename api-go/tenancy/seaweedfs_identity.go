package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	smithy "github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// This file ports the SeaweedFS embedded-IAM storage identity provisioner
// (api/packages/tenancy/src/Services/SeaweedFsIdentityProvisioner.php):
// per-tenant identities through the store's embedded IAM API (CreateUser,
// PutUserPolicy, CreateAccessKey on the S3 port, signed with the admin key;
// the store runs with -s3.iam.readOnly=false).
//
// The identity is named ulams-<slug> and its policy allows object and
// multipart operations on the tenant's bucket only, so its keys read, write
// and list that bucket and get 403 on every other one. Bucket creation and
// policy changes stay with the admin key (S3BucketProvisioner).
//
// Failures are reported with the action and the AWS error code only: the SDK
// error carries the request and response, and a CreateAccessKey response
// holds a secret. The driver choice ('none' selects the null provisioner) is
// wired by task 101119; the constructors are exported for it.

// SeaweedFsIdentityProvisioner gives every tenant its own object-store
// identity, the Go counterpart of the PHP
// Ulams\Tenancy\Services\SeaweedFsIdentityProvisioner.
type SeaweedFsIdentityProvisioner struct {
	iam *iam.Client
}

var _ StorageIdentityProvisioner = (*SeaweedFsIdentityProvisioner)(nil)

// UserPrefix is the prefix of every tenant identity's user name, the PHP
// SeaweedFsIdentityProvisioner::USER_PREFIX.
const UserPrefix = "ulams-"

// seaweedFsActions lists what the application does to a tenant bucket (ADR
// 0041), the PHP SeaweedFsIdentityProvisioner::ACTIONS. No bucket policy, no
// bucket creation or deletion. SeaweedFS rejects
// s3:ListBucketMultipartUploads and s3:ListMultipartUploadParts as invalid
// actions; multipart uploads work without them (checked by the S3
// compatibility suite).
var seaweedFsActions = []string{
	"s3:GetObject", "s3:PutObject", "s3:DeleteObject",
	"s3:GetObjectAcl", "s3:PutObjectAcl",
	"s3:GetObjectTagging", "s3:PutObjectTagging", "s3:DeleteObjectTagging",
	"s3:ListBucket", "s3:GetBucketLocation",
	"s3:AbortMultipartUpload",
}

// NewSeaweedFsIdentityProvisioner returns the provisioner for the given IAM
// client, the PHP SeaweedFsIdentityProvisioner constructor. The client signs
// with the store's admin key.
func NewSeaweedFsIdentityProvisioner(iamClient *iam.Client) *SeaweedFsIdentityProvisioner {
	return &SeaweedFsIdentityProvisioner{iam: iamClient}
}

// SeaweedFsIdentityFromConfig returns the provisioner for the
// ulams_tenancy.storage_identity configuration, the PHP
// SeaweedFsIdentityProvisioner::fromConfig, which the service provider feeds
// with the ulams_tenancy.s3 keys plus the storage identity endpoint. The Go
// port reads the environment directly (deviation 22) until task 101119
// consolidates the config: the endpoint is TENANCY_S3_IAM_ENDPOINT, falling
// back to the object store's endpoint (TENANCY_S3_ENDPOINT, then
// AWS_ENDPOINT), and the region, key and secret are the ulams_tenancy.s3
// ones.
func SeaweedFsIdentityFromConfig(_ context.Context) *SeaweedFsIdentityProvisioner {
	endpoint, ok := s3Env("TENANCY_S3_IAM_ENDPOINT")
	if !ok || strings.Trim(endpoint, `"`) == "" {
		// the PHP array_filter drops an empty endpoint and the merge keeps
		// the s3 endpoint
		endpoint, _ = s3Env("TENANCY_S3_ENDPOINT", "AWS_ENDPOINT")
	}

	region, ok := s3Env("TENANCY_S3_REGION", "AWS_DEFAULT_REGION")
	if !ok {
		region = "us-east-1"
	}

	key, _ := s3Env("TENANCY_S3_KEY", "AWS_ACCESS_KEY_ID")
	secret, _ := s3Env("TENANCY_S3_SECRET", "AWS_SECRET_ACCESS_KEY")

	options := iam.Options{
		Region:      region,
		Credentials: s3Credentials(key, secret),
	}

	// the PHP trims the quotes an env file may wrap the endpoint in
	if endpoint = strings.Trim(endpoint, `"`); endpoint != "" {
		options.BaseEndpoint = aws.String(endpoint)
	}

	return NewSeaweedFsIdentityProvisioner(iam.New(options))
}

// SeaweedFsUserName returns the IAM user name of the tenant slug, the PHP
// SeaweedFsIdentityProvisioner::userName: the prefix plus the slug.
func SeaweedFsUserName(slug string) string {
	return UserPrefix + slug
}

// SeaweedFsPolicy returns the policy document of the tenant's identity, the
// PHP SeaweedFsIdentityProvisioner::policy: the eleven s3 actions on the
// tenant's bucket and its objects only.
func SeaweedFsPolicy(bucket string) PolicyDocument {
	return PolicyDocument{
		Version: "2012-10-17",
		Statement: []PolicyStatement{{
			Effect:   "Allow",
			Action:   slices.Clone(seaweedFsActions),
			Resource: []string{"arn:aws:s3:::" + bucket, "arn:aws:s3:::" + bucket + "/*"},
		}},
	}
}

// Ensure makes sure the tenant has an identity limited to its bucket and
// returns the key to use, the PHP SeaweedFsIdentityProvisioner::ensure: it
// creates the user when missing, (re)applies the bucket policy, keeps current
// when the store still knows it, so running a step twice never changes a
// working key, and otherwise issues a new key and prunes the rest — the
// secret of any key already there is unknown to us, only the new one is kept.
func (p *SeaweedFsIdentityProvisioner) Ensure(ctx context.Context, slug, bucket string, current *StorageCredentials) (*StorageCredentials, error) {
	user, err := p.prepareUser(ctx, slug, bucket)
	if err != nil {
		return nil, err
	}

	if current != nil {
		ids, err := p.accessKeyIds(ctx, user)
		if err != nil {
			return nil, err
		}

		if slices.Contains(ids, current.AccessKey) {
			return current, nil
		}
	}

	issued, err := p.issueKey(ctx, user)
	if err != nil {
		return nil, err
	}

	// the secret of any key already there is unknown to us: only the new one
	// is kept
	if err := p.Prune(ctx, slug, *issued); err != nil {
		return nil, err
	}

	return issued, nil
}

// Rotate issues an additional key for the tenant's identity, the PHP
// SeaweedFsIdentityProvisioner::rotate: the old keys keep working until
// Prune, so the new one can be stored and rolled out first.
func (p *SeaweedFsIdentityProvisioner) Rotate(ctx context.Context, slug, bucket string) (*StorageCredentials, error) {
	user, err := p.prepareUser(ctx, slug, bucket)
	if err != nil {
		return nil, err
	}

	return p.issueKey(ctx, user)
}

// Prune deletes every key of the tenant's identity except keep, the PHP
// SeaweedFsIdentityProvisioner::prune.
func (p *SeaweedFsIdentityProvisioner) Prune(ctx context.Context, slug string, keep StorageCredentials) error {
	user := SeaweedFsUserName(slug)

	ids, err := p.accessKeyIds(ctx, user)
	if err != nil {
		return err
	}

	for _, id := range ids {
		if id == keep.AccessKey {
			continue
		}

		if _, err := iamCall(ctx, "DeleteAccessKey", func(ctx context.Context) (*iam.DeleteAccessKeyOutput, error) {
			return p.iam.DeleteAccessKey(ctx, &iam.DeleteAccessKeyInput{
				UserName:    aws.String(user),
				AccessKeyId: aws.String(id),
			})
		}); err != nil {
			return err
		}
	}

	return nil
}

// Revoke deletes the tenant's identity and all its keys, the PHP
// SeaweedFsIdentityProvisioner::revoke: the keys, then the bucket policy,
// then the user. A missing identity is ignored (the store answers
// NoSuchEntity).
func (p *SeaweedFsIdentityProvisioner) Revoke(ctx context.Context, slug string) error {
	err := p.revokeAll(ctx, SeaweedFsUserName(slug))
	if err != nil && !strings.Contains(err.Error(), "NoSuchEntity") {
		return err
	}

	return nil
}

// revokeAll deletes the keys, the bucket policy and the user, the body of the
// PHP SeaweedFsIdentityProvisioner::revoke.
func (p *SeaweedFsIdentityProvisioner) revokeAll(ctx context.Context, user string) error {
	ids, err := p.accessKeyIds(ctx, user)
	if err != nil {
		return err
	}

	for _, id := range ids {
		if _, err := iamCall(ctx, "DeleteAccessKey", func(ctx context.Context) (*iam.DeleteAccessKeyOutput, error) {
			return p.iam.DeleteAccessKey(ctx, &iam.DeleteAccessKeyInput{
				UserName:    aws.String(user),
				AccessKeyId: aws.String(id),
			})
		}); err != nil {
			return err
		}
	}

	if _, err := iamCall(ctx, "DeleteUserPolicy", func(ctx context.Context) (*iam.DeleteUserPolicyOutput, error) {
		return p.iam.DeleteUserPolicy(ctx, &iam.DeleteUserPolicyInput{
			UserName:   aws.String(user),
			PolicyName: aws.String("bucket"),
		})
	}); err != nil {
		return err
	}

	_, err = iamCall(ctx, "DeleteUser", func(ctx context.Context) (*iam.DeleteUserOutput, error) {
		return p.iam.DeleteUser(ctx, &iam.DeleteUserInput{UserName: aws.String(user)})
	})

	return err
}

// prepareUser creates the identity when missing and (re)applies its bucket
// policy; it returns the IAM user name, the PHP
// SeaweedFsIdentityProvisioner::prepareUser.
func (p *SeaweedFsIdentityProvisioner) prepareUser(ctx context.Context, slug, bucket string) (string, error) {
	user := SeaweedFsUserName(slug)

	if err := p.createUserIfMissing(ctx, user); err != nil {
		return "", err
	}

	policy, err := json.Marshal(SeaweedFsPolicy(bucket))
	if err != nil {
		return "", err
	}

	if _, err := iamCall(ctx, "PutUserPolicy", func(ctx context.Context) (*iam.PutUserPolicyOutput, error) {
		return p.iam.PutUserPolicy(ctx, &iam.PutUserPolicyInput{
			UserName:       aws.String(user),
			PolicyName:     aws.String("bucket"),
			PolicyDocument: aws.String(string(policy)),
		})
	}); err != nil {
		return "", err
	}

	return user, nil
}

// createUserIfMissing creates the IAM user, ignoring the EntityAlreadyExists
// the store answers for an existing one, the PHP
// SeaweedFsIdentityProvisioner::createUserIfMissing.
func (p *SeaweedFsIdentityProvisioner) createUserIfMissing(ctx context.Context, user string) error {
	_, err := iamCall(ctx, "CreateUser", func(ctx context.Context) (*iam.CreateUserOutput, error) {
		return p.iam.CreateUser(ctx, &iam.CreateUserInput{UserName: aws.String(user)})
	})
	if err != nil && !strings.Contains(err.Error(), "EntityAlreadyExists") {
		return err
	}

	return nil
}

// issueKey creates a new access key for the user and returns the pair, the
// PHP SeaweedFsIdentityProvisioner::issueKey.
func (p *SeaweedFsIdentityProvisioner) issueKey(ctx context.Context, user string) (*StorageCredentials, error) {
	result, err := iamCall(ctx, "CreateAccessKey", func(ctx context.Context) (*iam.CreateAccessKeyOutput, error) {
		return p.iam.CreateAccessKey(ctx, &iam.CreateAccessKeyInput{UserName: aws.String(user)})
	})
	if err != nil {
		return nil, err
	}

	key := result.AccessKey
	if key == nil || aws.ToString(key.AccessKeyId) == "" || aws.ToString(key.SecretAccessKey) == "" {
		return nil, errors.New("Object store IAM: CreateAccessKey returned no key.")
	}

	credentials := NewStorageCredentials(aws.ToString(key.AccessKeyId), aws.ToString(key.SecretAccessKey))

	return &credentials, nil
}

// accessKeyIds lists the access key ids of the user, the PHP
// SeaweedFsIdentityProvisioner::accessKeyIds.
func (p *SeaweedFsIdentityProvisioner) accessKeyIds(ctx context.Context, user string) ([]string, error) {
	result, err := iamCall(ctx, "ListAccessKeys", func(ctx context.Context) (*iam.ListAccessKeysOutput, error) {
		return p.iam.ListAccessKeys(ctx, &iam.ListAccessKeysInput{UserName: aws.String(user)})
	})
	if err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(result.AccessKeyMetadata))
	for _, key := range result.AccessKeyMetadata {
		ids = append(ids, aws.ToString(key.AccessKeyId))
	}

	return ids, nil
}

// iamCall runs one IAM call and rethrows its failure with the action and the
// AWS error code only — never the response body, which holds the secret of a
// CreateAccessKey, the PHP SeaweedFsIdentityProvisioner::call. The SDK error
// is dropped rather than wrapped: the PHP call() throws a fresh RuntimeException
// without the previous exception, and the SDK error carries the request and
// response. A transport failure (a refused connection, a timeout) carries no
// service error and propagates as it is, the PHP AwsException catch.
func iamCall[T any](ctx context.Context, action string, call func(context.Context) (T, error)) (T, error) {
	out, err := call(ctx)
	if err == nil {
		return out, nil
	}

	var zero T
	if !isServiceError(err) {
		return zero, err
	}

	code := "no error code"
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		code = apiErr.ErrorCode()
	}

	status := 0
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) {
		status = respErr.HTTPStatusCode()
	}

	return zero, fmt.Errorf("Object store IAM %s failed: %s (HTTP %d).", action, code, status)
}

// isServiceError reports whether err came from the service: the SDK wraps
// every protocol error in an APIError or an HTTP response error.
func isServiceError(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return true
	}

	var respErr *smithyhttp.ResponseError

	return errors.As(err, &respErr)
}