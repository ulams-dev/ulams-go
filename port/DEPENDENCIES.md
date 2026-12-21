# Third-party dependencies

Third-party Go modules the port adds on top of the `go.laravel.com` framework
and its own dependency tree, with their licences and why they are needed. One
entry per module; the task that introduces a dependency records it here. The
PHP side's equivalents are noted where they help the comparison.

| Module | Version | Licence | Used by | Why |
| --- | --- | --- | --- | --- |
| `github.com/golang-jwt/jwt/v5` | v5.4.0 | MIT | `api-go/passport` | Verifies the RS256 JWTs Laravel Passport issues (tasks 000060-auth-guardb and 000060-auth-guardc). The PHP side verifies the same tokens through `laravel/passport` v13.9.0, which uses `firebase/php-jwt`. |