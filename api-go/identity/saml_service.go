package identity

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/beevik/etree"
	"github.com/crewjam/saml"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// This file ports Ulams\Identity\Services\Saml\SamlService: the SAML 2.0
// service provider of one identity provider (plan 4.3), configured per request
// from the provider row (no settings file). The library crewjam/saml does the
// XML signature and encryption work; this file adds the rules the library
// leaves loose and refuses everything else:
//
//   - signature on the assertion required; signature, digest, canonicalisation
//     and transform algorithms on an allow-list (SHA-1 only for a provider that
//     opted in); only the certificates stored for this provider;
//   - the response answers the AuthnRequest this browser started (InResponseTo),
//     arrives at our ACS URL (Destination and Recipient exactly), is meant for
//     this SP (every Audience restriction), comes from the IdP's entity id, is
//     fresh (IssueInstant, NotBefore, NotOnOrAfter with the clock skew) and is
//     accepted once;
//   - no DOCTYPE, bodies limited in size, no comments inside identities, one
//     assertion, and optional or required encrypted assertions with OAEP key
//     transport only.
//
// onelogin/php-saml reads its settings from a nested array and keeps "the
// current URL" in process-wide statics; the Go port builds a typed settings
// struct and a crewjam/saml ServiceProvider, and carries the current URL on the
// context (see saml_context.go).

// The NameID format the settings fall back to, the onelogin
// Constants::NAMEID_UNSPECIFIED.
const nameIDUnspecified = "urn:oasis:names:tc:SAML:1.1:nameid-format:unspecified"

// The bearer SubjectConfirmation method, the onelogin Constants::CM_BEARER.
// crewjam/saml keeps the Method attribute as it was sent, the full URN, so the
// strict check compares against the URN and not against its short name.
const subjectConfirmationBearer = "urn:oasis:names:tc:SAML:2.0:cm:bearer"

// The signature and digest algorithms the SP signs and digests with, the
// onelogin security.signatureAlgorithm and security.digestAlgorithm. They are
// the same URIs the SamlXml allow-lists accept.
const (
	rsaSHA256Signature = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"
	xmlEncSHA256Digest = "http://www.w3.org/2001/04/xmlenc#sha256"
)

// SpUrls is the Go port of SamlService::spUrls: the service provider URLs of
// one provider on one host. The entity id and the metadata URL are the same.
type SpUrls struct {
	// EntityID is the SP entity id (the metadata URL).
	EntityID string
	// MetadataURL is the SP metadata endpoint.
	MetadataURL string
	// AcURL is the SP assertion consumer service endpoint.
	AcURL string
	// SLOURL is the SP single logout endpoint.
	SLOURL string
}

// SpUrlsFor is the Go port of SamlService::spUrls.
func SpUrlsFor(provider *IdentityProvider, samlCtx *SamlContext) SpUrls {
	return SpUrls{
		EntityID:    samlCtx.MetadataURL(provider.Slug),
		MetadataURL: samlCtx.MetadataURL(provider.Slug),
		AcURL:       samlCtx.AcURL(provider.Slug),
		SLOURL:      samlCtx.SLOURL(provider.Slug),
	}
}

// SamlSettings is the Go port of the onelogin/php-saml settings array
// SamlService::settingsArray builds: the typed counterpart of the nested PHP
// array, field for field, so the security posture and the URLs the tests assert
// are the same values.
type SamlSettings struct {
	// Strict is settings.strict.
	Strict bool
	// Debug is settings.debug.
	Debug bool
	// SP is settings.sp.
	SP SamlSettingsSP
	// Compress is settings.compress.
	Compress SamlSettingsCompress
	// Security is settings.security.
	Security SamlSettingsSecurity
	// IdP is settings.idp, or nil for a service-provider-only settings.
	IdP *SamlSettingsIdP
}

// SamlSettingsSP is the settings.sp section.
type SamlSettingsSP struct {
	// EntityID is sp.entityId.
	EntityID string
	// AssertionConsumerService is sp.assertionConsumerService.
	AssertionConsumerService SamlSettingsEndpoint
	// SingleLogoutService is sp.singleLogoutService.
	SingleLogoutService SamlSettingsEndpoint
	// NameIDFormat is sp.NameIDFormat.
	NameIDFormat string
	// X509Cert is sp.x509cert, the PEM certificate.
	X509Cert string
	// PrivateKey is sp.privateKey, the PEM private key.
	PrivateKey string
	// X509CertNew is sp.x509certNew, the prepared next certificate, or nil.
	X509CertNew *string
}

