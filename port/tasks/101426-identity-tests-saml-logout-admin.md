needs: 101425
gate: port/gates/go.sh identity
mode: yolo
commit: test(identity): port the SAML logout, metadata refresh and admin API tests
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SAML logout, metadata refresh and SAML admin API
tests. Use the harness from task 101422.

## PHP to read (line counts verified with `wc -l`)

- tests/Feature/SamlLogoutTest.php (331, 18 methods)
- tests/Feature/SamlMetadataRefreshTest.php (229, 14 methods)
- tests/Feature/SamlAdminApiTest.php (288, 18 methods)

About 848 lines. SamlLogout is task 101405; the SAML handlers are task 101411;
the provider admin handlers are tasks 101412-101413.

## What to port

- SamlLogoutTest (18) — single logout both directions: SP-initiated (token
  revoked, LogoutRequest signed, IdP answer), IdP-initiated (all tokens of the
  NameID/SessionIndex ended, signed LogoutResponse), signature/issuer/
  destination/freshness checks, replay, audit. Go:
  api-go/identity/saml_logout_test.go.
- SamlMetadataRefreshTest (14) — metadata refresh policy: unchanged, new cert
  added, signed-with-new-cert works, unpublished cert removed while one stays,
  unrelated certs added + admin told, changed entity id needs an administrator,
  event dispatched. Go: api-go/identity/saml_metadata_refresh_test.go.
- SamlAdminApiTest (18) — SAML admin: create from metadata URL/upload/hand,
  keys encrypted and per-provider, invalid metadata, SSRF guard, weak certs,
  enable checks, SHA-1 opt-in audit, update, protocol fixed, key rotation
  prepare/promote, metadata refresh, permissions. Go:
  api-go/identity/saml_admin_api_test.go.

## Tests

The files above. All IdP HTTP is faked in memory by the harness, so no test
needs an external service.

## Deviations to record

- The SamlMetadataNeedsAttention event assertion uses eventtest; the event has
  no listener.