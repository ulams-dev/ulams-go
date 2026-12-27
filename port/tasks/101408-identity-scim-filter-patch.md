needs: 101407
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SCIM filter parser, filter compiler and PATCH applier
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SCIM filter parser, the filter compiler and the
RFC 7644 PATCH applier. These are pure algorithms with no routes.

## PHP to read (line counts verified with `wc -l`)

- src/Services/Scim/FilterParser.php (231), FilterCompiler.php (260),
  PatchApplier.php (439)

About 930 lines. The SCIM error type and mappers are task 101407.

## What to build

- api-go/identity/scim_filter_parser.go: `parse(filter)` — RFC 7644 filter
  parser; caps length (1000) and depth (16); operators eq/ne/co/sw/ew/gt/ge/
  lt/le; always throws ScimError.invalidFilter on bad input.
- api-go/identity/scim_filter_compiler.go: `apply(query, node)` — compiles a
  parsed filter node into query constraints against a fixed attribute map.
- api-go/identity/scim_patch_applier.go: `apply(resource, body)` — RFC 7644
  PATCH operations (add/replace/remove, with/without path, schema URN prefixes,
  sub-attributes, value paths) plus Entra ID and Okta quirks; returns the
  changed representation, writes nothing.

## Tests

Port tests/Unit/ScimFilterParserTest.php (8) and
tests/Unit/ScimPatchApplierTest.php (18) — the unit tests of what this task
builds. The feature tests (ScimUsersTest, ScimGroupsTest) are ported in task
101428.

## Deviations to record

- The filter compiler targets the Go query builder instead of Eloquent; the
  fixed attribute map is ported verbatim.