// SamlSettingsEndpoint is one endpoint of the settings: a URL and a binding.
type SamlSettingsEndpoint struct {
	// URL is the endpoint location.
	URL string
	// Binding is the endpoint binding URI.
	Binding string
}

// SamlSettingsCompress is the settings.compress section.
type SamlSettingsCompress struct {
	// Requests compresses the requests.
	Requests bool
	// Responses compresses the responses.
	Responses bool
}

// SamlSettingsSecurity is the settings.security section: the security posture.
type SamlSettingsSecurity struct {
	NameIdEncrypted                            bool
	AuthnRequestsSigned                        bool
	LogoutRequestSigned                        bool
	LogoutResponseSigned                       bool
	SignMetadata                               bool
	WantMessagesSigned                         bool
	WantAssertionsSigned                       bool
	WantNameId                                 bool
	WantNameIdEncrypted                        bool
	WantAssertionsEncrypted                    bool
	WantXMLValidation                          bool
	RelaxDestinationValidation                 bool
	DestinationStrictlyMatches                 bool
	AllowRepeatAttributeName                   bool
	RejectUnsolicitedResponsesWithInResponseTo bool
	RequestedAuthnContext                      bool
	SignatureAlgorithm                         string
	DigestAlgorithm                            string
	LowercaseUrlencoding                       bool
}

// SamlSettingsIdP is the settings.idp section: the identity provider the SP
// talks to.
type SamlSettingsIdP struct {
	// EntityID is idp.entityId.
	EntityID string
	// SingleSignOnService is idp.singleSignOnService.
	SingleSignOnService SamlSettingsEndpoint
	// X509CertMulti is idp.x509certMulti: the trusted IdP certificates.
	X509CertMulti SamlSettingsX509CertMulti
	// SingleLogoutService is idp.singleLogoutService, or nil.
	SingleLogoutService *SamlSettingsIdPSlo
}

// SamlSettingsX509CertMulti is the idp.x509certMulti section.
type SamlSettingsX509CertMulti struct {
	// Signing are the base64 bodies of the IdP signing certificates.
	Signing []string
}

// SamlSettingsIdPSlo is the idp.singleLogoutService section.
type SamlSettingsIdPSlo struct {
	// URL is the IdP single logout URL.
	URL string
	// Binding is the IdP single logout binding.
	Binding string
	// ResponseURL is the IdP single logout response URL, or nil.
	ResponseURL *string
}

