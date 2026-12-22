needs: 101105
gate: port/gates/go.sh tenancy
mode: yolo
commit: feat(tenancy): port the S3 bucket and SeaweedFS identity provisioners
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the object-store side of the tenancy infrastructure: the S3 bucket
provisioner and the SeaweedFS embedded-IAM storage identity provisioner.

## Already ported — do not recreate

- The contract interfaces (`BucketProvisioner`,
  `StorageIdentityProvisioner`): task 101103.
- `StorageCredentials` (the redacting value type): task 101101.
- The tenant disk and the S3 configuration of the platform: task 000040
  (deviation 14 describes `tenancy.Disk`).

## PHP to read (line counts verified with `wc -l`)

- `api/packages/tenancy/src/Services/S3BucketProvisioner.php` (83)
- `api/packages/tenancy/src/Services/SeaweedFsIdentityProvisioner.php` (185)
- `api/packages/tenancy/tests/Unit/S3BucketProvisionerTest.php` (121)
- `api/packages/tenancy/tests/Unit/SeaweedFsIdentityProvisionerTest.php` (195)

About 484 lines in total.

## The Go library

The framework signs S3 requests itself for file disks ("no AWS SDK to
install", framework docs `filesystem.md`), but bucket-level operations
(CreateBucket, HeadBucket, PutBucketPolicy, DeleteBucket, ListObjectsV2,
DeleteObjects) and the SeaweedFS embedded IAM (CreateUser, PutUserPolicy,
CreateAccessKey, ListAccessKeys, DeleteAccessKey, DeleteUser) are not
exposed. Go library candidate: `github.com/aws/aws-sdk-go-v2` with
`service/s3` and `service/iam` (Apache-2.0). Record it in
`port/DEPENDENCIES.md` with its licence and the PHP equivalent
(`aws/aws-sdk-php`). If you find the framework's internal signer reusable
instead, hand-roll the calls and record that decision instead.

## S3BucketProvisioner

- `api-go/tenancy/s3_provisioner.go` — implements `BucketProvisioner`:
  `fromConfig` (the `ulams_tenancy.s3` keys: endpoint `TENANCY_S3_ENDPOINT`/
  `AWS_ENDPOINT`, region, key, secret, path style
  `AWS_USE_PATH_STYLE_ENDPOINT` default true, public-read policy
  `TENANCY_S3_PUBLIC_READ_POLICY` default true), `Ensure` (createBucket when
  headBucket answers 404, put the public-read policy unless disabled),
  `Delete` (deleteMatchingObjects + deleteBucket, missing ignored) and the
  static `PublicReadPolicy(bucket)` (s3:GetObject for `*`).

## SeaweedFsIdentityProvisioner

- `api-go/tenancy/seaweedfs_identity.go` — implements
  `StorageIdentityProvisioner` against the SeaweedFS embedded IAM
  (`ulams_tenancy.storage_identity.driver` 'none'|'seaweedfs', endpoint
  `TENANCY_S3_IAM_ENDPOINT`): `USER_PREFIX = "ulams-"`, the 11 s3 actions
  (no bucket policy), `fromConfig`, `UserName(slug)`, `Policy(bucket)`.
  `Ensure` (create the user when missing, PutUserPolicy 'bucket', keep a
  known current key else issue a new one + prune), `Rotate` (issue an
  additional key), `Prune` (delete all keys except keep), `Revoke` (delete
  keys, policy, user; NoSuchEntity ignored). Errors are rethrown as runtime
  errors with the action + the AWS error code ONLY — never the response body,
  which holds the secret. The driver choice ('none' → the null
  provisioner) is wired by task 101119; here export the constructor.

## Go files to create or change

- `api-go/tenancy/s3_provisioner.go`, `seaweedfs_identity.go`
- `api-go/tenancy/s3_provisioner_test.go`,
  `seaweedfs_identity_test.go`
- `port/DEPENDENCIES.md` — the aws-sdk-go-v2 row (or the hand-rolled
  decision)

## Tests

Port `tests/Unit/S3BucketProvisionerTest.php` (6: create with policy, no
policy when the store has none, config turns the policy off, existing bucket
not recreated, delete ignores missing, delete empties + removes) and
`tests/Unit/SeaweedFsIdentityProvisionerTest.php` (11: ensure creates
identity/policy/key, policy grants the bucket only, keeps a known key,
re-issues an unknown key + prunes, rotate adds a key, prune deletes others,
revoke removes all, missing identity ignored, API failure message shape,
credentials redaction, user name derivation). The PHP tests use fake S3/IAM
clients; in Go, point the SDK clients at an `httptest` server that speaks
the minimal S3/IAM XML, or introduce an interface seam and fake it — record
the choice. The redaction test asserts the secret never appears in the error
message or any serialisation.

## Deviations to record (append to port/packages/tenancy/deviations.md)

- The Go library chosen for S3/IAM (aws-sdk-go-v2 or the hand-rolled signer).
- The test fake strategy for the object store.