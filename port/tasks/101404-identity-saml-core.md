needs: 101402 101005
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SAML core — XML helpers, context, assertion, SP key generation, IdP metadata and the SAML service
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SAML 2.0 core: the XML helpers, the request
context, the assertion value object, the SP key-pair generator, the IdP
metadata parser and the SAML service. This is crypto + XML infrastructure: it
gets its own task. Read `port/LARAVEL-GO-NOTES.md` §8 (config, crypt) first.

## PHP to read (line counts verified with `wc -l`)

- src/Services/Saml/SamlXml.php (217), SamlContext.php (93),
  SamlAssertion.php (35), SpKeyGenerator.php (32), IdpMetadata.php (131),
  SamlService.php (428)

About 936 lines. The exceptions are task 101402; SafeHttp is task 101005.

## What to build

- api-go/identity/saml_xml.go: decode (base64, optional inflate), assertNoDoctype,
  load/xpath, assertAlgorithms (SHA-1 opt-in), assertEncryptionAlgorithms,
  assertNoCommentsInValues, fingerprint, certBody.
- api-go/identity/saml_context.go: fromRequest/fromUrl, origin(),
  metadataUrl/acsUrl/sloUrl/path, and `run(path, call)` which runs a library
  call that reads the current URL as if the request arrived at `$path` on this
  host (swaps and restores the request state).
- api-go/identity/saml_assertion.go: the assertion value object (nameId,
  nameIdFormat, sessionIndex, attributes, usedSha1) and `first(names...)`.
- api-go/identity/sp_key_generator.go: RSA key pair + self-signed certificate
  (size/validity from config `saml.sp_key_bits` 3072, `saml.sp_cert_years` 5).
- api-go/identity/idp_metadata.go: parse (entity id, endpoints, name id format,
  certificates), fetch (over SafeHttp, https, public addresses, size limit),
  certificate (base64 body, sha256 fingerprint, validity; refuses <2048-bit
  RSA or broken ones).
- api-go/identity/saml_service.go: spUrls, settingsArray/settings,
  assertConfigured, metadataXml, beginLogin (signed AuthnRequest),
  validateResponse (decode, decrypt if needed, signature/algorithm/audience/
  destination/recipient/issuer/InResponseTo/freshness/replay), remember,
  pruneReplays, url, reasonFor.

## Third-party library

`onelogin/php-saml` (^4.3) + `robrichards/xmlseclibs` → candidate
**github.com/crewjam/saml** (verify licence and maintenance) OR an in-house
implementation on the stdlib (encoding/xml, crypto/rsa, crypto/x509,
encoding/pem). The Go port needs its own XML-DSig implementation either way.
Record the choice in port/DEPENDENCIES.md (with the licence) or park the SAML
features in port/packages/identity/deviations.md if no maintained library
fits.

## Tests

Port tests/Unit/SamlSettingsTest.php (9) and tests/Unit/SamlAssertionQwenTest.php
(5) — the unit tests of what this task builds. The feature tests (SamlLoginTest,
SamlStartAndMetadataTest, SamlResponseValidationTest) are ported in tasks
101424-101425.

## Deviations to record

- The SAML library choice (crewjam/saml vs in-house stdlib) and its licence.
- xmlseclibs has no direct Go equivalent; the XML-DSig work is in-house or via
  the chosen library.