// SettingsArray is the Go port of SamlService::settingsArray: the settings the
// library is configured with for this provider on this host.
func SettingsArray(provider *IdentityProvider, samlCtx *SamlContext, nextKey bool, spOnly bool) SamlSettings {
	providerSettings := providerSaml(provider)
	urls := SpUrlsFor(provider, samlCtx)

	cert := ""
	key := ""
	if nextKey {
		if provider.SAMLSPNextCert != nil {
			cert = *provider.SAMLSPNextCert
		}
		if provider.SAMLSPNextKey != nil {
			key = provider.SAMLSPNextKey.Value
		}
	} else {
		if provider.SAMLSPCert != nil {
			cert = *provider.SAMLSPCert
		}
		if provider.SAMLSPKey != nil {
			key = provider.SAMLSPKey.Value
		}
	}

	nameIDFormat := nameIDUnspecified
	if format := samlString(providerSettings, "name_id_format"); format != "" {
		nameIDFormat = format
	}

	sp := SamlSettingsSP{
		EntityID: urls.EntityID,
		AssertionConsumerService: SamlSettingsEndpoint{
			URL:     urls.AcURL,
			Binding: saml.HTTPPostBinding,
		},
		SingleLogoutService: SamlSettingsEndpoint{
			URL:     urls.SLOURL,
			Binding: saml.HTTPRedirectBinding,
		},
		NameIDFormat: nameIDFormat,
		X509Cert:     cert,
		PrivateKey:   key,
	}
	if !nextKey && provider.SAMLSPNextCert != nil && *provider.SAMLSPNextCert != "" {
		sp.X509CertNew = provider.SAMLSPNextCert
	}

	settings := SamlSettings{
		Strict: true,
		Debug:  false,
		SP:     sp,
		Compress: SamlSettingsCompress{
			Requests:  true,
			Responses: true,
		},
		Security: SamlSettingsSecurity{
			NameIdEncrypted:      false,
			AuthnRequestsSigned:  true,
			LogoutRequestSigned:  true,
			LogoutResponseSigned: true,
			SignMetadata:         false,
			WantMessagesSigned:   false,
			// the assertion carries the identity: its signature is not optional
			WantAssertionsSigned:                       true,
			WantNameId:                                 true,
			WantNameIdEncrypted:                        false,
			WantAssertionsEncrypted:                    samlBool(providerSettings, "want_encrypted_assertions"),
			WantXMLValidation:                          true,
			RelaxDestinationValidation:                 false,
			DestinationStrictlyMatches:                 true,
			AllowRepeatAttributeName:                   false,
			RejectUnsolicitedResponsesWithInResponseTo: true,
			RequestedAuthnContext:                      false,
			SignatureAlgorithm:                         rsaSHA256Signature,
			DigestAlgorithm:                            xmlEncSHA256Digest,
			LowercaseUrlencoding:                       false,
		},
	}

	if !spOnly {
		idp := SamlSettingsIdP{
			EntityID: samlString(providerSettings, "entity_id"),
			SingleSignOnService: SamlSettingsEndpoint{
				URL:     samlString(providerSettings, "sso_url"),
				Binding: saml.HTTPRedirectBinding,
			},
			X509CertMulti: SamlSettingsX509CertMulti{
				Signing: idpCertBodies(provider),
			},
		}
		if sloURL := samlString(providerSettings, "slo_url"); sloURL != "" {
			slo := SamlSettingsIdPSlo{
				URL:     sloURL,
				Binding: saml.HTTPRedirectBinding,
			}
			if responseURL := samlString(providerSettings, "slo_response_url"); responseURL != "" {
				slo.ResponseURL = &responseURL
			}
			idp.SingleLogoutService = &slo
		}
		settings.IdP = &idp
	}

	return settings
}

// Settings is the Go port of SamlService::settings: the crewjam/saml
// ServiceProvider for this provider on this host, configured from the provider
// row. It refuses an unconfigured provider with the fixed misconfigured reason,
// the Go counterpart of the PHP catching every Throwable from new Settings.
func Settings(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext, nextKey bool, spOnly bool) (*saml.ServiceProvider, error) {
	if !spOnly {
		if err := AssertConfigured(provider); err != nil {
			return nil, err
		}
	}

	settings := SettingsArray(provider, samlCtx, nextKey, spOnly)
	sp, err := buildServiceProvider(ctx, provider, settings, nextKey, spOnly)
	if err != nil {
		return nil, NewSamlException(SamlMisconfigured)
	}

	return sp, nil
}

// AssertConfigured is the Go port of SamlService::assertConfigured: a provider
// is configured when it is a SAML provider with an IdP entity id and SSO URL,
// at least one trusted IdP certificate and an SP key pair.
func AssertConfigured(provider *IdentityProvider) error {
	saml := providerSaml(provider)
	if provider.Protocol != ProtocolSAML ||
		samlString(saml, "entity_id") == "" ||
		samlString(saml, "sso_url") == "" ||
		len(idpCertBodies(provider)) == 0 ||
		(provider.SAMLSPKey == nil || provider.SAMLSPKey.Value == "") ||
		(provider.SAMLSPCert == nil || *provider.SAMLSPCert == "") {
		return NewSamlException(SamlMisconfigured)
	}

	return nil
}

