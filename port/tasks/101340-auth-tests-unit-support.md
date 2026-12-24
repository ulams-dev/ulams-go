needs: 101339
gate: port/gates/go.sh auth
mode: yolo
commit: test(auth): port the unit and support tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's unit and support tests 1:1. Read
`port/LARAVEL-GO-NOTES.md` §10 first.

## PHP to read (line counts verified with `wc -l`)

- tests/Console/DisarmLegacySocialPasswordsCommandTest.php (118, 6 methods)
  — the legacy social password command including the dry-run.
- tests/Support/GroupTreeTest.php (77, 4 methods) — GroupTree descendants,
  cycles, depth.
- tests/Unit/EnforceKeyMicroTest.php (72, 6 methods) — the EnforceKey/
  TokenScopes micro logic.
- tests/Unit/InvalidReturnUrlExceptionQwenTest.php (42, 5 methods) — the
  InvalidReturnUrlException behaviour.
- tests/Unit/IssuedTokenQwenTest.php (49, 3 methods) — the IssuedToken value
  object.
- tests/Unit/LoginHandoffExceptionQwenTest.php (53, 6 methods) — the
  LoginHandoffException reasons.

About 410 lines in total. The commands are task 101311; GroupTree is task
101304; the value objects and exceptions are tasks 101305 and 101307.

## What to build

- `api-go/auth/tests_commands_test.go`: the 1:1 port of
  DisarmLegacySocialPasswordsCommandTest — all 6 methods including the
  dry-run, against the Go command harness.
- `api-go/auth/tests_group_tree_test.go`: the 1:1 port of GroupTreeTest —
  all 4 methods.
- `api-go/auth/tests_unit_test.go`: the 1:1 ports of EnforceKeyMicroTest
  (6 methods), InvalidReturnUrlExceptionQwenTest (5), IssuedTokenQwenTest
  (3) and LoginHandoffExceptionQwenTest (6) as plain Go unit tests.

## Tests

Every test method of the six files ported with the same assertions. Record
divergences in `port/packages/auth/deviations.md`.

## Deviations to record

- Any divergent assertion, especially the command dry-run output shape.