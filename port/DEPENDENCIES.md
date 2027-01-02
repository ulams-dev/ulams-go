# Third-party dependencies

Third-party Go modules the port adds on top of the `go.laravel.com` framework
and its own dependency tree, with their licences and why they are needed. One
entry per module; the task that introduces a dependency records it here. The
PHP side's equivalents are noted where they help the comparison.

| Module | Version | Licence | Used by | Why |
| --- | --- | --- | --- | --- |
| `github.com/golang-jwt/jwt/v5` | v5.4.0 | MIT | `api-go/passport`, `api-go/identity` | Verifies the RS256 JWTs Laravel Passport issues (tasks 000060-auth-guardb and 000060-auth-guardc) and the OIDC ID tokens the identity package's `OidcClient` validates (task 101403-identity-oidc-client; the PHP side uses `firebase/php-jwt` ^7.0 for both). |
| `github.com/aws/aws-sdk-go-v2` with `service/s3`, `service/iam`, `credentials` and `github.com/aws/smithy-go` | v1.51.2, v1.119.3, v1.72.3, v1.22.3, v1.32.0 | Apache-2.0 | `api-go/tenancy` | Talks to the S3-compatible object store (task 101106-tenancy-infra-s3): bucket provisioning (HeadBucket, CreateBucket, PutBucketPolicy, DeleteBucket, ListObjectsV2, DeleteObjects) and the SeaweedFS embedded IAM (CreateUser, PutUserPolicy, CreateAccessKey, ListAccessKeys, DeleteAccessKey, DeleteUserPolicy, DeleteUser). The PHP side makes the same calls through `aws/aws-sdk-php`. The framework signs S3 requests itself for file disks, but its signer is internal to `go.laravel.com` (`internal/aws`) and exposes no bucket-level operations, so it is not reusable from app code. |
| `github.com/xuri/excelize/v2` | v2.11.1 | MIT | `api-go/auth` | Writes the users export workbook (task 101311-auth-listeners-commands): `UsersExport.Xlsx` renders the headings and rows into an xlsx buffer. The PHP side writes the same export through `maatwebsite/excel` (which wraps `phpoffice/phpspreadsheet`); excelize is the Go counterpart and the framework carries no spreadsheet writer of its own. |
| `github.com/crewjam/saml` | v0.6.5 | BSD-3-Clause | `api-go/identity` | The SAML 2.0 service provider (task 101404-identity-saml-core): `ServiceProvider` builds the AuthnRequest and validates the IdP response (XML-DSig signature verification, XML decryption, replay and freshness checks), `samlsp.ParseMetadataByEntityID` parses the IdP metadata, and the typed sentinel errors (`ErrInvalidSignature`, `ErrExpired`, …) map to the package's fixed `SamlException` reasons. The PHP side does the same through `onelogin/php-saml` ^4.3 (LGPL-2.1), which bundles `robrichards/xmlseclibs`; crewjam/saml is the maintained Go counterpart and the framework carries no SAML code of its own. Its transitive dependencies `github.com/beevik/etree` v1.8.1 (BSD-3-Clause, XML tree) and `github.com/russellhaering/goxmldsig` v1.6.1 (Apache-2.0, XML-DSig) come in through it. |
| `github.com/gabriel-vasile/mimetype` | v1.4.16 | MIT | `api-go/uploads` | The content-sniffing detector the upload guard uses (task 101802): `mimetype.DetectFile` answers the MIME type sniffed from a file's bytes, the Go counterpart of the PHP `finfo(FILEINFO_MIME_TYPE)` in `UploadGuard::check` (`api/packages/uploads/src/UploadGuard.php`). The module is already in the dependency tree through `go.laravel.com` itself (the framework's `web.Upload.ContentType` uses it), so promoting it to a direct import adds no new module; see `port/packages/uploads/deviations.md` for the libmagic comparison. |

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

- **laravel/socialite** (MIT, `api/composer.json` `^5.31`) — the outbound
  OAuth2 HTTP the PHP social login makes
  (`Socialite::driver($provider)->stateless()->user()`). The Go port
  re-implements the two providers the ULAMS social login offers (google,
  facebook) in `api-go/auth/socialite_client.go` (task
  101315-auth-socialite-client) on the framework's HTTP client
  (`go.laravel.com/httpclient`, already in the dependency tree through
  `go.laravel.com` itself) and the standard library: the authorization-code
  exchange is one form POST and the provider user fetch one GET, so the
  candidate module `golang.org/x/oauth2` (BSD-3-Clause) would add a
  dependency and its own `http.Client` plumbing — which the framework's
  httpclienttest fake cannot intercept — for no gain. There is no Go
  dependency. The provider endpoints, scopes and request shapes are the
  Socialite v5 defaults; see `port/packages/auth/deviations.md`.

- **league/flysystem + league/flysystem-aws-s3-v3** (MIT, `api/composer.json`)
  — the PHP files package stores and reads uploads through Flysystem:
  `FileHelper::getFilePath` calls `storePubliclyAs` and `Storage::exists`
  (`api/packages/files/src/Helpers/FileHelper.php`), and the S3 disk comes
  from `flysystem-aws-s3-v3`. The Go port adds no module for it: the
  framework's storage (`tenancy.Disk`, `storage.From`, `storage.Disk.Put` /
  `Exists` / `StoreAs`) and the tenancy package's S3 support (task 101106)
  are the counterparts. There is no Go dependency; see
  `port/packages/files/deviations.md`.