// buildServiceProvider assembles the crewjam/saml ServiceProvider from the
// settings and the provider row. It is the Go counterpart of the onelogin
// Settings object the PHP hands to Auth, AuthnRequest and Response.
func buildServiceProvider(ctx context.Context, provider *IdentityProvider, settings SamlSettings, nextKey bool, spOnly bool) (*saml.ServiceProvider, error) {
	cfg := ConfigFrom(ctx).SAML

	keyPEM := settings.SP.PrivateKey
	certPEM := settings.SP.X509Cert

	key, err := parsePrivateKeyPEM(keyPEM)
	if err != nil {
		return nil, err
	}
	cert, err := parseCertificatePEM(certPEM)
	if err != nil {
		return nil, err
	}

	metadataURL, err := url.Parse(settings.SP.EntityID)
	if err != nil {
		return nil, err
	}
	acsURL, err := url.Parse(settings.SP.AssertionConsumerService.URL)
	if err != nil {
		return nil, err
	}
	sloURL, err := url.Parse(settings.SP.SingleLogoutService.URL)
	if err != nil {
		return nil, err
	}

	sp := &saml.ServiceProvider{
		EntityID:          settings.SP.EntityID,
		Key:               key,
		Certificate:       cert,
		MetadataURL:       *metadataURL,
		AcsURL:            *acsURL,
		SloURL:            *sloURL,
		AuthnNameIDFormat: saml.NameIDFormat(settings.SP.NameIDFormat),
		SignatureMethod:   rsaSHA256Signature,
		MaxClockSkew:      cfg.ClockSkew,
		MaxIssueDelay:     cfg.MaxAge,

		// The SP metadata carries the single logout service the way the PHP
		// settings do (SamlService.php: sp.singleLogoutService,
		// Constants::BINDING_HTTP_REDIRECT): crewjam/saml publishes an SLO
		// endpoint per entry of LogoutBindings, and the redirect binding is
		// the one the PHP configures and the one HandleLogout answers.
		LogoutBindings: []string{saml.HTTPRedirectBinding},

		// The SP key signs and the metadata publishes it for signing only;
		// the encryption key is the same key kept in its own field, so the
		// encryption KeyDescriptor appears only when the provider wants
		// encrypted assertions (security.wantAssertionsEncrypted below) and
		// an IdP never starts encrypting by itself. crewjam/saml decrypts with
		// EncryptionKey first, then DecryptionKeys, which is the PHP
		// openResponse order (the current key, then the next one).
		KeyOnlySigns: true,
		EncryptionKey: key,
	}

	// The encryption certificate is advertised only when the provider wants
	// encrypted assertions, the Go counterpart of the PHP metadata's
	// conditional encryption KeyDescriptor.
	if settings.Security.WantAssertionsEncrypted {
		sp.EncryptionCertificate = cert
	}

	// Key rotation: an assertion the IdP encrypted to the prepared next key
	// opens with that key. The PHP openResponse tries the current key first and
	// the next key second; crewjam/saml tries EncryptionKey first and
	// DecryptionKeys after, so the next key goes there.
	if !nextKey && provider.SAMLSPNextKey != nil && provider.SAMLSPNextKey.Value != "" {
		if next, err := parsePrivateKeyPEM(provider.SAMLSPNextKey.Value); err == nil {
			sp.DecryptionKeys = []*rsa.PrivateKey{next}
		}
	}

	if !spOnly {
		sp.IDPMetadata = buildIdPMetadata(settings)
	}

	return sp, nil
}

// buildIdPMetadata assembles the crewjam/saml EntityDescriptor for the identity
// provider from the settings, the Go counterpart of the onelogin idp settings
// section. It carries the IdP entity id, its SSO and SLO endpoints and the
// trusted signing certificates.
func buildIdPMetadata(settings SamlSettings) *saml.EntityDescriptor {
	if settings.IdP == nil {
		return nil
	}
	idp := settings.IdP

	var keyDescriptors []saml.KeyDescriptor
	for _, body := range idp.X509CertMulti.Signing {
		keyDescriptors = append(keyDescriptors, saml.KeyDescriptor{
			Use: "signing",
			KeyInfo: saml.KeyInfo{
				X509Data: saml.X509Data{
					X509Certificates: []saml.X509Certificate{
						{Data: body},
					},
				},
			},
		})
	}

	desc := saml.IDPSSODescriptor{
		SSODescriptor: saml.SSODescriptor{
			RoleDescriptor: saml.RoleDescriptor{
				ProtocolSupportEnumeration: "urn:oasis:names:tc:SAML:2.0:protocol",
				KeyDescriptors:             keyDescriptors,
			},
		},
		SingleSignOnServices: []saml.Endpoint{
			{Binding: idp.SingleSignOnService.Binding, Location: idp.SingleSignOnService.URL},
		},
	}
	if idp.SingleLogoutService != nil {
		desc.SingleLogoutServices = []saml.Endpoint{
			{Binding: idp.SingleLogoutService.Binding, Location: idp.SingleLogoutService.URL},
		}
	}

	return &saml.EntityDescriptor{
		EntityID:          idp.EntityID,
		IDPSSODescriptors: []saml.IDPSSODescriptor{desc},
	}
}

