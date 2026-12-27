// Package identity is the Go port of the ULAMS identity package
// (api/packages/identity): single sign-on providers of a tenant, the links
// between their subjects and local users, the tamper-evident audit trail,
// the SAML session and replay tables and the SCIM external-id map. This file
// carries the six models; the migrations, the permission declarations, the
// permission seeder and the package registration live beside it.
package identity

import (
	"strings"
	"time"
	"uuid"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// The protocol values the PHP IdentityProvider model's OIDC and SAML
// constants carry.
const (
	ProtocolOIDC = "oidc"
	ProtocolSAML = "saml"
)

// IdentityProvider is a row of the tenant database's identity_providers
// table, the Go port of Ulams\Identity\Models\IdentityProvider: a single
// sign-on provider of one tenant. The client secrets are encrypted at rest
// with the tenant's APP_KEY (ADR 0066) and never serialised (the PHP
// $hidden columns).
type IdentityProvider struct {
	model.Model

	ID               uuid.UUID                `json:"id" db:"id"`
	Slug             string                   `json:"slug" db:"slug"`
	Name             string                   `json:"name" db:"name"`
	Protocol         string                   `json:"protocol" db:"protocol"`
	Enabled          bool                     `json:"enabled" db:"enabled"`
	EmailDomains     *db.JSON[[]string]       `json:"email_domains" db:"email_domains"`
	TrustEmail       bool                     `json:"trust_email" db:"trust_email"`
	JitEnabled       bool                     `json:"jit_enabled" db:"jit_enabled"`
	DefaultRole      string                   `json:"default_role" db:"default_role"`
	OIDC             *db.JSON[map[string]any] `json:"oidc" db:"oidc"`
	OIDCClientSecret *crypt.Encrypted[string] `json:"-" db:"oidc_client_secret"`
	OIDCSecretHint   *string                  `json:"oidc_secret_hint" db:"oidc_secret_hint"`
	LastLoginAt      *time.Time               `json:"last_login_at" db:"last_login_at"`
	LastError        *string                  `json:"last_error" db:"last_error"`
	CreatedAt        time.Time                `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time                `json:"updated_at" db:"updated_at"`

	// The SAML settings the 2026_10_28 migration adds: the provider's SAML
	// settings, the IdP signing certificates it trusts, the SP key pairs
	// (the private keys encrypted with the tenant's APP_KEY by the model
	// cast, never serialised) and when the IdP metadata was last refreshed.
	SAML                *db.JSON[map[string]any]   `json:"saml" db:"saml"`
	SAMLIDPCerts        *db.JSON[[]map[string]any] `json:"saml_idp_certs" db:"saml_idp_certs"`
	SAMLSPKey           *crypt.Encrypted[string]   `json:"-" db:"saml_sp_key"`
	SAMLSPCert          *string                    `json:"saml_sp_cert" db:"saml_sp_cert"`
	SAMLSPNextKey       *crypt.Encrypted[string]   `json:"-" db:"saml_sp_next_key"`
	SAMLSPNextCert      *string                    `json:"saml_sp_next_cert" db:"saml_sp_next_cert"`
	MetadataRefreshedAt *time.Time                 `json:"metadata_refreshed_at" db:"metadata_refreshed_at"`

	// The SCIM settings the 2026_11_02 and 2026_11_03 migrations add: the
	// passwordless service user that holds this provider's SCIM tokens, and
	// the role a member of a SCIM-managed group gets, by the group's display
	// name.
	ScimUserID     *int64                      `json:"scim_user_id" db:"scim_user_id"`
	ScimGroupRoles *db.JSON[map[string]string] `json:"scim_group_roles" db:"scim_group_roles"`

	// Links are the provider's identity_links rows (the PHP links()
	// relation); the foreign key is provider_id, not the convention's
	// identity_provider_id.
	Links []IdentityLink `json:"links,omitzero" model:"has_many,foreign_key=provider_id"`
}

// TableName is the PHP table name; the convention would infer
// "identity_providers" anyway, and the explicit name keeps the pair with the
// migration obvious.
func (IdentityProvider) TableName() string { return "identity_providers" }

// OwnsDomainOf is the Go port of the PHP IdentityProvider's ownsDomainOf:
// whether the e-mail address belongs to one of the organisation's domains of
// this provider. The domain match is case-insensitive, the PHP strtolower on
// both sides.
func (p IdentityProvider) OwnsDomainOf(email string) bool {
	domain := ""
	if at := strings.LastIndex(email, "@"); at >= 0 {
		domain = strings.ToLower(email[at+1:])
	}
	if domain == "" || p.EmailDomains == nil {
		return false
	}

	for _, d := range p.EmailDomains.V {
		if strings.ToLower(d) == domain {
			return true
		}
	}

	return false
}

// The linked_via values the PHP IdentityLink model's constants carry.
const (
	LinkedViaJIT        = "jit"
	LinkedViaEmailTrust = "email_trust"
	LinkedViaSCIM       = "scim"
)

// IdentityLink is a row of the tenant database's identity_links table, the
// Go port of Ulams\Identity\Models\IdentityLink: the link between one
// provider's subject and one local user.
type IdentityLink struct {
	model.Model

	ID          int64     `json:"id" db:"id"`
	ProviderID  uuid.UUID `json:"provider_id" db:"provider_id"`
	UserID      int64     `json:"user_id" db:"user_id"`
	Subject     string    `json:"subject" db:"subject"`
	EmailAtLink *string   `json:"email_at_link" db:"email_at_link"`
	LinkedVia   string    `json:"linked_via" db:"linked_via"`
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time `json:"updated_at" db:"updated_at"`

	// Provider is the linked provider (the PHP provider() relation).
	Provider *IdentityProvider `json:"provider,omitzero" model:"belongs_to"`
}

// TableName is the PHP table name.
func (IdentityLink) TableName() string { return "identity_links" }

// IdentityAudit is a row of the tenant database's identity_audit table, the
// Go port of Ulams\Identity\Models\IdentityAudit: one row of the
// append-only, hash-chained identity audit trail. Written only by the audit
// log service; the PostgreSQL triggers refuse UPDATE and DELETE. The table
// has no updated_at column (the PHP $timestamps = false).
type IdentityAudit struct {
	model.Model

	ID          int64                    `json:"id" db:"id"`
	Actor       string                   `json:"actor" db:"actor"`
	ActorID     *int64                   `json:"actor_id" db:"actor_id"`
	ProviderID  *uuid.UUID               `json:"provider_id" db:"provider_id"`
	Action      string                   `json:"action" db:"action"`
	SubjectType *string                  `json:"subject_type" db:"subject_type"`
	SubjectID   *string                  `json:"subject_id" db:"subject_id"`
	Data        *db.JSON[map[string]any] `json:"data" db:"data"`
	IP          *string                  `json:"ip" db:"ip"`
	UserAgent   *string                  `json:"user_agent" db:"user_agent"`
	RequestID   *string                  `json:"request_id" db:"request_id"`
	CreatedAt   time.Time                `json:"created_at" db:"created_at"`
	PrevHash    string                   `json:"prev_hash" db:"prev_hash"`
	Hash        string                   `json:"hash" db:"hash"`
}

// TableName is the PHP table name.
func (IdentityAudit) TableName() string { return "identity_audit" }

// IdentitySession is a row of the tenant database's identity_sessions table,
// the Go port of Ulams\Identity\Models\IdentitySession: the IdP session
// behind a Passport token, what single logout needs to find the tokens of a
// LogoutRequest (NameID and SessionIndex) and to build ours. The table has
// no updated_at column (the PHP $timestamps = false).
type IdentitySession struct {
	model.Model

	ID                int64      `json:"id" db:"id"`
	ProviderID        uuid.UUID  `json:"provider_id" db:"provider_id"`
	UserID            int64      `json:"user_id" db:"user_id"`
	TokenID           string     `json:"token_id" db:"token_id"`
	NameID            string     `json:"name_id" db:"name_id"`
	NameIDFormat      *string    `json:"name_id_format" db:"name_id_format"`
	SessionIndex      *string    `json:"session_index" db:"session_index"`
	CreatedAt         *time.Time `json:"created_at" db:"created_at"`
	EndedAt           *time.Time `json:"ended_at" db:"ended_at"`
	LogoutRequestHash *string    `json:"logout_request_hash" db:"logout_request_hash"`
	LogoutReturnTo    *string    `json:"logout_return_to" db:"logout_return_to"`
}

// TableName is the PHP table name.
func (IdentitySession) TableName() string { return "identity_sessions" }

// The resource_type values the PHP ExternalId model's constants carry.
const (
	ExternalIdUser  = "user"
	ExternalIdGroup = "group"
)

// ExternalId is a row of the tenant database's identity_external_ids table,
// the Go port of Ulams\Identity\Models\ExternalId: the SCIM identity of one
// local user or group at one provider. A deprovisioned resource keeps its
// row with DeletedAt set (a manual tombstone, NOT the SoftDeletes trait);
// queries filter whereNull("deleted_at") themselves.
type ExternalId struct {
	model.Model

	ID           int64                    `json:"id" db:"id"`
	ProviderID   uuid.UUID                `json:"provider_id" db:"provider_id"`
	ResourceType string                   `json:"resource_type" db:"resource_type"`
	LocalID      int64                    `json:"local_id" db:"local_id"`
	ExternalID   *string                  `json:"external_id" db:"external_id"`
	UserName     *string                  `json:"user_name" db:"user_name"`
	UserNameKey  *string                  `json:"user_name_key" db:"user_name_key"`
	Source       string                   `json:"source" db:"source"`
	Meta         *db.JSON[map[string]any] `json:"meta" db:"meta"`
	DeletedAt    *time.Time               `json:"deleted_at" db:"deleted_at"`
	CreatedAt    time.Time                `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time                `json:"updated_at" db:"updated_at"`

	// Provider is the provider this external id belongs to (the PHP
	// provider() relation).
	Provider *IdentityProvider `json:"provider,omitzero" model:"belongs_to"`
}

// TableName is the PHP table name.
func (ExternalId) TableName() string { return "identity_external_ids" }

// SamlReplay is a row of the tenant database's saml_replays table, the Go
// port of Ulams\Identity\Models\SamlReplay: an assertion (or logout request)
// id that was accepted once; kept until it can no longer be valid, so the
// same signed message cannot be replayed. The table has no timestamps (the
// PHP $timestamps = false).
type SamlReplay struct {
	model.Model

	ID         int64     `json:"id" db:"id"`
	ProviderID uuid.UUID `json:"provider_id" db:"provider_id"`
	IDHash     string    `json:"id_hash" db:"id_hash"`
	ExpiresAt  time.Time `json:"expires_at" db:"expires_at"`
}

// TableName is the PHP table name.
func (SamlReplay) TableName() string { return "saml_replays" }
