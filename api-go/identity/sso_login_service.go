package identity

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"uuid"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/auth"
	"app/passport"
)

// This file ports Ulams\Identity\Services\SsoLoginService
// (api/packages/identity/src/Services/SsoLoginService.php): browser sign-in
// through a tenant's identity provider (OpenID Connect and SAML 2.0, plan
// 4.3, ADR 0121), on top of auth's LoginHandoffService: a signed single-use
// state on the way out, a one-time code bound to the front end's verifier on
// the way back. The API never puts a token in a URL. The PHP class takes the
// handoff, return-URL, OIDC, SAML, account-resolver and audit services by
// injection; the Go port calls the package's own functions and the auth
// package's services directly (port/packages/identity/deviations.md
// deviation 1).

// The SAML NameID format values the PHP code compares against
// (OneLogin\Saml2\Constants); the crewjam/saml library carries no such
// constants, the identity package names them the way it names
// nameIDUnspecified in saml_service.go.
const (
	nameIDTransient    = "urn:oasis:names:tc:SAML:2.0:nameid-format:transient"
	nameIDEmailAddress = "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress"
)

// challengePattern is the Go port of the LoginHandoffService::
// CHALLENGE_PATTERN the PHP checkStart validates the challenge against.
var challengePattern = regexp.MustCompile(auth.ChallengePattern)

// EnabledProviderBySlug is the Go port of SsoLoginService::provider: the
// enabled provider of a slug (any protocol), or nil when none matches.
func EnabledProviderBySlug(ctx context.Context, slug string) (*IdentityProvider, error) {
	provider, err := model.Query[IdentityProvider]().
		WhereEq("slug", slug).
		WhereEq("enabled", true).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &provider, nil
}

// lookupProvider answers the provider of a slug whatever its enabled flag or
// protocol, the PHP `IdentityProvider::query()->where('slug', $slug)->first()`
// the callback paths carry; nil when none matches.
func lookupProvider(ctx context.Context, slug string) (*IdentityProvider, error) {
	provider, err := model.Query[IdentityProvider]().
		WhereEq("slug", slug).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &provider, nil
}

// StartOidcLogin is the Go port of SsoLoginService::start: it answers the
// provider's authorization URL to redirect the browser to. The return URL is
// defaulted and allow-listed, the challenge is validated, the provider is
// discovered before a state row exists (so a provider that is down or
// misconfigured fails before the state), and the login state carries the
// nonce, the PKCE verifier and the callback URL.
func StartOidcLogin(ctx context.Context, provider *IdentityProvider, host, callbackUrl string, returnTo, challenge *string) (string, error) {
	ret, err := checkStart(ctx, returnTo, challenge)
	if err != nil {
		return "", err
	}

	// fail before a state row exists when the provider is down or
	// misconfigured
	if _, err := Discover(ctx, provider, false); err != nil {
		return "", err
	}

	nonceBytes := make([]byte, 32)
	if _, err := rand.Read(nonceBytes); err != nil {
		panic(err)
	}
	nonce := Base64URL(string(nonceBytes))
	verifier := Verifier()

	state, err := auth.NewLoginHandoffService().StartState(ctx, ProtocolOIDC, provider.Slug, host, ret, *challenge, map[string]any{
		"nonce":         nonce,
		"code_verifier": verifier,
		"redirect_uri":  callbackUrl,
	})
	if err != nil {
		return "", err
	}

	return AuthorizationUrl(ctx, provider, callbackUrl, state, nonce, verifier)
}

// StartSamlLogin is the Go port of SsoLoginService::startSaml: it starts a
// SAML sign-in — a signed AuthnRequest over the redirect binding, with the
// login state as RelayState — and answers the IdP's single sign-on URL to
// redirect the browser to.
func StartSamlLogin(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext, returnTo, challenge *string) (string, error) {
	ret, err := checkStart(ctx, returnTo, challenge)
	if err != nil {
		return "", err
	}

	login, err := BeginLogin(ctx, provider, samlCtx)
	if err != nil {
		return "", err
	}

	state, err := auth.NewLoginHandoffService().StartState(ctx, ProtocolSAML, provider.Slug, samlCtx.Host, ret, *challenge, map[string]any{
		"request_id": login.ID,
	})
	if err != nil {
		return "", err
	}

	return login.Redirect(state)
}

