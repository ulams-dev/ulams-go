package identitytest

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/core"
	"app/identity"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
)

// This file ports tests/TestCase.php (api/packages/identity/tests): the test
// app setup every identity feature test inherits. The PHP TestCase is a base
// class; the Go counterpart is the Harness a test builds for its tenant. It
// seeds the auth and identity permissions, creates the admin, student and
// tutor roles, flushes the cache, pins SafeHttp to a fake resolver, installs
// the in-memory fake OIDC and SAML identity providers behind the identity
// package's HTTP seams, replaces the SP key generator with pre-generated key
// pairs and sets the front end URL and the trusted origins.
//
// The PHP categories and templates service providers are not ported yet; the
// harness stubs them by leaving them out (deviations.md).

// The front end URL and the trusted origins the PHP TestCase's setUp sets.
const (
	FrontendURL      = "https://app.example.test"
	AdminFrontendURL = "https://admin.example.test"
)

// ClientOptions returns the laraveltest options that carry the front end URL
// and the trusted origins the PHP TestCase's setUp sets through config(). A
// test builds its client with these so the return URL policy trusts the front
// end origin:
//
//	client := tests.New(t, append(identitytest.ClientOptions(), extra...)...)
func ClientOptions() []laraveltest.Option {
	return []laraveltest.Option{
		laraveltest.Env(map[string]string{
			"FRONTEND_URL":   FrontendURL,
			"TRUSTED_ORIGINS": FrontendURL + "," + AdminFrontendURL,
		}),
	}
}

// Harness is the Go counterpart of the PHP identity TestCase for one tenant.
// It carries the test client, the tenant, the two fake identity providers and
// the three login and SCIM runners the feature tests reuse.
type Harness struct {
	// Client is the test client the requests ride on.
	Client *laraveltest.Client
	// Tenant is the tenant the harness prepared.
	Tenant tenancy.Tenant
	// IdP is the in-memory OIDC provider.
	IdP *FakeIdp
	// SamlIdP is the in-memory SAML provider.
	SamlIdP *FakeSamlIdp

	// OIDC drives the browser side of an OpenID Connect sign-in.
	OIDC *OidcLogin
	// SAML drives the browser side of a SAML sign-in.
	SAML *SamlLogin
	// SCIM drives the SCIM server the way a provisioning client does.
	SCIM *Scim

	// transport is the round tripper the two fake identity providers sit
	// behind; the identity package's HTTP seams answer through it.
	transport http.RoundTripper
}

// Transport answers the round tripper the fake identity providers sit behind,
// the client the identity package's HTTP seams answer through. A test drives
// the fakes the way the application does:
//
//	client := &http.Client{Transport: h.Transport()}
//	res, err := client.Get(identitytest.Issuer + "/.well-known/openid-configuration")
func (h *Harness) Transport() http.RoundTripper {
	return h.transport
}

// New prepares tenant for an identity feature test and answers the harness.
// The client must already exist (tests.New, with ClientOptions for the front
// end origin) and the tenant must be provisioned (tenancytest.TwoTenants).
func New(t testing.TB, client *laraveltest.Client, tenant tenancy.Tenant) *Harness {
	t.Helper()

	h := &Harness{
		Client:  client,
		Tenant:  tenant,
		IdP:     NewFakeIdp(),
		SamlIdP: NewFakeSamlIdp(),
	}

	// Seed the auth and identity permissions and create the admin, student
	// and tutor roles, then flush the cache, the PHP setUp's first block.
	// SeedAuthPermissions find-or-creates the three roles the way the PHP
	// Role::findOrCreate calls do.
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		if err := auth.SeedAuthPermissions(ctx); err != nil {
			return err
		}
		if err := identity.SeedPermissions(ctx); err != nil {
			return err
		}

		return cache.From(ctx).Flush(ctx)
	}); err != nil {
		t.Fatalf("seeding the identity test tenant: %v", err)
	}

	// Pin SafeHttp to a fake resolver so the provider hosts resolve without a
	// network, and install the two fake identity providers behind the
	// identity package's HTTP seams — the Go counterpart of the PHP
	// identity.http_handler container binding (deviations.md).
	core.UseResolver(func(host string) []string { return []string{"93.184.216.34"} })
	t.Cleanup(func() { core.UseResolver(nil) })

	transport := &fakeTransport{idp: h.IdP, samlIdp: h.SamlIdP}
	h.transport = transport
	identity.SetHttpClientFactory(func(ctx context.Context) *http.Client {
		return &http.Client{Transport: transport}
	})
	identity.SetSamlHttpClientFactory(func(ctx context.Context) *http.Client {
		return &http.Client{Transport: transport}
	})
	t.Cleanup(func() {
		identity.SetHttpClientFactory(nil)
		identity.SetSamlHttpClientFactory(nil)
	})

	// Replace the SP key generator with pre-generated key pairs, the PHP
	// TestCase's SpKeyGenerator binding: the first pair for a provider, a
	// different one for the "next" key, cycling through three.
	h.installSpKeyGenerator(t, client.Context())

	// Set the front end URL and the trusted origins on the shared core
	// config, the PHP config() calls. The middleware reads them through the
	// same pointer, so the change reaches every request.
	cfg := core.ConfigFrom(client.Context())
	cfg.Security.FrontendURL = FrontendURL
	cfg.Security.TrustedOrigins = []string{FrontendURL, AdminFrontendURL}

	// Store a fresh Passport key pair and create the personal access client
	// the token exchange and the admin endpoints issue tokens for.
	h.setupTenant(t, &tenant)
	h.Tenant = tenant

	// Wire the runners.
	h.OIDC = &OidcLogin{client: client, idp: h.IdP}
	h.SAML = &SamlLogin{client: client, idp: h.SamlIdP, oidc: h.OIDC, tenant: tenant}
	h.SCIM = &Scim{client: client, tenant: tenant, harness: h}

	return h
}

