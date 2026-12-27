package identity

import (
	"context"
	"crypto/rsa"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"

	"app/core"
)

// This file ports Ulams\Identity\Services\Saml\IdpMetadata: reading an identity
// provider's SAML metadata, fetched over the core SafeHttp client (https only,
// public addresses, size limit) or uploaded, parsed and reduced to what a login
// needs. The PHP side parses with onelogin/php-saml's IdPMetadataParser; the Go
// port parses with crewjam/saml's samlsp parser and reduces the EntityDescriptor
// the same way.

// IdpCert is one certificate the way it is stored: the base64 body, the
// SHA-256 fingerprint and the validity, the Go counterpart of the PHP
// IdpMetadata::certificate return array.
type IdpCert struct {
	// PEM is the base64 body of the certificate, without header and footer.
	PEM string
	// Fingerprint is the lower-case SHA-256 of the DER bytes.
	Fingerprint string
	// NotBefore is the start of the validity, ISO 8601, or nil.
	NotBefore *string
	// NotAfter is the end of the validity, ISO 8601, or nil.
	NotAfter *string
}

// IdPMetadataInfo is an identity provider's SAML metadata reduced to what a
// login needs, the Go counterpart of the PHP IdpMetadata::parse return array.
type IdPMetadataInfo struct {
	// EntityID is the IdP's entity id.
	EntityID string
	// SSOURL is the IdP's single sign-on URL (HTTP-Redirect binding).
	SSOURL string
	// SLOURL is the IdP's single logout URL, or nil.
	SLOURL *string
	// SLOResponseURL is the IdP's single logout response URL, or nil.
	SLOResponseURL *string
	// NameIDFormat is the NameID format the IdP accepts, or nil.
	NameIDFormat *string
	// Certs are the IdP's signing certificates.
	Certs []IdpCert
}

// ParseIdPMetadata is the Go port of IdpMetadata::parse: it reads an identity
// provider's SAML metadata — entity id, endpoints, NameID format and
// certificates — and refuses a document that is too large, carries a DOCTYPE,
// names no entity id or SSO URL, or carries no usable certificate.
func ParseIdPMetadata(ctx context.Context, xml string, entityId *string) (*IdPMetadataInfo, error) {
	cfg := ConfigFrom(ctx)
	if len(xml) > cfg.SAML.MetadataMaxBytes {
		return nil, NewSamlException(SamlMetadataInvalid)
	}
	if err := SamlAssertNoDoctype(xml); err != nil {
		return nil, NewSamlException(SamlMetadataInvalid)
	}

	id := ""
	if entityId != nil && !strings.Contains(*entityId, "\"") {
		id = *entityId
	}

	var (
		ed  *saml.EntityDescriptor
		err error
	)
	if id != "" {
		ed, err = samlsp.ParseMetadataByEntityID([]byte(xml), id)
	} else {
		ed, err = samlsp.ParseMetadata([]byte(xml))
	}
	if err != nil {
		return nil, NewSamlException(SamlMetadataInvalid)
	}

	if len(ed.IDPSSODescriptors) == 0 {
		return nil, NewSamlException(SamlMetadataInvalid)
	}
	desc := ed.IDPSSODescriptors[0]

	entity := strings.TrimSpace(ed.EntityID)
	sso := ""
	for _, endpoint := range desc.SingleSignOnServices {
		if endpoint.Binding == saml.HTTPRedirectBinding {
			sso = strings.TrimSpace(endpoint.Location)

			break
		}
	}
	if entity == "" || sso == "" {
		return nil, NewSamlException(SamlMetadataInvalid)
	}

	var sloURL, sloResponseURL *string
	for _, endpoint := range desc.SingleLogoutServices {
		if endpoint.Binding == saml.HTTPRedirectBinding {
			if location := strings.TrimSpace(endpoint.Location); location != "" {
				sloURL = &location
			}
			if response := strings.TrimSpace(endpoint.ResponseLocation); response != "" {
				sloResponseURL = &response
			}

			break
		}
	}

	var nameIDFormat *string
	if len(desc.NameIDFormats) > 0 {
		format := string(desc.NameIDFormats[0])
		nameIDFormat = &format
	}

	// the signing certificates, deduplicated by fingerprint the way the PHP
	// keys the certificate list by fingerprint
	certs := []IdpCert{}
	seen := map[string]bool{}
	for _, kd := range desc.KeyDescriptors {
		if kd.Use != "" && kd.Use != "signing" {
			continue
		}
		for _, x509 := range kd.KeyInfo.X509Data.X509Certificates {
			cert, err := IdpCertificate(x509.Data)
			if err != nil {
				return nil, err
			}
			if seen[cert.Fingerprint] {
				continue
			}
			seen[cert.Fingerprint] = true
			certs = append(certs, cert)
		}
	}
	if len(certs) == 0 {
		return nil, NewSamlException(SamlMetadataInvalid)
	}

	return &IdPMetadataInfo{
		EntityID:       entity,
		SSOURL:         sso,
		SLOURL:         sloURL,
		SLOResponseURL: sloResponseURL,
		NameIDFormat:   nameIDFormat,
		Certs:          certs,
	}, nil
}