// checkStart is the Go port of SsoLoginService::checkStart: the return URL,
// defaulted and allow-listed, and the challenge, a base64url SHA-256 of a
// verifier.
func checkStart(ctx context.Context, returnTo, challenge *string) (string, error) {
	policy := auth.NewReturnUrlPolicy(ctx)

	ret := policy.Default(ctx)
	if returnTo != nil {
		ret = *returnTo
	}
	if !policy.IsAllowed(ret) {
		return "", auth.NewInvalidReturnUrlError()
	}
	if challenge == nil || !challengePattern.MatchString(*challenge) {
		return "", errors.New("A challenge (base64url SHA-256 of a verifier) is required.")
	}

	return ret, nil
}

// HandleOidcCallback is the Go port of SsoLoginService::handleCallback: it
// finishes the sign-in the provider redirected back from and answers the URL
// to send the browser to: the allow-listed return URL with `?code=` on
// success or `?error=<reason>`. A state that cannot be consumed answers the
// auth package's *auth.LoginHandoffError; every other failure is on the
// record and answers the coarse error URL.
func HandleOidcCallback(ctx context.Context, slug string, state, code, providerError *string, host string) (string, error) {
	row, err := auth.NewLoginHandoffService().ConsumeState(ctx, state, ProtocolOIDC, slug, host)
	if err != nil {
		// garbage and forged states are noise anybody can send; the rest
		// (expired, replayed, wrong host) is worth a row
		var handoffErr *auth.LoginHandoffError
		if errors.As(err, &handoffErr) &&
			handoffErr.Reason != auth.LoginHandoffMalformed &&
			handoffErr.Reason != auth.LoginHandoffBadSignature {
			provider, _ := lookupProvider(ctx, slug)
			if err := recordLoginFailure(ctx, provider, slug, "state_"+handoffErr.Reason, nil); err != nil {
				return "", err
			}
		}

		return "", err
	}

	returnTo := row.ReturnTo
	provider, err := lookupProvider(ctx, slug)
	if err != nil {
		return "", err
	}

	if provider == nil || !provider.Enabled || provider.Protocol != ProtocolOIDC {
		if err := recordLoginFailure(ctx, provider, slug, "provider_unavailable", nil); err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"error": {"provider_failed"}}), nil
	}
	if providerError != nil {
		// `error` and its description come from the provider: only a code of
		// our own goes on
		if err := recordLoginFailure(ctx, provider, slug, "provider_denied", nil); err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"error": {"provider_denied"}}), nil
	}
	if code == nil || *code == "" || len(*code) > 2048 {
		if err := recordLoginFailure(ctx, provider, slug, "no_code", nil); err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"error": {"provider_failed"}}), nil
	}

	data := stateData(row)

	claims, err := func() (map[string]any, error) {
		tokens, err := ExchangeCode(ctx, provider, *code, dataString(data, "redirect_uri"), dataString(data, "code_verifier"))
		if err != nil {
			return nil, err
		}
		claims, err := ValidateIdToken(ctx, provider, tokens.IDToken, dataString(data, "nonce"))
		if err != nil {
			return nil, err
		}

		return MergeUserInfo(ctx, provider, claims, tokens.AccessToken)
	}()
	if err != nil {
		var oidcErr *OidcException
		if !errors.As(err, &oidcErr) {
			return "", err
		}
		if err := recordLoginFailure(ctx, provider, slug, oidcErr.Reason, nil); err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"error": {"provider_failed"}}), nil
	}

	sub, _ := claims["sub"].(string)

	return completeLogin(ctx, provider, row, sub, claims, ProtocolOIDC, nil)
}

