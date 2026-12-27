needs: 101423
gate: port/gates/go.sh identity
mode: yolo
commit: test(identity): port the SAML login, start/metadata and settings tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SAML login, start/metadata and settings tests.
Use the harness from task 101422.

## PHP to read (line counts verified with `wc -l`)

- tests/Feature/SamlLoginTest.php (46, 1 method)
- tests/Feature/SamlStartAndMetadataTest.php (200, 12 methods)
- tests/Unit/SamlSettingsTest.php (155, 9 methods)
- tests/Unit/SamlAssertionQwenTest.php (123, 5 methods)

About 524 lines. The SAML core is task 101404; SamlLogout is task 101405; the
SAML handlers are task 101411.

## What to port

- SamlLoginTest (1) — SAML sign-in creates a student and hands the browser a
  one-time code. Go: api-go/identity/saml_login_test.go.
- SamlStartAndMetadataTest (12) — SAML start (signed AuthnRequest, RelayState),
  refusals, disabled provider, missing certs, both protocols on the login page,
  SP metadata document, next cert published, encryption cert, entity id follows
  host, 404s. Go: api-go/identity/saml_start_metadata_test.go.
- SamlSettingsTest (9) — SAML settings posture, URL derivation, certificate
  trust, fixed failure reasons, library state swap/restore, decode size/
  encoding/DOCTYPE, deflate bomb, certificate parsing. Go:
  api-go/identity/saml_settings_test.go.
- SamlAssertionQwenTest (5) — the SamlAssertion constructor and `first()`. Go:
  api-go/identity/saml_assertion_test.go.

## Tests

The files above. All IdP HTTP is faked in memory by the harness, so no test
needs an external service.

## Deviations to record

- The SAML library state swap/restore (SamlContext.run) is tested against the
  Go SAML implementation chosen in task 101404.