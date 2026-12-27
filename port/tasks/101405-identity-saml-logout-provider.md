needs: 101404
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port SAML single logout and the provider service
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SAML single logout (both directions) and the
provider service (admin CRUD, metadata refresh, SP key rotation).

## PHP to read (line counts verified with `wc -l`)

- src/Services/Saml/SamlLogout.php (351)
- src/Services/ProviderService.php (460)

About 811 lines. The SAML core is task 101404; the audit log is task 101402.

## What to build

- api-go/identity/saml_logout.go: `initiate(provider, context, tokenId,
  returnTo)` — SP-initiated SLO: ends the local session, builds the signed
  LogoutRequest URL (null when the token is not from this provider or the IdP
  offers no SLO). `handle(provider, context, request)` — SLO endpoint:
  IdP-initiated LogoutRequest (ends every token of the NameID/SessionIndex,
  answers with a signed LogoutResponse) or the IdP's LogoutResponse (redirects
  to the return URL). Verifies signatures, issuer, destination, freshness; a
  LogoutRequest is accepted once (replay via saml_replays).
- api-go/identity/provider_service.go: `create(data)` — enforces
  `max_providers`; for SAML imports metadata and generates the SP key pair
  before the transaction; audits. `update(provider, data)` — applies changes,
  re-imports SAML metadata when sent; audits. `delete(provider)` — revokes
  SCIM tokens, deletes (links cascade), audits. `refreshMetadata(provider,
  acceptChanges, actor)` — fetches IdP metadata; adds new certificates, removes
  only unpublished ones while a trusted one stays; entity-id/cert-set changes
  need an administrator; dispatches SamlMetadataNeedsAttention. `rotateSpKeys(
  provider, step)` — `prepare` generates and publishes the next pair; `promote`
  activates it; audits.

## Durable or in-process

SamlMetadataNeedsAttention is dispatched synchronously in-process (no listener
exists yet); record the classification in port/packages/identity/deviations.md.
The two scheduled commands that call these services are task 101421.

## Contracts

No new contracts interface. ProviderService reads the config
`ulams_identity.max_providers` and the SAML settings; it audits through
IdentityAuditLog (task 101402).

## Tests

Port the provider-service and logout unit-level behaviour this task can prove
without the full stack: metadata refresh policy (unchanged, new cert added,
unpublished cert removed while one stays) and the SP key rotation prepare/
promote. The feature tests (SamlLogoutTest, SamlMetadataRefreshTest,
SamlAdminApiTest) are ported in task 101426.

## Deviations to record

- SamlMetadataNeedsAttention is dispatched with event.Dispatch and has no
  listener; the PHP synchronous `event(new …)` has no Go equivalent.