// HandleSamlAcs is the Go port of SsoLoginService::handleAcs: it finishes a
// SAML sign-in — the browser posted the IdP's response to the ACS — and
// answers the URL to send it to: the allow-listed return URL with `?code=` on
// success or `?error=<reason>`. A relay state that cannot be consumed answers
// the auth package's *auth.LoginHandoffError; every other failure is on the
// record and answers the coarse error URL.
func HandleSamlAcs(ctx context.Context, slug string, samlCtx *SamlContext, relayState, samlResponse *string) (string, error) {
	row, err := auth.NewLoginHandoffService().ConsumeState(ctx, relayState, ProtocolSAML, slug, samlCtx.Host)
	if err != nil {
		var handoffErr *auth.LoginHandoffError
		if errors.As(err, &handoffErr) &&
			handoffErr.Reason != auth.LoginHandoffMalformed &&
			handoffErr.Reason != auth.LoginHandoffBadSignature {
			provider, _ := lookupProvider(ctx, slug)
			if err := recordLoginFailure(ctx, provider, slug, "state_"+handoffErr.Reason, nil); err != nil {
				return "", err
			}
		}

		return "", err
	}

	returnTo := row.ReturnTo
	provider, err := lookupProvider(ctx, slug)
	if err != nil {
		return "", err
	}

	if provider == nil || !provider.Enabled || provider.Protocol != ProtocolSAML {
		if err := recordLoginFailure(ctx, provider, slug, "provider_unavailable", nil); err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"error": {"provider_failed"}}), nil
	}

	assertion, err := ValidateResponse(ctx, provider, samlCtx, samlResponse, dataString(stateData(row), "request_id"))
	if err != nil {
		var samlErr *SamlException
		if !errors.As(err, &samlErr) {
			return "", err
		}
		if err := recordLoginFailure(ctx, provider, slug, samlErr.Reason, nil); err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"error": {"provider_failed"}}), nil
	}

	subject := samlSubject(provider, assertion)
	if subject == nil {
		if err := recordLoginFailure(ctx, provider, slug, SamlTransientNameID, nil); err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"error": {"provider_failed"}}), nil
	}
	if assertion.UsedSha1 {
		// the provider opted in to SHA-1 (legacy ADFS): accepted, but every
		// such sign-in is on the record
		actor := ActorIdp
		if _, err := Record(ctx, "saml.sha1_accepted", AuditContext{
			Actor:      &actor,
			ProviderID: &provider.ID,
			Data:       map[string]any{"slug": provider.Slug},
		}); err != nil {
			return "", err
		}
	}

	return completeLogin(ctx, provider, row, *subject, samlClaims(provider, assertion), ProtocolSAML, map[string]any{
		"n": assertion.NameID,
		"f": assertion.NameIDFormat,
		"s": assertion.SessionIndex,
	})
}

// completeLogin is the Go port of SsoLoginService::complete: it resolves the
// account for a validated identity, records the sign-in on the provider and
// in the audit trail, mints the one-time code for the front end and answers
// the return URL with `?code=<one-time code>&complete=true`.
func completeLogin(ctx context.Context, provider *IdentityProvider, row *auth.LoginHandoffState, subject string, claims map[string]any, protocol string, session map[string]any) (string, error) {
	slug := provider.Slug
	returnTo := row.ReturnTo

	result, err := ResolveAccount(ctx, provider, subject, claims, 0)
	if err != nil {
		var refused *SsoRefusedException
		if !errors.As(err, &refused) {
			return "", err
		}

		detail := refused.Detail
		if detail == "" {
			detail = refused.Reason
		}
		if err := recordLoginFailure(ctx, provider, slug, detail, map[string]any{"refused": refused.Reason}); err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"error": {refused.Reason}}), nil
	}

	user := result.User
	if !user.EmailVerified() {
		if err := recordLoginFailure(ctx, provider, slug, SsoEmailUnverified, map[string]any{"user_id": user.ID}); err != nil {
			return "", err
		}

		return withQuery(returnTo, url.Values{"error": {SsoEmailUnverified}}), nil
	}

	if err := model.Update(ctx, provider, db.Values{
		"last_login_at": date.Now(ctx),
		"last_error":    nil,
	}); err != nil {
		return "", err
	}

	actor := ActorIdp
	subjectType := "user"
	subjectID := strconv.FormatInt(user.ID, 10)

	if result.LinkedVia != nil {
		if _, err := Record(ctx, "sso.link", AuditContext{
			Actor:       &actor,
			ProviderID:  &provider.ID,
			SubjectType: &subjectType,
			SubjectID:   &subjectID,
			Data:        map[string]any{"via": *result.LinkedVia, "created": result.Created},
		}); err != nil {
			return "", err
		}
	}
	if _, err := Record(ctx, "sso.login", AuditContext{
		Actor:       &actor,
		ProviderID:  &provider.ID,
		SubjectType: &subjectType,
		SubjectID:   &subjectID,
		Data:        map[string]any{"protocol": protocol, "created": result.Created},
	}); err != nil {
		return "", err
	}

	var payload *string
	if session != nil {
		data := map[string]any{"p": provider.ID.String()}
		for key, value := range session {
			data[key] = value
		}
		encoded, err := json.Marshal(data)
		if err != nil {
			return "", err
		}
		text := string(encoded)
		payload = &text
	}

	userID := user.ID
	oneTime, err := auth.NewLoginHandoffService().IssueCode(ctx, row, auth.LoginHandoffKindLogin, &userID, payload, false)
	if err != nil {
		return "", err
	}

	return withQuery(returnTo, url.Values{"code": {oneTime}, "complete": {"true"}}), nil
}

