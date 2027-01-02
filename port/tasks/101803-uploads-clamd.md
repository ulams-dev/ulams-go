needs: 101802
gate: port/gates/go.sh uploads
mode: yolo
commit: feat(uploads): port the clamd INSTREAM virus scanner
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the clamd virus scanner of the `uploads` package: the `ClamdScanner` that
streams a file to a clamd daemon over TCP with the `INSTREAM` protocol and
parses the reply. This is outbound-HTTP-like infrastructure (an outbound TCP
client with its own wire protocol and test harness), so it gets its own task
under the size rules. It fills in the clamd branch of the scanner selection
left as a TODO by task 101802.

The package has **no models, no migrations, no tables, no events, no listeners,
no jobs, no commands and no schedule**. It has **no routes** and **no JSON
fields** in this task.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/uploads/src/Scanning/ClamdScanner.php` (106) — streams the
  file to clamd with `zINSTREAM\0`; each chunk is a 4-byte big-endian length
  followed by the data; a zero-length chunk terminates the stream. Expects
  `stream: OK` or `stream: <sig> FOUND`. Fail-closed (the default) or fail-open
  per config. Takes an injectable connect closure for tests.
- `api/packages/uploads/tests/Unit/ClamdScannerTest.php` (78) — 4 methods: the
  exact INSTREAM wire bytes (`zINSTREAM\0`, length-prefixed chunks, zero
  terminator); an infected reply → `UploadRejected('infected')` with the
  signature; an unreachable clamd → `scan_failed` (fail closed); fail-open
  passes. Uses `stream_socket_pair` to fake clamd.

About 184 lines in total.

## Go files to create or change

- `api-go/uploads/scanner_clamd.go` — the `ClamdScanner` implementing the
  `VirusScanner` interface from task 101802 (`Scan(ctx, path string) error`).
  Open a TCP connection to the configured clamd host/port (from the task 101802
  config), honour the configured timeout, write the INSTREAM protocol exactly
  as the PHP, read the reply, and answer `contracts.UploadRejected` with
  `infected` (carrying the signature) or `scan_failed`. Fail-closed or fail-open
  per `UPLOADS_CLAMD_FAIL_CLOSED`. Log a warning on the fail-open path. Keep the
  connect step injectable (a dial function field or option) so the test can
  point it at a fake.
- `api-go/uploads/scanner.go` — fill in the clamd branch of the scanner
  selection left as a TODO by task 101802: when `UPLOADS_SCANNER=clamd`, build
  the `ClamdScanner` from the config; otherwise the `NullScanner`.
- `api-go/uploads/scanner_clamd_test.go` — the ported test below (package
  `uploads_test`).

## Routes, tables, JSON

None in this task. No tables, no migrations, no JSON envelopes.

## Tests to port

Port `tests/Unit/ClamdScannerTest.php` (4 methods) into
`api-go/uploads/scanner_clamd_test.go`. The PHP fakes clamd with
`stream_socket_pair`; the Go test uses a real TCP listener on `127.0.0.1:0` (or
`net.Pipe`) driven by the injectable dial function. Cover, at minimum: the exact
INSTREAM wire bytes (`zINSTREAM\0`, a 4-byte big-endian length before each
chunk, a zero-length terminator); an infected reply → `contracts.UploadRejected`
with reason `infected` and the signature in the message; an unreachable clamd →
reason `scan_failed` under fail-closed; and fail-open passing the file through
with a warning. **The test must carry a timeout** (a context deadline or a
`net.Dial` with a deadline) so a hanging connection fails instead of stalling
the loop.

## Deviations to record (append to port/packages/uploads/deviations.md)

- The `stream_socket_pair` fake becomes a real TCP listener / `net.Pipe` fake.
- Any difference in how the connect closure is injected.
- The fail-open warning's log channel, if the framework's logger differs from
  the PHP `Log` facade.