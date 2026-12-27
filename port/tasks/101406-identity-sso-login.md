needs: 101405 101403 101303 101307
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SSO login service and the account resolver
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SSO login service (OIDC and SAML sign-in, code
exchange) and the account resolver (JIT creation, e-mail linking). Read
`port/LARAVEL-GO-NOTES.md` §7 (events) first.

## PHP to read (line counts verified with `wc -l`)

- src/Services/SsoLoginService.php (357)
- src/Services/AccountResolver.php (195)

About 552 lines. The OIDC client is task 101403; the SAML core is task 101404;
the auth user and handoff services are tasks 101303 and 101307.

## What to build

- api-go/identity/sso_login_service.go: `provider(slug)` — enabled provider by
  slug. `start(provider, host, callbackUrl, returnTo, challenge)` — OIDC:
  discovery, nonce+PKCE, login state, returns the authorization URL.
  `startSaml(provider, context, returnTo, challenge)` — SAML: signed
  AuthnRequest over redirect binding, state as RelayState. `handleCallback(
  slug, state, code, providerError, host)` — finishes the OIDC callback,
  returns the browser URL. `handleAcs(slug, context, relayState, samlResponse)`
  — validates the SAML response, resolves the account, records SHA-1
  acceptance. `exchange(code, verifier, host)` — redeems the one-time code for
  a Passport token; records the IdentitySession (SAML).
- api-go/identity/account_resolver.go: `resolve(provider, subject, claims,
  attempt)` — existing link → that user; no link + no local account →
  JIT-create a student; no link + local account → link by e-mail only when the
  provider is trusted for the domain, the address is verified, and the account
  is not privileged; refuses inactive/deleted. Dispatches AccountConfirmed
  when claiming an unconfirmed account.

## Durable or in-process

AccountConfirmed is dispatched synchronously in-process (event.Dispatch); its
listeners live in the files and templates-email packages. Record the
classification in port/packages/identity/deviations.md.

## Contracts

Uses the auth package directly (app/auth import exception): LoginHandoffService
(StartState/ConsumeState/IssueCode/RedeemCode), ReturnUrlPolicy (IsAllowed/
Default), UserService (create/claim), TokenContext, IssuedToken, and the
AccountConfirmed event. No new contracts interface.

## Tests

Port the account-resolver unit behaviour: JIT creation, e-mail linking rules
(trust, domain, verified address, privileged accounts), and the AccountConfirmed
dispatch on claim (use eventtest). The feature tests (OidcLoginTest,
AccountLinkingTest) are ported in tasks 101423 and 101429.

## Deviations to record

- AccountConfirmed is dispatched with event.Dispatch; the synchronous PHP
  `event(new …)` has no Go equivalent.