// ExchangeLoginCode is the Go port of SsoLoginService::exchange: it redeems
// the one-time code for a Passport token. The code's user must hold a
// verified, active account; a SAML login's session is kept for single logout.
func ExchangeLoginCode(ctx context.Context, code, verifier, host string) (passport.IssuedToken, error) {
	row, err := auth.NewLoginHandoffService().RedeemCode(ctx, &code, &verifier, host)
	if err != nil {
		return passport.IssuedToken{}, err
	}

	var user *auth.User
	if row.Kind == auth.LoginHandoffKindLogin && row.UserID != nil {
		user, err = FindUser(ctx, *row.UserID)
		if err != nil {
			return passport.IssuedToken{}, err
		}
	}
	if user == nil || !user.EmailVerified() || !user.IsActive {
		return passport.IssuedToken{}, auth.NewLoginHandoffError(auth.LoginHandoffUnknown)
	}

	token, err := auth.NewAuthService().CreateTokenForUser(ctx, user, row.RememberMe)
	if err != nil {
		return passport.IssuedToken{}, err
	}

	if err := rememberSession(ctx, row, user, token.AccessToken.ID); err != nil {
		return passport.IssuedToken{}, err
	}

	return token, nil
}

// rememberSession is the Go port of SsoLoginService::rememberSession: it
// keeps what single logout needs to find this login's token again (SAML
// only — the payload carries the provider, the NameID and the session
// index).
func rememberSession(ctx context.Context, row *auth.LoginHandoffCode, user *auth.User, tokenID string) error {
	if row.Payload == nil || row.Payload.Value == "" {
		return nil
	}

	var data map[string]any
	if err := json.Unmarshal([]byte(row.Payload.Value), &data); err != nil {
		return nil
	}
	if data["p"] == nil || data["n"] == nil {
		return nil
	}
	nameID, ok := data["n"].(string)
	if !ok || nameID == "" {
		return nil
	}
	providerRaw, ok := data["p"].(string)
	if !ok {
		return nil
	}
	providerID, err := uuid.Parse(providerRaw)
	if err != nil {
		return nil
	}

	exists, err := model.Query[IdentityProvider]().
		WhereEq("id", providerID).
		Exists(ctx)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	session := IdentitySession{
		ProviderID: providerID,
		UserID:     user.ID,
		TokenID:    tokenID,
		NameID:     nameID,
		CreatedAt:  ptr(date.Now(ctx)),
	}
	if format, ok := data["f"].(string); ok {
		session.NameIDFormat = &format
	}
	if index, ok := data["s"].(string); ok {
		session.SessionIndex = &index
	}

	return model.Create(ctx, &session)
}

// recordLoginFailure is the Go port of SsoLoginService::failed: the
// provider's last_error and one row of the audit trail. The provider is
// optional (a state for an unknown slug has none).
func recordLoginFailure(ctx context.Context, provider *IdentityProvider, slug string, reason string, extra map[string]any) error {
	if provider != nil {
		limited := limitRunes(reason, 250)
		if err := model.Update(ctx, provider, db.Values{"last_error": &limited}); err != nil {
			return err
		}
	}

	data := map[string]any{"reason": reason, "slug": limitRunes(slug, 64)}
	for key, value := range extra {
		data[key] = value
	}

	actor := ActorIdp
	var providerID *uuid.UUID
	if provider != nil {
		providerID = &provider.ID
	}

	if _, err := Record(ctx, "sso.login_failed", AuditContext{
		Actor:      &actor,
		ProviderID: providerID,
		Data:       data,
	}); err != nil {
		return err
	}

	return nil
}

