needs: 101209
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the theme logo endpoints
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the theme logo endpoints: the logo upload (store) and the logo delete
(destroy). Two routes, one controller (`Admin\ThemeLogoController`). The
service comes from task 101202; the SVG sanitiser from 101205. This is a file
upload — the tenant's disk is `tenancy.Disk(ctx)`.

## Routes (2, behind `auth:api`)

| Method | Path | Controller@method | Middleware | Permission |
|---|---|---|---|---|
| POST | `api/admin/theme/logo` | `Admin\ThemeLogoController@store` | `auth:api`, `throttle:20,1,theme-logo` | policy `update` (`ThemeLogoRequest::authorize`, `Gate::allows`) |
| DELETE | `api/admin/theme/logo` | `Admin\ThemeLogoController@destroy` | `auth:api` | `Gate::authorize('update', Setting::class)` in the controller |

The `throttle:20,1,theme-logo` limiter definition is app-level (not in this
package). Register the POST route with the framework's throttle/rate-limit
middleware if available (20 requests per 1 minute, named "theme-logo");
otherwise record a deviation.

## JSON shapes

- `POST api/admin/theme/logo` — the updated `theme` group setting (the logo
  setting, via `SettingsService::put`), with the stored file's URL.
- `DELETE api/admin/theme/logo` — the delete envelope (no data key); the old
  logo file is removed from the tenant disk.

The upload validates the file: PNG or SVG detection from content (not just
the MIME type), SVG sanitised with `SvgSanitizer` (101205), size and pixel
limits. Replacing an existing logo removes the old file. The logo is stored
in the `theme` group (key `logo`) via `SettingsService::put`.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/src/Http/Controllers/Admin/ThemeLogoController.php` (106)
- `api/packages/settings/src/Http/Requests/Admin/ThemeLogoRequest.php` (128)
- `api/packages/settings/tests/API/ThemeLogoTest.php` (235)
- `api/packages/settings/tests/API/ThemeLogoTenantIsolationTest.php` (63)

About 532 lines in total.

## Go files to create

- `api-go/settings/handlers_theme_logo.go` — the theme logo handlers:
  `Store` (upload, detect PNG/SVG from content, sanitise SVG, store to the
  tenant disk, `SettingsService::put` the theme.logo setting, remove the old
  file on replacement) and `Destroy` (remove the file, delete the setting).
  The input struct `ThemeLogo` carries the `*web.Upload` field and the
  validation rules (file, image, mimes, max size).
- `api-go/settings/routes.go` — add the two theme logo routes behind
  `passport.Auth`; the POST route also carries the throttle middleware.
- `api-go/settings/handlers_theme_logo_test.go` — port ThemeLogoTest (PNG/SVG
  detection from content, sanitised SVG storage, size/pixel limits,
  replacement removes the old file, delete, permissions, anonymous) and
  ThemeLogoTenantIsolationTest (another tenant's token rejected on the
  logo/theme endpoints). Use `tenancy.Disk(ctx)` for the tenant disk; the
  test asserts the stored file and the setting. Copy the §2.7 helpers and
  §2.9 pattern.

## Deviations to record

- The `throttle:20,1,theme-logo` limiter is app-level; whether the Go
  framework's throttle middleware is available and how the limiter is
  registered (or a deviation if not).
- The PNG/SVG detection from content (PHP `finfo` and `getimagesize`) becomes
  a Go content sniff (read the magic bytes); note any difference.
- The SVG sanitisation uses the `SvgSanitizer` from 101205; the unsafe-SVG
  error is rendered as the PHP `UnsafeSvg` message.
- The logo file is stored on the tenant disk (`tenancy.Disk(ctx)`), not the
  default disk; the URL comes from the tenant disk's URL.