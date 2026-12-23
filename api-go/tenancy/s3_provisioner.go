package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithy "github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// This file ports the object-store side of the tenancy infrastructure: the
// S3 bucket provisioner (api/packages/tenancy/src/Services/S3BucketProvisioner.php)
// and the policy document types both provisioners share. The SeaweedFS
// embedded-IAM identity provisioner lives in seaweedfs_identity.go.
//
// The PHP side talks to the store through aws/aws-sdk-php; the Go port uses
// github.com/aws/aws-sdk-go-v2 (service/s3, Apache-2.0), recorded in
// port/DEPENDENCIES.md. The framework signs S3 requests itself for file
// disks, but its signer lives in go.laravel.com/internal/aws and bucket-level
// operations are not exposed, so it is not reusable from app code.

// S3BucketProvisioner creates and deletes the tenant buckets on an
// S3-compatible object store, the Go counterpart of the PHP
// Ulams\Tenancy\Services\S3BucketProvisioner. Bucket creation and the
// public-read policy stay with the platform's admin key; the per-tenant
// identities (seaweedfs_identity.go) never touch the bucket itself.
type S3BucketProvisioner struct {
	client *s3.Client

	// publicReadPolicy is false for stores without bucket policies (Cloudflare
	// R2): the operator makes the bucket public (custom domain) instead, the
	// PHP constructor's second argument.
	publicReadPolicy bool
}

var _ BucketProvisioner = (*S3BucketProvisioner)(nil)

// NewS3BucketProvisioner returns the provisioner for the given client, the
// PHP S3BucketProvisioner constructor. publicReadPolicy attaches the
// anonymous read-only policy to every bucket the provisioner creates.
func NewS3BucketProvisioner(client *s3.Client, publicReadPolicy bool) *S3BucketProvisioner {
	return &S3BucketProvisioner{client: client, publicReadPolicy: publicReadPolicy}
}

// S3FromConfig returns the provisioner for the ulams_tenancy.s3
// configuration, the PHP S3BucketProvisioner::fromConfig. The Go port reads
// the environment directly (deviation 22) until task 101119 consolidates the
// config, with the PHP fallback chains of
// api/packages/tenancy/src/config.php: the endpoint is TENANCY_S3_ENDPOINT
// falling back to AWS_ENDPOINT, the region TENANCY_S3_REGION falling back to
// AWS_DEFAULT_REGION and then us-east-1, the key pair TENANCY_S3_KEY and
// TENANCY_S3_SECRET falling back to AWS_ACCESS_KEY_ID and
// AWS_SECRET_ACCESS_KEY, the path style AWS_USE_PATH_STYLE_ENDPOINT (on
// unless set false) and the public-read policy
// TENANCY_S3_PUBLIC_READ_POLICY (on unless set false).
func S3FromConfig(_ context.Context) *S3BucketProvisioner {
	region, ok := s3Env("TENANCY_S3_REGION", "AWS_DEFAULT_REGION")
	if !ok {
		region = "us-east-1"
	}

	key, _ := s3Env("TENANCY_S3_KEY", "AWS_ACCESS_KEY_ID")
	secret, _ := s3Env("TENANCY_S3_SECRET", "AWS_SECRET_ACCESS_KEY")

	options := s3.Options{
		Region:       region,
		Credentials:  s3Credentials(key, secret),
		UsePathStyle: parseBoolEnv("AWS_USE_PATH_STYLE_ENDPOINT", true),
	}

	// the PHP trims the quotes an env file may wrap the endpoint in
	if endpoint, _ := s3Env("TENANCY_S3_ENDPOINT", "AWS_ENDPOINT"); strings.Trim(endpoint, `"`) != "" {
		options.BaseEndpoint = aws.String(strings.Trim(endpoint, `"`))
	}

	return NewS3BucketProvisioner(s3.New(options), parseBoolEnv("TENANCY_S3_PUBLIC_READ_POLICY", true))
}

// Ensure creates the bucket when the store does not have it and applies the
// anonymous read-only policy, the PHP S3BucketProvisioner::ensure: headBucket
// first, createBucket only on a 404, then putBucketPolicy unless the store
// has no bucket policies.
func (p *S3BucketProvisioner) Ensure(ctx context.Context, bucket string) error {
	exists, err := p.exists(ctx, bucket)
	if err != nil {
		return err
	}

	if !exists {
		if _, err := p.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil {
			return err
		}
	}

	if p.publicReadPolicy {
		policy, err := json.Marshal(PublicReadPolicy(bucket))
		if err != nil {
			return err
		}

		if _, err := p.client.PutBucketPolicy(ctx, &s3.PutBucketPolicyInput{
			Bucket: aws.String(bucket),
			Policy: aws.String(string(policy)),
		}); err != nil {
			return err
		}
	}

	return nil
}

// Delete empties the bucket and deletes it, the PHP
// S3BucketProvisioner::delete: deleteMatchingObjects over every key, then
// deleteBucket. A missing bucket is ignored.
func (p *S3BucketProvisioner) Delete(ctx context.Context, bucket string) error {
	exists, err := p.exists(ctx, bucket)
	if err != nil || !exists {
		return err
	}

	if err := p.deleteMatchingObjects(ctx, bucket); err != nil {
		return err
	}

	_, err = p.client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(bucket)})

	return err
}