// installSpKeyGenerator pre-generates three SP key pairs and installs a
// generator that answers them in turn, the PHP TestCase's fake
// SpKeyGenerator. The pairs are generated in the application's context so the
// SAML config the generator reads is the registered one.
func (h *Harness) installSpKeyGenerator(t testing.TB, ctx context.Context) {
	t.Helper()

	pairs := make([]identity.SpKeyPair, 3)
	for i := range pairs {
		pair, err := identity.GenerateSpKeyPair(ctx, "sp-"+string(rune('0'+i)))
		if err != nil {
			t.Fatalf("pre-generating the SP key pair: %v", err)
		}
		pairs[i] = pair
	}

	var count atomic.Int64
	identity.SetSpKeyPairGenerator(func(ctx context.Context, commonName string) (identity.SpKeyPair, error) {
		return pairs[int(count.Add(1)-1)%len(pairs)], nil
	})
	t.Cleanup(func() { identity.SetSpKeyPairGenerator(nil) })
}

// setupTenant stores a fresh Passport key pair on the tenant, creates the
// personal access client passport.Issue issues tokens for and drops the
// registry's cached entry so requests resolve the tenant with its new keys.
func (h *Harness) setupTenant(t testing.TB, tenant *tenancy.Tenant) {
	t.Helper()

	client := h.Client

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	privatePEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(private),
	}))

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	if err := model.Update(client.Context(), tenant, db.Values{
		"passport_private_key": privatePEM,
		"passport_public_key":  publicPEM,
	}); err != nil {
		t.Fatalf("persisting the %s tenant's passport keys: %v", tenant.Slug, err)
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}

	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}

	provider := "users"
	secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	row := passport.Client{
		ID:           clientID,
		Name:         tenant.Name + " Personal Access Client",
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}

	if err := tenancy.Run(client.Context(), *tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s personal access client: %v", tenant.Slug, err)
	}
}

// NewUser creates a user in the tenant's database holding the given role and
// answers it with a bearer token issued for it. The Go counterpart of the
// PHP TestCase's student(), tutor() and admin() factories.
func (h *Harness) NewUser(t testing.TB, name, email, role string) (models.User, string) {
	t.Helper()

	var user models.User
	if err := tenancy.Run(h.Client.Context(), h.Tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		if role != "" {
			return permissions.Assign(ctx, &user, role)
		}

		return nil
	}); err != nil {
		t.Fatalf("creating the %s user: %v", role, err)
	}

	return user, h.issueToken(t, &user)
}

// Student creates a student of the tenant.
func (h *Harness) Student(t testing.TB, name, email string) (models.User, string) {
	return h.NewUser(t, name, email, string(core.UserRoleStudent))
}

// Tutor creates a tutor of the tenant.
func (h *Harness) Tutor(t testing.TB, name, email string) (models.User, string) {
	return h.NewUser(t, name, email, string(core.UserRoleTutor))
}

// Admin creates an admin of the tenant.
func (h *Harness) Admin(t testing.TB, name, email string) (models.User, string) {
	return h.NewUser(t, name, email, string(core.UserRoleAdmin))
}

