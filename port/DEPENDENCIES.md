# Third-party dependencies

Third-party Go modules the port adds on top of the `go.laravel.com` framework
and its own dependency tree, with their licences and why they are needed. One
entry per module; the task that introduces a dependency records it here. The
PHP side's equivalents are noted where they help the comparison.

| Module | Version | Licence | Used by | Why |
| --- | --- | --- | --- | --- |
| `github.com/golang-jwt/jwt/v5` | v5.4.0 | MIT | `api-go/passport` | Verifies the RS256 JWTs Laravel Passport issues (tasks 000060-auth-guardb and 000060-auth-guardc). The PHP side verifies the same tokens through `laravel/passport` v13.9.0, which uses `firebase/php-jwt`. |
| `github.com/aws/aws-sdk-go-v2` with `service/s3`, `service/iam`, `credentials` and `github.com/aws/smithy-go` | v1.51.2, v1.119.3, v1.72.3, v1.22.3, v1.32.0 | Apache-2.0 | `api-go/tenancy` | Talks to the S3-compatible object store (task 101106-tenancy-infra-s3): bucket provisioning (HeadBucket, CreateBucket, PutBucketPolicy, DeleteBucket, ListObjectsV2, DeleteObjects) and the SeaweedFS embedded IAM (CreateUser, PutUserPolicy, CreateAccessKey, ListAccessKeys, DeleteAccessKey, DeleteUserPolicy, DeleteUser). The PHP side makes the same calls through `aws/aws-sdk-php`. The framework signs S3 requests itself for file disks, but its signer is internal to `go.laravel.com` (`internal/aws`) and exposes no bucket-level operations, so it is not reusable from app code. |