// deleteMatchingObjects deletes every object of the bucket, the PHP
// deleteMatchingObjects($bucket, '', '/.*/s'): list all keys page by page and
// delete them in batches of 1000, the multi-object delete limit.
func (p *S3BucketProvisioner) deleteMatchingObjects(ctx context.Context, bucket string) error {
	paginator := s3.NewListObjectsV2Paginator(p.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(bucket),
	})

	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return err
		}

		for start := 0; start < len(page.Contents); start += 1000 {
			end := min(start+1000, len(page.Contents))

			objects := make([]s3types.ObjectIdentifier, 0, end-start)
			for _, object := range page.Contents[start:end] {
				objects = append(objects, s3types.ObjectIdentifier{Key: object.Key})
			}

			if _, err := p.client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
				Bucket: aws.String(bucket),
				Delete: &s3types.Delete{Objects: objects},
			}); err != nil {
				return err
			}
		}
	}

	return nil
}

// exists reports whether the store has the bucket, the PHP
// S3BucketProvisioner::exists: headBucket, a 404 answers false and any other
// error is rethrown.
func (p *S3BucketProvisioner) exists(ctx context.Context, bucket string) (bool, error) {
	_, err := p.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
	if err == nil {
		return true, nil
	}

	if isNotFound(err) {
		return false, nil
	}

	return false, err
}

// PublicReadPolicy returns the anonymous read-only bucket policy document for
// the bucket, the PHP S3BucketProvisioner::publicReadPolicy: s3:GetObject for
// everyone on every object of the bucket.
func PublicReadPolicy(bucket string) PolicyDocument {
	return PolicyDocument{
		Version: "2012-10-17",
		Statement: []PolicyStatement{{
			Effect:    "Allow",
			Principal: &PolicyPrincipal{AWS: []string{"*"}},
			Action:    []string{"s3:GetObject"},
			Resource:  []string{"arn:aws:s3:::" + bucket + "/*"},
		}},
	}
}

// PolicyDocument is an S3 bucket policy or an IAM policy document, the PHP
// array the provisioners json_encode: a version and a list of statements.
type PolicyDocument struct {
	Version   string            `json:"Version"`
	Statement []PolicyStatement `json:"Statement"`
}

// PolicyStatement is one statement of a policy document.
type PolicyStatement struct {
	Effect    string           `json:"Effect"`
	Principal *PolicyPrincipal `json:"Principal,omitempty"`
	Action    []string         `json:"Action"`
	Resource  []string         `json:"Resource"`
}

// PolicyPrincipal is the Principal clause: the AWS accounts and services the
// statement applies to.
type PolicyPrincipal struct {
	AWS []string `json:"AWS"`
}

// isNotFound reports whether err is the store answering 404 for a missing
// bucket, the PHP $exception->getStatusCode() === 404 check. The SDK wraps
// every HTTP error in a response error carrying the status; the error codes
// are the fallback for a store that answers 404 without one.
func isNotFound(err error) bool {
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) {
		return respErr.HTTPStatusCode() == 404
	}

	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode() == "NotFound" || apiErr.ErrorCode() == "NoSuchBucket"
	}

	return false
}

// s3Env reads the first of the environment names that is set, the PHP
// env('A', env('B')) chain of api/packages/tenancy/src/config.php: an empty
// value counts as set, the way Laravel's env() returns "". The bool reports
// whether any of the names is set, so the caller can apply its own default.
func s3Env(names ...string) (string, bool) {
	for _, name := range names {
		if value, ok := lookupEnv(name); ok {
			return value, true
		}
	}

	return "", false
}

// parseBoolEnv reads an environment variable the way PHP's
// filter_var(env(...), FILTER_VALIDATE_BOOLEAN) does: "1", "true", "on" and
// "yes" in any case are true, every other value is false, and an unset
// variable answers the fallback.
func parseBoolEnv(name string, fallback bool) bool {
	raw, ok := lookupEnv(name)
	if !ok {
		return fallback
	}

	switch strings.ToLower(raw) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

// s3Credentials returns the credential provider for the configured key pair,
// the PHP `'credentials' => ['key' => ..., 'secret' => ...]` block: the
// provisioners sign with the configured key and secret even when both are
// empty. The Go SDK's static provider rejects an empty pair, so an empty pair
// gets a provider that answers it as configured.
func s3Credentials(key, secret string) aws.CredentialsProvider {
	if key != "" || secret != "" {
		return credentials.NewStaticCredentialsProvider(key, secret, "")
	}

	return credentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: key, SecretAccessKey: secret}, nil
	})
}

// credentialsProviderFunc adapts a function to aws.CredentialsProvider.
type credentialsProviderFunc func(context.Context) (aws.Credentials, error)

// Retrieve answers the credentials the function returns.
func (f credentialsProviderFunc) Retrieve(ctx context.Context) (aws.Credentials, error) {
	return f(ctx)
}