// MetadataXml is the Go port of SamlService::metadataXml: the SP metadata an
// administrator gives the IdP — entity id, ACS and SLO endpoints, the current
// certificate and, when one is prepared, the next one.
func MetadataXml(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext) (string, error) {
	sp, err := Settings(ctx, provider, samlCtx, false, true)
	if err != nil {
		return "", err
	}

	metadata := sp.Metadata()

	// The prepared next certificate is published next to the current one, the
	// Go counterpart of the PHP metadata's x509certNew KeyDescriptor: an IdP
	// can start encrypting to the next key before the rotation completes.
	if provider.SAMLSPNextCert != nil && *provider.SAMLSPNextCert != "" {
		if next, err := parseCertificatePEM(*provider.SAMLSPNextCert); err == nil {
			for i := range metadata.SPSSODescriptors {
				rd := &metadata.SPSSODescriptors[i].RoleDescriptor
				rd.KeyDescriptors = append(rd.KeyDescriptors, saml.KeyDescriptor{
					Use: "signing",
					KeyInfo: saml.KeyInfo{
						X509Data: saml.X509Data{
							X509Certificates: []saml.X509Certificate{
								{Data: base64.StdEncoding.EncodeToString(next.Raw)},
							},
						},
					},
				})
			}
		}
	}

	body, err := xml.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return "", NewSamlException(SamlMisconfigured)
	}

	return `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + string(body), nil
}

// BeginLoginResult is the Go port of the SamlService::beginLogin return array:
// the AuthnRequest id (needed before the login state exists, the state stores
// it) and the redirect builder (the redirect needs the state as RelayState,
// hence the two steps).
type BeginLoginResult struct {
	// ID is the AuthnRequest id.
	ID string
	// Redirect builds the IdP redirect URL for a login state carried as the
	// RelayState.
	Redirect func(relayState string) (string, error)
}

// BeginLogin is the Go port of SamlService::beginLogin: it prepares a signed
// AuthnRequest for the HTTP-Redirect binding.
func BeginLogin(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext) (BeginLoginResult, error) {
	sp, err := Settings(ctx, provider, samlCtx, false, false)
	if err != nil {
		return BeginLoginResult{}, err
	}

	idpURL := sp.GetSSOBindingLocation(saml.HTTPRedirectBinding)
	request, err := sp.MakeAuthenticationRequest(idpURL, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		return BeginLoginResult{}, NewSamlException(SamlMisconfigured)
	}

	return BeginLoginResult{
		ID: request.ID,
		Redirect: func(relayState string) (string, error) {
			target, err := request.Redirect(relayState, sp)
			if err != nil {
				return "", NewSamlException(SamlMisconfigured)
			}

			return target.String(), nil
		},
	}, nil
}

// ValidateResponse is the Go port of SamlService::validateResponse: it
// validates the response the browser posted to the ACS and returns what it says
// about the person who signed in. It refuses with a fixed reason code.
func ValidateResponse(ctx context.Context, provider *IdentityProvider, samlCtx *SamlContext, encoded *string, requestID string) (*SamlAssertion, error) {
	xml, err := SamlDecode(ctx, encoded, false)
	if err != nil {
		return nil, err
	}
	if err := AssertConfigured(provider); err != nil {
		return nil, err
	}

	saml := providerSaml(provider)
	allowSha1 := samlBool(saml, "allow_sha1")
	acsURL := samlCtx.AcURL(provider.Slug)
	entityID := samlCtx.MetadataURL(provider.Slug)

	received, err := SamlLoad(xml)
	if err != nil {
		return nil, err
	}
	if err := SamlAssertEncryptionAlgorithms(received); err != nil {
		return nil, err
	}

	sp, err := Settings(ctx, provider, samlCtx, false, false)
	if err != nil {
		return nil, err
	}

	usedSha1, err := SamlAssertAlgorithms(received, allowSha1)
	if err != nil {
		return nil, err
	}
	if err := SamlAssertNoCommentsInValues(received); err != nil {
		return nil, err
	}

	currentURL, err := url.Parse(samlCtx.Origin() + samlCtx.Path(provider.Slug, "acs"))
	if err != nil {
		return nil, NewSamlException(SamlInvalid)
	}

	assertion, err := sp.ParseXMLResponse([]byte(xml), []string{requestID}, *currentURL)
	if err != nil {
		return nil, NewSamlException(ReasonFor(err))
	}

	if err := assertStrict(ctx, received, assertion, provider, acsURL, entityID, requestID); err != nil {
		return nil, err
	}

	nameID := ""
	nameIDFormat := ""
	if assertion.Subject != nil && assertion.Subject.NameID != nil {
		nameID = strings.TrimSpace(assertion.Subject.NameID.Value)
		nameIDFormat = assertion.Subject.NameID.Format
	}
	assertionID := strings.TrimSpace(assertion.ID)

	attributes := map[string][]string{}
	for _, statement := range assertion.AttributeStatements {
		for _, attribute := range statement.Attributes {
			values := make([]string, 0, len(attribute.Values))
			for _, value := range attribute.Values {
				values = append(values, value.Value)
			}
			attributes[attribute.Name] = values
		}
	}

	var sessionIndex *string
	if len(assertion.AuthnStatements) > 0 && assertion.AuthnStatements[0].SessionIndex != "" {
		index := assertion.AuthnStatements[0].SessionIndex
		sessionIndex = &index
	}
	var format *string
	if nameIDFormat != "" {
		format = &nameIDFormat
	}

	if nameID == "" || len(nameID) > 512 {
		return nil, NewSamlException(SamlNoNameID)
	}
	if assertionID == "" {
		return nil, NewSamlException(SamlInvalid)
	}

	cfg := ConfigFrom(ctx).SAML
	issued := assertion.IssueInstant.Unix()
	expires := issued + int64(cfg.MaxAge.Seconds())
	if assertion.Conditions != nil && !assertion.Conditions.NotOnOrAfter.IsZero() {
		if notOnOrAfter := assertion.Conditions.NotOnOrAfter.Unix(); notOnOrAfter < expires {
			expires = notOnOrAfter
		}
	}
	expires += int64(cfg.ClockSkew.Seconds())

	if err := Remember(ctx, provider, "assertion:"+assertionID, expires); err != nil {
		return nil, err
	}

	return &SamlAssertion{
		NameID:       nameID,
		NameIDFormat: format,
		SessionIndex: sessionIndex,
		Attributes:   attributes,
		AssertionID:  assertionID,
		ExpiresAt:    expires,
		UsedSha1:     usedSha1,
	}, nil
}

// assertStrict is the Go port of SamlService::assertStrict: what the library
// accepts loosely. Destination and Recipient must be our ACS URL exactly (the
// library compares prefixes and substrings), Audience must be present and name
// this SP in every restriction, the assertion must come from the IdP and be
// fresh. The response-level checks run on the document as received; the
// assertion-level checks run on the assertion the library decrypted, so they
// hold for an encrypted assertion too.
func assertStrict(ctx context.Context, received *etree.Document, assertion *saml.Assertion, provider *IdentityProvider, acsURL string, entityID string, requestID string) error {
	cfg := ConfigFrom(ctx).SAML
	skew := cfg.ClockSkew
	maxAge := cfg.MaxAge
	now := time.Now()

	root := received.Root()

	// an element anywhere that reuses the id of the signed one is how a
	// signature gets pointed at the wrong element
	ids := []string{}
	collectIDAttributes(root, &ids)
	seen := map[string]bool{}
	unique := 0
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique++
		}
	}
	if len(ids) != unique {
		return NewSamlException(SamlSignatureStructure)
	}

	if strings.TrimSpace(root.SelectAttrValue("Destination", "")) != acsURL {
		return NewSamlException(SamlDestination)
	}

	// exactly one assertion: a plain one or an encrypted one, not several.
	// EncryptedAssertion lives in the SAML assertion namespace, not the
	// XML-encryption namespace (crewjam/saml and both fakes agree).
	assertionCount := len(findByNamespace(root, samlNS, "Assertion")) +
		len(findByNamespace(root, samlNS, "EncryptedAssertion"))
	if assertionCount != 1 {
		return NewSamlException(SamlAssertionCount)
	}

	// the provider may require the assertion to arrive encrypted: a plain
	// assertion is then refused. The PHP library raises NO_ENCRYPTED_ASSERTION
	// during parsing and reasonFor maps it to encryption_required; crewjam/saml
	// returns the plain assertion without complaint, so the port checks it here
	// on the document as received (deviations.md).
	if samlBool(providerSaml(provider), "want_encrypted_assertions") &&
		len(findByNamespace(root, samlNS, "EncryptedAssertion")) == 0 {
		return NewSamlException(SamlEncryptionRequired)
	}

	idpEntity := samlString(providerSaml(provider), "entity_id")

	// the response-level Issuer, when present, must be the IdP
	if responseIssuer := directChild(root, samlNS, "Issuer"); responseIssuer != nil {
		if strings.TrimSpace(responseIssuer.Text()) != idpEntity {
			return NewSamlException(SamlIssuer)
		}
	}

	// the assertion must come from the IdP
	if strings.TrimSpace(assertion.Issuer.Value) != idpEntity {
		return NewSamlException(SamlIssuer)
	}

	// every Audience restriction must name this SP
	if assertion.Conditions == nil || len(assertion.Conditions.AudienceRestrictions) == 0 {
		return NewSamlException(SamlAudience)
	}
	for _, restriction := range assertion.Conditions.AudienceRestrictions {
		found := false
		for _, audience := range restriction.AllAudiences() {
			if strings.TrimSpace(audience.Value) == entityID {
				found = true

				break
			}
		}
		if !found {
			return NewSamlException(SamlAudience)
		}
	}

	// a bearer SubjectConfirmation must address our ACS URL, answer our
	// request and be within its validity window
	confirmed := false
	if assertion.Subject != nil {
		for _, confirmation := range assertion.Subject.SubjectConfirmations {
			if confirmation.Method != subjectConfirmationBearer {
				continue
			}
			data := confirmation.SubjectConfirmationData
			if data == nil || data.Recipient != acsURL {
				continue
			}
			if data.InResponseTo != "" && data.InResponseTo != requestID {
				continue
			}
			if !data.NotBefore.IsZero() && data.NotBefore.After(now.Add(skew)) {
				continue
			}
			if data.NotOnOrAfter.IsZero() || !data.NotOnOrAfter.Add(skew).After(now) {
				continue
			}
			confirmed = true

			break
		}
	}
	if !confirmed {
		return NewSamlException(SamlRecipient)
	}

	// the assertion must be fresh
	issued := assertion.IssueInstant
	if issued.IsZero() {
		return NewSamlException(SamlInvalid)
	}
	if issued.After(now.Add(skew)) {
		return NewSamlException(SamlNotYetValid)
	}
	if issued.Add(maxAge + skew).Before(now) {
		return NewSamlException(SamlTooOld)
	}

	return nil
}

// collectIDAttributes appends the value of every ID attribute in the tree to
// ids, the Go counterpart of the PHP //@ID query.
func collectIDAttributes(el *etree.Element, ids *[]string) {
	if el == nil {
		return
	}
	if id := el.SelectAttrValue("ID", ""); id != "" {
		*ids = append(*ids, id)
	}
	for _, child := range el.ChildElements() {
		collectIDAttributes(child, ids)
	}
}

// Remember is the Go port of SamlService::remember: it records an id as used;
// a second use is a replay. A savepoint when a transaction is open: a unique
// violation must not poison the caller's transaction.
func Remember(ctx context.Context, provider *IdentityProvider, id string, expiresAt int64) error {
	expires := expiresAt
	if floor := time.Now().Unix() + 60; expires < floor {
		expires = floor
	}

	sum := sha256.Sum256([]byte(id))
	row := SamlReplay{
		ProviderID: provider.ID,
		IDHash:     hex.EncodeToString(sum[:]),
		ExpiresAt:  time.Unix(expires, 0).UTC(),
	}

	err := db.Transaction(ctx, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return NewSamlException(SamlReplayed)
		}

		return err
	}

	return nil
}

// PruneReplays is the Go port of SamlService::pruneReplays: it deletes replay
// records that can no longer matter.
func PruneReplays(ctx context.Context) (int64, error) {
	cutoff := time.Now().Add(-time.Hour)

	return model.Query[SamlReplay]().
		WhereLt("expires_at", cutoff).
		Delete(ctx)
}

// Url is the Go port of SamlService::url: it appends a query string to an
// endpoint, the Go counterpart of http_build_query with RFC 1738 encoding.
func Url(endpoint string, parameters map[string]string) string {
	values := url.Values{}
	for key, value := range parameters {
		values.Set(key, value)
	}

	separator := "?"
	if strings.Contains(endpoint, "?") {
		separator = "&"
	}

	return endpoint + separator + values.Encode()
}

// ReasonFor is the Go port of SamlService::reasonFor: it maps the library's
// validation error to one of our fixed reason codes. The crewjam/saml errors
// carry typed sentinels (errors.go), matched with errors.Is.
func ReasonFor(err error) string {
	if err == nil {
		return SamlInvalid
	}

	var badStatus saml.ErrBadStatus
	switch {
	case errors.As(err, &badStatus):
		return SamlNotSuccess
	case errors.Is(err, saml.ErrInvalidSignature):
		return SamlSignatureInvalid
	case errors.Is(err, saml.ErrUntrustedCertificate):
		return SamlSignatureInvalid
	case errors.Is(err, saml.ErrCertificateNotValidNow):
		return SamlSignatureInvalid
	case errors.Is(err, saml.ErrMalformedMessage):
		return SamlInvalidXML
	case errors.Is(err, saml.ErrExpired):
		return SamlExpired
	case errors.Is(err, saml.ErrNotYetValid):
		return SamlNotYetValid
	case errors.Is(err, saml.ErrIssuerMismatch):
		return SamlIssuer
	case errors.Is(err, saml.ErrDestinationMismatch):
		return SamlDestination
	case errors.Is(err, saml.ErrRequestIDMismatch):
		return SamlInResponseTo
	case errors.Is(err, saml.ErrAudienceMismatch):
		return SamlAudience
	case errors.Is(err, saml.ErrDecryptionFailed):
		return SamlDecryptionFailed
	case errors.Is(err, saml.ErrMissingElement):
		return SamlInvalid
	default:
		return SamlInvalid
	}
}

// providerSaml answers the provider's SAML settings as a map, the Go
// counterpart of (array) $provider->saml.
func providerSaml(provider *IdentityProvider) map[string]any {
	if provider.SAML == nil {
		return map[string]any{}
	}

	return provider.SAML.V
}

// samlString answers a string setting, the Go counterpart of
// (string) ($saml['key'] ?? ”).
func samlString(saml map[string]any, key string) string {
	if value, ok := saml[key].(string); ok {
		return value
	}

	return ""
}

// samlBool answers a boolean setting, the Go counterpart of
// (bool) ($saml['key'] ?? false).
func samlBool(saml map[string]any, key string) bool {
	if value, ok := saml[key].(bool); ok {
		return value
	}

	return false
}

// idpCertBodies answers the base64 bodies of the provider's trusted IdP
// certificates, the Go counterpart of
// array_map(fn (array $c) => (string) $c['pem'], $provider->saml_idp_certs).
func idpCertBodies(provider *IdentityProvider) []string {
	if provider.SAMLIDPCerts == nil {
		return nil
	}

	bodies := make([]string, 0, len(provider.SAMLIDPCerts.V))
	for _, cert := range provider.SAMLIDPCerts.V {
		if pem, ok := cert["pem"].(string); ok {
			bodies = append(bodies, pem)
		}
	}

	return bodies
}