// issueToken issues a personal access token for user in the tenant.
func (h *Harness) issueToken(t testing.TB, user *models.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(h.Client.Context(), h.Tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	return issued.Token
}

// Provider creates an enabled OIDC provider pointed at the fake IdP, the PHP
// TestCase's provider() helper. The oidc overrides replace the defaults they
// name.
func (h *Harness) Provider(t testing.TB, oidcOverrides map[string]any) *identity.IdentityProvider {
	t.Helper()

	return h.ProviderWith(t, "acme", func(p *identity.IdentityProvider) {
		for key, value := range oidcOverrides {
			p.OIDC.V[key] = value
		}
	})
}

// ProviderWith creates an enabled OIDC provider pointed at the fake IdP under
// the given slug and applies mutate to it before storing it. It is the Go
// counterpart of the PHP TestCase's provider() for the tests that need a
// provider other than the default "acme" one — a different slug, a disabled
// provider, a different default role or a different oidc setting. The mutate
// callback may be nil.
func (h *Harness) ProviderWith(t testing.TB, slug string, mutate func(*identity.IdentityProvider)) *identity.IdentityProvider {
	t.Helper()

	oidc := map[string]any{
		"issuer":     Issuer,
		"client_id":  ClientID,
		"scopes":     []string{"email", "profile"},
		"token_auth": "client_secret_basic",
		"userinfo":   false,
	}

	provider := &identity.IdentityProvider{
		Slug:             slug,
		Name:             "Acme staff",
		Protocol:         identity.ProtocolOIDC,
		Enabled:          true,
		EmailDomains:     &db.JSON[[]string]{V: []string{"example.com"}},
		TrustEmail:       false,
		JitEnabled:       true,
		DefaultRole:      "student",
		OIDC:             &db.JSON[map[string]any]{V: oidc},
		OIDCClientSecret: &crypt.Encrypted[string]{Value: ClientSecret},
		OIDCSecretHint:   &[]string{lastFour(ClientSecret)}[0],
	}

	if mutate != nil {
		mutate(provider)
	}

	return h.createProvider(t, provider)
}

// SamlProvider creates an enabled SAML provider that trusts the fake SAML
// identity provider's certificate, the PHP TestCase's samlProvider() helper.
// The saml overrides replace the defaults they name.
func (h *Harness) SamlProvider(t testing.TB, samlOverrides map[string]any) *identity.IdentityProvider {
	t.Helper()

	spPair := SamlPair("sp-0")
	saml := map[string]any{
		"entity_id":                 SamlEntityID,
		"sso_url":                   SamlSSOURL,
		"slo_url":                   SamlSLOURL,
		"metadata_url":              SamlMetadataURL,
		"name_id_format":            nil,
		"want_encrypted_assertions": false,
		"allow_sha1":                false,
	}
	for key, value := range samlOverrides {
		saml[key] = value
	}

	certBody := CertBody(h.SamlIdP.Signing.Cert)
	provider := &identity.IdentityProvider{
		Slug:         "acme-saml",
		Name:         "Acme SAML",
		Protocol:     identity.ProtocolSAML,
		Enabled:      true,
		EmailDomains: &db.JSON[[]string]{V: []string{"example.com"}},
		TrustEmail:   true,
		JitEnabled:   true,
		DefaultRole:  "student",
		SAML:         &db.JSON[map[string]any]{V: saml},
		SAMLIDPCerts: &db.JSON[[]map[string]any]{V: []map[string]any{{
			"pem":         certBody,
			"fingerprint": identity.SamlFingerprint(certBody),
			"source":      "metadata",
		}}},
		SAMLSPKey:  &crypt.Encrypted[string]{Value: spPair.Key},
		SAMLSPCert: &spPair.Cert,
	}

	return h.createProvider(t, provider)
}

// createProvider stores provider in the tenant's database and answers it.
func (h *Harness) createProvider(t testing.TB, provider *identity.IdentityProvider) *identity.IdentityProvider {
	t.Helper()

	if err := tenancy.Run(h.Client.Context(), h.Tenant, func(ctx context.Context) error {
		return model.Create(ctx, provider)
	}); err != nil {
		t.Fatalf("creating the provider: %v", err)
	}

	return provider
}

// lastFour answers the last four characters, the PHP substr($secret, -4).
func lastFour(secret string) string {
	if len(secret) <= 4 {
		return secret
	}

	return secret[len(secret)-4:]
}

// fakeTransport routes every outbound provider call to one of the two fake
// identity providers: the SAML fake answers its metadata URL, the OIDC fake
// answers everything else. It stands in for the PHP identity.http_handler
// container binding (deviations.md).
type fakeTransport struct {
	idp     *FakeIdp
	samlIdp *FakeSamlIdp
}

// RoundTripper routes the request to the fake that owns its URL.
func (t *fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasPrefix(r.URL.Path, "/saml/") {
		return serveHTTP(t.samlIdp, r)
	}

	return serveHTTP(t.idp, r)
}

// serveHTTP runs a request through an http.Handler and answers its response.
func serveHTTP(handler interface{ ServeHTTP(http.ResponseWriter, *http.Request) }, r *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, r)

	return recorder.Result(), nil
}