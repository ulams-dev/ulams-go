# Third-party dependencies

Third-party Go modules the port adds on top of the `go.laravel.com` framework
and its own dependency tree, with their licences and why they are needed. One
entry per module; the task that introduces a dependency records it here. The
PHP side's equivalents are noted where they help the comparison.

| Module | Version | Licence | Used by | Why |
| --- | --- | --- | --- | --- |
| `github.com/golang-jwt/jwt/v5` | v5.4.0 | MIT | `api-go/passport` | Verifies the RS256 JWTs Laravel Passport issues (tasks 000060-auth-guardb and 000060-auth-guardc). The PHP side verifies the same tokens through `laravel/passport` v13.9.0, which uses `firebase/php-jwt`. |
| `github.com/aws/aws-sdk-go-v2` with `service/s3`, `service/iam`, `credentials` and `github.com/aws/smithy-go` | v1.51.2, v1.119.3, v1.72.3, v1.22.3, v1.32.0 | Apache-2.0 | `api-go/tenancy` | Talks to the S3-compatible object store (task 101106-tenancy-infra-s3): bucket provisioning (HeadBucket, CreateBucket, PutBucketPolicy, DeleteBucket, ListObjectsV2, DeleteObjects) and the SeaweedFS embedded IAM (CreateUser, PutUserPolicy, CreateAccessKey, ListAccessKeys, DeleteAccessKey, DeleteUserPolicy, DeleteUser). The PHP side makes the same calls through `aws/aws-sdk-php`. The framework signs S3 requests itself for file disks, but its signer is internal to `go.laravel.com` (`internal/aws`) and exposes no bucket-level operations, so it is not reusable from app code. |
| `github.com/xuri/excelize/v2` | v2.11.1 | MIT | `api-go/auth` | Writes the users export workbook (task 101311-auth-listeners-commands): `UsersExport.Xlsx` renders the headings and rows into an xlsx buffer. The PHP side writes the same export through `maatwebsite/excel` (which wraps `phpoffice/phpspreadsheet`); excelize is the Go counterpart and the framework carries no spreadsheet writer of its own. |

## Vendored third-party logic ported in-house

Logic the PHP side vendors or bundles that the port re-implements with the
standard library, so it adds no Go module.

- **daftspunk/laravel-config-writer** (MIT, vendored at
  `api/packages/settings/src/ConfigRewriter/FileRewriter.php`) — the regex
  rewriting that replaces a value inside a published PHP config file while
  leaving comments intact. Ported in-house to `api-go/settings/config_rewriter.go`
  with the standard library's `regexp` (task 101204); there is no Go dependency.
  The original library is MIT-licensed.

- **fakerphp/faker** (MIT, `api/composer.json`) — the random-value generators
  the PHP `MaskUserData` listener fills its columns with. The Go port
  hand-rolls the per-column generators with the standard library
  (`math/rand/v2`, `crypto/rand`-seeded word lists) in
  `api-go/auth/listeners.go` (task 101311-auth-listeners-commands); the
  candidate Go module `github.com/bxcodec/faker/v3` (MIT, deprecated upstream)
  was fetched and then dropped by `go mod tidy`, so there is no Go dependency.
  The generated values are random and carry a random suffix standing in for the
  PHP `faker->unique()` uniqueness.