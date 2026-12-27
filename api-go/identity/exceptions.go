package identity

// This file ports the identity package's three exception types
// (api/packages/identity/src/Exceptions/): the failures the single sign-on
// flows raise. Each carries a fixed reason code for the audit log and the
// tests — never text from the message itself, which an attacker controls —
// and the message never carries tokens, codes or response bodies. The
// handlers map the reason to an HTTP status; the exceptions themselves
// carry no status.

// The OIDC failure reasons, the Ulams\Identity\Exceptions\OidcException
// constants: an OpenID Connect step that failed.
const (
	OidcDiscoveryFailed      = "discovery_failed"
	OidcIssuerMismatch       = "issuer_mismatch"
	OidcInsecureEndpoint     = "insecure_endpoint"
	OidcTokenRequestFailed   = "token_request_failed"
	OidcNoIDToken            = "no_id_token"
	OidcJwksFailed           = "jwks_failed"
	OidcBadAlgorithm         = "bad_algorithm"
	OidcUnknownKey           = "unknown_key"
	OidcBadSignature         = "bad_signature"
	OidcExpired              = "expired"
	OidcNotYetValid          = "not_yet_valid"
	OidcWrongIssuer          = "wrong_issuer"
	OidcWrongAudience        = "wrong_audience"
	OidcWrongAuthorizedParty = "wrong_authorized_party"
	OidcNonceMismatch        = "nonce_mismatch"
	OidcMissingClaim         = "missing_claim"
	OidcMalformed            = "malformed_token"
	OidcUserinfoFailed       = "userinfo_failed"
	OidcSubjectMismatch      = "subject_mismatch"
)

// OidcException is the Go port of Ulams\Identity\Exceptions\OidcException:
// an OpenID Connect step that failed. The Reason is a code for the audit
// log and the tests; the message never carries tokens, codes or response
// bodies, and the browser only ever sees a coarse reason.
type OidcException struct {
	// Reason is the fixed failure code, one of the Oidc* constants.
	Reason string

	previous error
}

// NewOidcException builds the exception for a reason, carrying the error
// that caused it when there is one (the PHP $previous).
func NewOidcException(reason string, previous error) *OidcException {
	return &OidcException{Reason: reason, previous: previous}
}

// Error implements the error interface with the PHP message.
func (e *OidcException) Error() string {
	return "OpenID Connect step failed: " + e.Reason
}

// Unwrap exposes the previous error, the PHP getPrevious.
func (e *OidcException) Unwrap() error {
	return e.previous
}

// The SAML refusal reasons, the Ulams\Identity\Exceptions\SamlException
// constants: a SAML message this service provider does not accept.
const (
	SamlTooLarge            = "too_large"
	SamlBadEncoding         = "bad_encoding"
	SamlDoctype             = "doctype"
	SamlInvalidXML          = "invalid_xml"
	SamlMisconfigured       = "misconfigured"
	SamlUnsigned            = "unsigned"
	SamlSignatureInvalid    = "signature_invalid"
	SamlAlgorithmNotAllowed = "algorithm_not_allowed"
	SamlSha1NotAllowed      = "sha1_not_allowed"
	SamlAudience            = "audience_mismatch"
	SamlDestination         = "destination_mismatch"
	SamlRecipient           = "recipient_mismatch"
	SamlIssuer              = "issuer_mismatch"
	SamlInResponseTo        = "in_response_to_mismatch"
	SamlExpired             = "expired"
	SamlNotYetValid         = "not_yet_valid"
	SamlTooOld              = "assertion_too_old"
	SamlReplayed            = "replayed"
	SamlNotSuccess          = "status_not_success"
	SamlAssertionCount      = "assertion_count"
	SamlSubject             = "subject_confirmation"
	SamlEncryptionRequired  = "encryption_required"
	SamlDecryptionFailed    = "decryption_failed"
	SamlNoNameID            = "no_name_id"
	SamlTransientNameID     = "transient_name_id"
	SamlCommentInValue      = "comment_in_value"
	SamlSignatureStructure  = "signature_structure"
	SamlInvalid             = "invalid_response"
	SamlMetadataUnreachable = "metadata_unreachable"
	SamlMetadataInvalid     = "metadata_invalid"
	SamlCertificateInvalid  = "certificate_invalid"
	SamlCertificateWeak     = "certificate_weak"
)

// SamlException is the Go port of Ulams\Identity\Exceptions\SamlException:
// a SAML message this service provider does not accept. The Reason is a
// fixed code for the audit log and the browser — never text from the
// message itself, which an attacker controls.
type SamlException struct {
	// Reason is the fixed refusal code, one of the Saml* constants.
	Reason string
}

// NewSamlException builds the exception for a reason.
func NewSamlException(reason string) *SamlException {
	return &SamlException{Reason: reason}
}

// Error implements the error interface with the PHP message.
func (e *SamlException) Error() string {
	return "SAML message refused: " + e.Reason
}

// The sign-in refusal reasons, the
// Ulams\Identity\Exceptions\SsoRefusedException constants: a sign-in the
// provider authenticated but this academy does not accept.
const (
	SsoLinkRequired       = "link_required"
	SsoEmailRequired      = "email_required"
	SsoEmailUnverified    = "email_unverified"
	SsoAccountUnavailable = "account_unavailable"
	SsoSignupDisabled     = "signup_disabled"
)

// SsoRefusedException is the Go port of
// Ulams\Identity\Exceptions\SsoRefusedException: a sign-in the provider
// authenticated but this academy does not accept. The Reason is the coarse
// code the browser is sent back with (the front end maps it to a
// sentence); the Detail is the precise code for the audit log.
type SsoRefusedException struct {
	// Reason is the coarse refusal code, one of the Sso* constants.
	Reason string
	// Detail is the precise code for the audit log; empty when the
	// refusal carries no detail, the PHP default.
	Detail string
}

// NewSsoRefusedException builds the exception for a reason and its detail;
// the detail is empty when the refusal carries none (the PHP default).
func NewSsoRefusedException(reason, detail string) *SsoRefusedException {
	return &SsoRefusedException{Reason: reason, Detail: detail}
}

// Error implements the error interface with the PHP message.
func (e *SsoRefusedException) Error() string {
	return "Sign-in refused: " + e.Reason
}