// IdpCertificate is the Go port of IdpMetadata::certificate: a certificate the
// way it is stored — base64 body, SHA-256 fingerprint, validity. It refuses
// what is not an X.509 certificate or carries a weak key (RSA below 2048 bits).
func IdpCertificate(pemOrBody string) (IdpCert, error) {
	body := SamlCertBody(pemOrBody)
	if body == "" {
		return IdpCert{}, NewSamlException(SamlCertificateInvalid)
	}

	cert, err := parseCertificatePEM(pemOrBody)
	if err != nil {
		return IdpCert{}, NewSamlException(SamlCertificateInvalid)
	}

	if rsaKey, ok := cert.PublicKey.(*rsa.PublicKey); ok && rsaKey.N.BitLen() < 2048 {
		return IdpCert{}, NewSamlException(SamlCertificateWeak)
	}

	notBefore := formatGMT(cert.NotBefore)
	notAfter := formatGMT(cert.NotAfter)

	return IdpCert{
		PEM:         body,
		Fingerprint: SamlFingerprint(body),
		NotBefore:   &notBefore,
		NotAfter:    &notAfter,
	}, nil
}

// formatGMT renders a certificate validity time the way the PHP gmdate('c')
// does: ISO 8601 in UTC with a +00:00 offset.
func formatGMT(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05-07:00")
}

// samlHttpClientFactory returns the client FetchIdPMetadata uses; tests replace
// it to answer without a network. The Go counterpart of the PHP
// identity.http_handler container binding.
var samlHttpClientFactory = func(ctx context.Context) *http.Client {
	cfg := ConfigFrom(ctx)

	return core.Client(core.SafeHTTPOptions{
		AllowInsecure: cfg.AllowInsecureURLs,
		MaxRedirects:  3,
		MaxBytes:      cfg.SAML.MetadataMaxBytes,
		Timeout:       cfg.SAML.Timeout,
		Label:         "identity provider metadata URLs",
		Exception: func(message string) error {
			return NewSamlException(SamlMetadataUnreachable)
		},
	})
}

// SetSamlHttpClientFactory replaces the client FetchIdPMetadata uses, or nil
// restores the default.
func SetSamlHttpClientFactory(factory func(ctx context.Context) *http.Client) {
	if factory == nil {
		samlHttpClientFactory = func(ctx context.Context) *http.Client {
			cfg := ConfigFrom(ctx)

			return core.Client(core.SafeHTTPOptions{
				AllowInsecure: cfg.AllowInsecureURLs,
				MaxRedirects:  3,
				MaxBytes:      cfg.SAML.MetadataMaxBytes,
				Timeout:       cfg.SAML.Timeout,
				Label:         "identity provider metadata URLs",
				Exception: func(message string) error {
					return NewSamlException(SamlMetadataUnreachable)
				},
			})
		}

		return
	}
	samlHttpClientFactory = factory
}

// FetchIdPMetadata is the Go port of IdpMetadata::fetch: it reads an IdP
// metadata document over the safe HTTP client. Only https (or http when the
// deployment allows insecure URLs) is accepted, and only a 200 answer.
func FetchIdPMetadata(ctx context.Context, rawURL string) (string, error) {
	cfg := ConfigFrom(ctx)

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", NewSamlException(SamlMetadataUnreachable)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && !(scheme == "http" && cfg.AllowInsecureURLs) {
		return "", NewSamlException(SamlMetadataUnreachable)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", NewSamlException(SamlMetadataUnreachable)
	}
	req.Header.Set("Accept", "application/samlmetadata+xml, application/xml, text/xml")

	resp, err := samlHttpClientFactory(ctx).Do(req)
	if err != nil {
		return "", NewSamlException(SamlMetadataUnreachable)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", NewSamlException(SamlMetadataUnreachable)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", NewSamlException(SamlMetadataUnreachable)
	}

	return string(body), nil
}