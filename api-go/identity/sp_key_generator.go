package identity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"time"
)

// This file ports Ulams\Identity\Services\Saml\SpKeyGenerator: the key pair a
// provider's service provider side signs requests with and decrypts assertions
// with (plan 4.2). IdPs pin the certificate from the metadata, not a CA chain,
// so a self-signed certificate is the norm.

// SpKeyPair is a generated service provider key pair: the PEM private key and
// the PEM self-signed certificate, the Go counterpart of the PHP
// SpKeyGenerator::generate return array.
type SpKeyPair struct {
	// Key is the PEM private key.
	Key string
	// Cert is the PEM self-signed certificate.
	Cert string
}

// spKeyPairGenerator is the function the provider service calls to generate a
// provider's service provider key pair. The PHP test suite binds a fake
// SpKeyGenerator to the container that answers pre-generated pairs; the Go
// tests replace this variable through SetSpKeyPairGenerator (deviations.md).
var spKeyPairGenerator = GenerateSpKeyPair

// SetSpKeyPairGenerator replaces the generator the provider service calls, or
// nil restores the default. The Go counterpart of the PHP TestCase binding a
// fake SpKeyGenerator to the container.
func SetSpKeyPairGenerator(fn func(ctx context.Context, commonName string) (SpKeyPair, error)) {
	if fn == nil {
		spKeyPairGenerator = GenerateSpKeyPair

		return
	}

	spKeyPairGenerator = fn
}

// GenerateSpKeyPair is the Go port of SpKeyGenerator::generate: an RSA key pair
// of the configured size and a self-signed certificate valid for the configured
// number of years. The common name is truncated to 64 characters, the PHP
// mb_substr.
func GenerateSpKeyPair(ctx context.Context, commonName string) (SpKeyPair, error) {
	cfg := ConfigFrom(ctx).SAML

	privateKey, err := rsa.GenerateKey(rand.Reader, cfg.SPKeyBits)
	if err != nil {
		return SpKeyPair{}, fmt.Errorf("could not generate the SAML service provider key: %w", err)
	}

	name := commonName
	if runes := []rune(name); len(runes) > 64 {
		name = string(runes[:64])
	}

	now := time.Now()
	template := x509.Certificate{
		SerialNumber: big.NewInt(0),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Duration(cfg.SPCertYears) * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
		IsCA:         true,
	}
	if serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 63)); err == nil {
		template.SerialNumber = serial
	}

	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		return SpKeyPair{}, fmt.Errorf("could not create the SAML service provider certificate: %w", err)
	}

	return SpKeyPair{
		Key: string(pem.EncodeToMemory(&pem.Block{
			Type:  "RSA PRIVATE KEY",
			Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
		})),
		Cert: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
	}, nil
}

// parsePrivateKeyPEM parses a PEM private key, the PKCS#1 ("RSA PRIVATE KEY")
// the house pattern and openssl_pkey_export write first, then the PKCS#8
// ("PRIVATE KEY") some IdPs and older exports carry.
func parsePrivateKeyPEM(keyPEM string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(keyPEM))
	if block == nil {
		return nil, fmt.Errorf("the SAML service provider private key is not a PEM block")
	}

	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}

	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the SAML service provider private key is not a supported PEM key: %w", err)
	}

	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("the SAML service provider private key is not an RSA key")
	}

	return key, nil
}

// parseCertificatePEM parses an X.509 certificate from a PEM block or a bare
// base64 body, the way IdpMetadata::certificate accepts either: the body is
// normalised to base64 and decoded to DER.
func parseCertificatePEM(pemOrBody string) (*x509.Certificate, error) {
	der, err := base64.StdEncoding.DecodeString(SamlCertBody(pemOrBody))
	if err != nil {
		return nil, fmt.Errorf("the certificate is not valid base64: %w", err)
	}

	return x509.ParseCertificate(der)
}