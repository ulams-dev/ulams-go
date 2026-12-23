needs: 101204
gate: port/gates/go.sh settings
mode: yolo
commit: feat(settings): port the SVG sanitiser
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the SVG sanitiser: `SvgSanitizer` (an allow-list sanitiser) and
`UnsafeSvg` (the error it throws). This is file/media processing — its own
task per the size rules. It is pure (no database, no HTTP) and has no
dependency on the other settings tasks, but it follows in the chain so a
parked task stops the ones built on it.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/settings/src/Support/SvgSanitizer.php` (196)
- `api/packages/settings/src/Support/UnsafeSvg.php` (10)
- `api/packages/settings/tests/Unit/SvgSanitizerTest.php` (104)

About 310 lines in total.

## What the sanitiser does

`SvgSanitizer::sanitize(string): string` parses an SVG with PHP's DOM/libxml
and applies an allow-list of elements and attributes; it throws `UnsafeSvg`
(a RuntimeException carrying the reason) when the SVG contains something
outside the allow-list or exceeds the complexity limits.
`SvgSanitizer::size(string): ?array` reads the SVG's intrinsic dimensions.
The theme-logo endpoint (101210) sanitises uploaded SVGs with it.

## Go port

The framework has no SVG library in the standard toolchain. Use Go's
`encoding/xml` (standard library) to parse and walk the SVG tree, applying
the same allow-list of elements and attributes and the same complexity limits
the PHP code enforces. Do not add a third-party SVG dependency unless the
allow-list logic is too complex to port by hand; if you do, record it in
`port/DEPENDENCIES.md` with its licence. `UnsafeSvg` becomes a Go error type
carrying the reason.

## Go files to create

- `api-go/settings/svg_sanitizer.go` — the `Sanitize(svg string) (string,
  error)` and `Size(svg string) ([2]int, error)` functions (or methods), and
  the `UnsafeSvgError` type carrying the reason.
- `api-go/settings/svg_sanitizer_test.go` — port SvgSanitizerTest's four
  tests: the allow-list pass cases, the refuse cases (unsafe element, unsafe
  attribute, script tag, etc.) and the complexity limits. Table-driven; no
  running server, no database.

## Deviations to record

- The PHP DOM/libxml sanitiser becomes a Go `encoding/xml` walk; note any
  behavioural difference (e.g. how XML entities, CDATA or comments are
  handled).
- Whether a third-party Go SVG library was used (record in
  `port/DEPENDENCIES.md` with its licence) or the allow-list was ported by
  hand.