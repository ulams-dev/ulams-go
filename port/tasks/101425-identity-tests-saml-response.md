needs: 101424
gate: port/gates/go.sh identity
mode: yolo
commit: test(identity): port the SAML response validation matrix test
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SAML response validation matrix test — the
largest single test file in the package. Use the harness from task 101422.

## PHP to read (line counts verified with `wc -l`)

- tests/Feature/SamlResponseValidationTest.php (658, 67 methods)

About 658 lines. The SAML core is task 101404; the SAML handlers are task
101411; the harness is task 101422.

## What to port

- SamlResponseValidationTest (67) — the full SAML response validation matrix:
  signatures (response/assertion/both, tampering, embedded certs, moved/foreign
  signatures), algorithm allow-list and SHA-1 opt-in, audience/destination/
  recipient/issuer/InResponseTo, freshness and clock skew, replay, DOCTYPE/
  size/base64/XML errors, encrypted assertions (OAEP, next key, RSA15 refused),
  transient NameID, attribute mapping, e-mail linking rules, audit content. Go:
  api-go/identity/saml_response_validation_test.go.

## Tests

The file above. All IdP HTTP and the assertion signing are faked in memory by
the harness (FakeSamlIdp), so no test needs an external service. The tests that
need servers or streams use timeouts (port/LARAVEL-GO-NOTES.md).

## Deviations to record

- The signature and encryption checks are tested against the Go SAML
  implementation chosen in task 101404; the RSA15 refusal and the OAEP/next-key
  behaviour must match the PHP.