// samlSubject is the Go port of SsoLoginService::samlSubject: the stable
// subject of a SAML identity — the NameID, unless it is transient (a
// different value every login), in which case the provider must name the
// attribute that carries the identity.
func samlSubject(provider *IdentityProvider, assertion *SamlAssertion) *string {
	configured := ""
	if attributeMap, ok := providerSaml(provider)["attribute_map"].(map[string]any); ok {
		if subject, ok := attributeMap["subject"].(string); ok {
			configured = subject
		}
	}
	if configured != "" {
		return assertion.First(configured)
	}

	if assertion.NameIDFormat != nil && *assertion.NameIDFormat == nameIDTransient {
		return nil
	}

	return &assertion.NameID
}

// samlClaims is the Go port of SsoLoginService::samlClaims: the claims the
// account resolver understands, from the assertion's attributes. Providers
// can name their own attributes in `saml.attribute_map` (email, first_name,
// last_name); the usual ones are tried otherwise. A SAML assertion does not
// say an address is verified: the provider's `trust_email` switch does. The
// PHP array carries null for a claim the assertion does not have; the Go map
// omits the key, which the resolver reads the same way (a missing claim and
// a null claim are both "not a string").
func samlClaims(provider *IdentityProvider, assertion *SamlAssertion) map[string]any {
	attributeMap, _ := providerSaml(provider)["attribute_map"].(map[string]any)

	pick := func(key string, defaults ...string) *string {
		names := make([]string, 0, len(defaults)+1)
		if configured, ok := attributeMap[key].(string); ok && configured != "" {
			names = append(names, configured)
		}
		names = append(names, defaults...)

		return assertion.First(names...)
	}

	claims := map[string]any{
		"email_verified": provider.TrustEmail,
	}

	if sub := samlSubject(provider, assertion); sub != nil {
		claims["sub"] = *sub
	}

	email := pick("email",
		"email", "mail", "emailAddress",
		"urn:oid:0.9.2342.19200300.100.1.3",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress",
	)
	if email == nil && assertion.NameIDFormat != nil && *assertion.NameIDFormat == nameIDEmailAddress {
		email = &assertion.NameID
	}
	if email != nil {
		claims["email"] = *email
	}

	if given := pick("first_name",
		"givenName", "givenname", "firstName",
		"urn:oid:2.5.4.42",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/givenname",
	); given != nil {
		claims["given_name"] = *given
	}
	if family := pick("last_name",
		"sn", "surname", "lastName",
		"urn:oid:2.5.4.4",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/surname",
	); family != nil {
		claims["family_name"] = *family
	}
	if name := pick("name",
		"displayName", "name", "cn",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name",
	); name != nil {
		claims["name"] = *name
	}

	return claims
}

// stateData answers the protocol data a login state carries, the PHP
// `(array) $row->data`.
func stateData(row *auth.LoginHandoffState) map[string]any {
	if row.Data == nil {
		return map[string]any{}
	}

	return row.Data.Value
}

// dataString answers a string entry of the state data, the PHP
// `(string) ($data['key'] ?? '')`.
func dataString(data map[string]any, key string) string {
	if value, ok := data[key].(string); ok {
		return value
	}

	return ""
}

// withQuery is the Go port of SsoLoginService::withQuery: it adds to the
// query of an allow-listed URL, keeping its fragment (hash routers).
func withQuery(rawURL string, params url.Values) string {
	fragment := ""
	if pos := strings.Index(rawURL, "#"); pos >= 0 {
		fragment = rawURL[pos:]
		rawURL = rawURL[:pos]
	}

	separator := "?"
	if strings.Contains(rawURL, "?") {
		separator = "&"
	}

	return rawURL + separator + params.Encode() + fragment
}

// ptr answers a pointer to value.
func ptr[T any](value T) *T {
	return &value
}