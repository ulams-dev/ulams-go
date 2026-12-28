package identitytest

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
)

// This file holds the small key helpers the fake identity providers share:
// the PEM and DER conversions the PHP side gets from openssl.

// marshalPKCS1 answers the PKCS#1 DER of an RSA private key, the bytes
// openssl_pkey_export writes inside an "RSA PRIVATE KEY" PEM block.
func marshalPKCS1(key *rsa.PrivateKey) []byte {
	return x509.MarshalPKCS1PrivateKey(key)
}

// marshalPKIX answers the SubjectPublicKeyInfo DER of a public key.
func marshalPKIX(key interface{}) ([]byte, error) {
	return x509.MarshalPKIXPublicKey(key)
}

// marshalEC answers the PKCS#8 DER of an EC private key. The standard
// library has no SEC1 exporter; the PKCS#8 form parses back through
// parsePrivateKeyPEM just the same.
func marshalEC(key *ecdsa.PrivateKey) []byte {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		panic(fmt.Sprintf("marshalling the EC private key: %v", err))
	}

	return der
}

// parsePrivateKeyPEM parses a PEM private key, the PKCS#1 ("RSA PRIVATE KEY")
// the house pattern writes first, then the PKCS#8 ("PRIVATE KEY") and the SEC1
// ("EC PRIVATE KEY") forms.
func parsePrivateKeyPEM(keyPEM string) (interface{}, error) {
	block, _ := pem.Decode([]byte(keyPEM))
	if block == nil {
		return nil, fmt.Errorf("the private key is not a PEM block")
	}

	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}

	if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return key, nil
	}

	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the private key is not a supported PEM key: %w", err)
	}

	return parsed, nil
}

// requireRSA asserts the key is an RSA key and answers it.
func requireRSA(key interface{}, kid string) *rsa.PrivateKey {
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		panic(fmt.Sprintf("the fake idp key %s is not an RSA key", kid))
	}

	return rsaKey
}

// requireEC asserts the key is an EC key and answers it.
func requireEC(key interface{}, kid string) *ecdsa.PrivateKey {
	ecKey, ok := key.(*ecdsa.PrivateKey)
	if !ok {
		panic(fmt.Sprintf("the fake idp key %s is not an EC key", kid))
	}

	return ecKey
}