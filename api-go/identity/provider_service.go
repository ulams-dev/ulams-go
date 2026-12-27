package identity

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/auth"
	"app/core"
	"app/permissions"
)

// This file ports Ulams\Identity\Services\ProviderService
// (api/packages/identity/src/Services/ProviderService.php): the identity
// providers of the tenant — create, change, delete, each with an audit row —
// plus the daily metadata refresh and the service provider key rotation. The
// client secret and the SAML service provider keys are encrypted by the model
// casts; the audit rows only say that they changed.
//
// SAML metadata (plan 4.3, question 5): an administrator's import or edit is
// trusted; the daily refresh adds new IdP certificates by itself, removes only
// certificates the new metadata no longer lists while at least one trusted
// certificate stays, and never changes the entity id or replaces the whole
// trusted set: those need an administrator.

// ProviderData is the validated input the admin endpoints send to create or
// change an identity provider, the Go counterpart of the PHP $data array. A
// nil pointer or a nil map means the key is absent and the field stays as it
// is (the PHP array_key_exists); the nested oidc and saml inputs stay maps so
// the merge semantics of the PHP array operators carry over unchanged.
type ProviderData struct {
	// Protocol is data.protocol; empty or nil means OIDC (the PHP default).
	Protocol *string
	// Slug is data.slug.
	Slug *string
	// Name is data.name.
	Name *string
	// Enabled is data.enabled.
	Enabled *bool
	// TrustEmail is data.trust_email.
	TrustEmail *bool
	// JitEnabled is data.jit_enabled.
	JitEnabled *bool
	// DefaultRole is data.default_role.
	DefaultRole *string
	// EmailDomains is data.email_domains.
	EmailDomains *[]string
	// ScimGroupRoles is data.scim.group_roles, the SCIM group display name to
	// role map; nil means the key is absent.
	ScimGroupRoles *map[string]string
	// OIDC is data.oidc, the OpenID Connect settings; nil means absent.
	OIDC map[string]any
	// ClientSecret is data.client_secret.
	ClientSecret *string
	// SAML is data.saml, the SAML settings and the metadata import input; nil
	// means absent.
	SAML map[string]any
}

// samlImport is the Go counterpart of the PHP importSaml return array: the
// certificates the import adds and removes, and the prepared settings,
// certificates and refresh flag handed to fillSaml.
type samlImport struct {
	added    []string
	removed  []string
	prepared *samlPrepared
}

// samlPrepared is the Go counterpart of the PHP importSaml prepared array.
type samlPrepared struct {
	settings  map[string]any
	certs     []map[string]any
	refreshed bool
}

// MetadataRefreshResult is the Go counterpart of the PHP refreshMetadata
// return array: the status (unchanged, updated, attention or failed), the
// added and removed certificate fingerprints and the reason.
type MetadataRefreshResult struct {
	// Status is unchanged, updated, attention or failed.
	Status string `json:"status"`
	// Added are the fingerprints of the certificates the refresh added.
	Added []string `json:"added"`
	// Removed are the fingerprints of the certificates the refresh removed.
	Removed []string `json:"removed"`
	// Reason is the fixed reason code, or nil.
	Reason *string `json:"reason"`
}

// RotateSpKeysResult is the Go counterpart of the PHP rotateSpKeys return
// array: the fingerprint of the certificate involved and the step.
type RotateSpKeysResult struct {
	// Fingerprint is the SHA-256 fingerprint of the certificate.
	Fingerprint string `json:"fingerprint"`
	// Step is prepare or promote.
	Step string `json:"step"`
}

// SamlMetadataNeedsAttention is the Go port of
// Ulams\Identity\Events\SamlMetadataNeedsAttention
// (api/packages/identity/src/Events/SamlMetadataNeedsAttention.php): the
// metadata refresh found a change it will not apply on its own (a different
// entity id, certificates with nothing in common with the trusted ones): an
// administrator has to look. The PHP synchronous event(new …) has no Go
// equivalent; the Go port dispatches it in-process with event.Dispatch and no
// listener exists yet (see port/packages/identity/deviations.md). The change
// is also in the identity audit trail and in the provider's last_error.
type SamlMetadataNeedsAttention struct {
	// ProviderID is the provider the change concerns.
	ProviderID string
	// Slug is the provider's slug.
	Slug string
	// Reason is the fixed reason code.
	Reason string
}

// Create is the Go port of ProviderService::create: it makes a new identity
// provider. It enforces the tenant's max_providers limit, and for a SAML
// provider it imports the metadata and generates the service provider key pair
// before the transaction (network and key generation outside it), then fills
// and saves the provider and audits inside the transaction.
func Create(ctx context.Context, data ProviderData) (*IdentityProvider, error) {
	count, err := model.Query[IdentityProvider]().Count(ctx)
	if err != nil {
		return nil, err
	}
	if count >= ConfigFrom(ctx).MaxProviders {
		var invalid validation.Errors
		invalid.Add("slug", "This academy has reached the maximum number of identity providers.")

		return nil, &web.InputError{Fields: invalid}
	}

	protocol := ProtocolOIDC
	if data.Protocol != nil && *data.Protocol == ProtocolSAML {
		protocol = ProtocolSAML
	}

	provider := &IdentityProvider{Protocol: protocol}

	var imported *samlImport
	if protocol == ProtocolSAML {
		// network and key generation before the transaction
		if imported, err = importSaml(ctx, provider, data.SAML); err != nil {
			return nil, err
		}
		pair, err := GenerateSpKeyPair(ctx, derefString(data.Slug)+" (ulams service provider)")
		if err != nil {
			return nil, err
		}
		provider.SAMLSPKey = &crypt.Encrypted[string]{Value: pair.Key}
		cert := pair.Cert
		provider.SAMLSPCert = &cert
	}

	err = db.Transaction(ctx, func(ctx context.Context) error {
		if err := fill(ctx, provider, data, imported); err != nil {
			return err
		}
		if err := model.Create(ctx, provider); err != nil {
			return err
		}

		providerID := provider.ID
		if _, err := Record(ctx, "provider.created", AuditContext{
			ProviderID: &providerID,
			Data:       map[string]any{"slug": provider.Slug, "protocol": provider.Protocol, "enabled": provider.Enabled},
		}); err != nil {
			return err
		}

		if protocol == ProtocolSAML {
			if err := auditSamlChanges(ctx, provider, imported, "admin"); err != nil {
				return err
			}
			if samlBool(providerSaml(provider), "allow_sha1") {
				if _, err := Record(ctx, "saml.sha1_changed", AuditContext{
					ProviderID: &providerID,
					Data:       map[string]any{"allowed": true, "warning": "SHA-1 signatures are accepted for this provider"},
				}); err != nil {
					return err
				}
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return provider, nil
}

// Update is the Go port of ProviderService::update: it applies the changes the
// input carries to an existing provider. Absent keys stay as they are; a SAML
// provider whose input carries a saml key re-imports the metadata. When the
// SCIM group role mapping changed, everybody the provider provisioned is
// resynchronised. It audits inside the transaction.
func Update(ctx context.Context, provider *IdentityProvider, data ProviderData) (*IdentityProvider, error) {
	var imported *samlImport
	sha1Before := samlBool(providerSaml(provider), "allow_sha1")
	if provider.Protocol == ProtocolSAML && data.SAML != nil {
		var err error
		if imported, err = importSaml(ctx, provider, data.SAML); err != nil {
			return nil, err
		}
	}

	before := providerAuditState(provider)

	err := db.Transaction(ctx, func(ctx context.Context) error {
		certsBefore := provider.SAMLIDPCerts

		if err := fill(ctx, provider, data, imported); err != nil {
			return err
		}

		changed := changedAuditFields(before, providerAuditState(provider))
		secretChanged := slices.Contains(changed, "oidc_client_secret")

		if err := model.Save(ctx, provider); err != nil {
			return err
		}

		if slices.Contains(changed, "scim_group_roles") {
			// the mapping changed: everybody provisioned by this provider gets
			// the roles of the new mapping
			if err := resyncProviderGroupRoles(ctx, provider); err != nil {
				return err
			}
		}

		_ = cache.Forget(ctx, "identity:oidc:discovery:"+provider.ID.String()+":"+sha1Hex(derefMapString(derefAnyMap(provider.OIDC), "issuer")))

		fields := make([]string, 0, len(changed))
		for _, field := range changed {
			if !slices.Contains([]string{"oidc_client_secret", "oidc_secret_hint", "saml_idp_certs", "updated_at"}, field) {
				fields = append(fields, field)
			}
		}
		providerID := provider.ID
		if _, err := Record(ctx, "provider.updated", AuditContext{
			ProviderID: &providerID,
			Data:       map[string]any{"fields": fields, "secret_changed": secretChanged},
		}); err != nil {
			return err
		}

		if provider.Protocol == ProtocolSAML {
			if err := auditSamlChanges(ctx, provider, imported, "admin"); err != nil {
				return err
			}
			sha1After := samlBool(providerSaml(provider), "allow_sha1")
			if sha1After != sha1Before {
				data := map[string]any{"allowed": false}
				if sha1After {
					data = map[string]any{"allowed": true, "warning": "SHA-1 signatures are accepted for this provider"}
				}
				if _, err := Record(ctx, "saml.sha1_changed", AuditContext{
					ProviderID: &providerID,
					Data:       data,
				}); err != nil {
					return err
				}
			}
		}

		_ = certsBefore

		return nil
	})
	if err != nil {
		return nil, err
	}

	return provider, nil
}

// Delete is the Go port of ProviderService::delete: it deletes an identity
// provider. The provider's SCIM tokens stop working with it (the accounts it
// provisioned stay, never hard-deleted); the identity links cascade through
// the foreign key. It audits inside the transaction.
func Delete(ctx context.Context, provider *IdentityProvider) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		id := provider.ID
		slug := provider.Slug

		links, err := model.Query[IdentityLink]().WhereEq("provider_id", id).Count(ctx)
		if err != nil {
			return err
		}

		// the provider's SCIM tokens stop working with it; the accounts it
		// provisioned stay (never hard-deleted)
		scimTokens, err := revokeAllScimTokens(ctx, provider)
		if err != nil {
			return err
		}

		if err := model.Delete(ctx, provider); err != nil {
			return err
		}

		providerID := id
		if _, err := Record(ctx, "provider.deleted", AuditContext{
			ProviderID: &providerID,
			Data:       map[string]any{"slug": slug, "links_removed": links, "scim_tokens_revoked": scimTokens},
		}); err != nil {
			return err
		}

		return nil
	})
}

// RefreshMetadata is the Go port of ProviderService::refreshMetadata: it
// fetches the IdP metadata again and applies what the policy allows. New
// certificates are added by itself; only certificates the new metadata no
// longer lists are removed, and only while at least one trusted certificate
// stays. A new entity id and a new certificate set need an administrator
// (acceptChanges). It dispatches SamlMetadataNeedsAttention when the refresh
// finds a change it will not apply on its own.
func RefreshMetadata(ctx context.Context, provider *IdentityProvider, acceptChanges bool, actor string) (*MetadataRefreshResult, error) {
	saml := providerSaml(provider)
	metadataURL := samlString(saml, "metadata_url")
	if provider.Protocol != ProtocolSAML || metadataURL == "" {
		return refreshFailed(ctx, provider, SamlMisconfigured)
	}

	xml, err := FetchIdPMetadata(ctx, metadataURL)
	if err != nil {
		return refreshFailedFromError(ctx, provider, err)
	}

	storedEntityID := samlString(saml, "entity_id")
	var entityId *string
	if storedEntityID != "" {
		entityId = &storedEntityID
	}
	parsed, err := ParseIdPMetadata(ctx, xml, entityId)
	if err != nil {
		// the stored entity may be gone from the document: tell "another
		// entity" from "not metadata"
		if parsed, err = ParseIdPMetadata(ctx, xml, nil); err != nil {
			return refreshFailedFromError(ctx, provider, err)
		}
	}

	stored := certsByFingerprint(ctx, certMaps(provider.SAMLIDPCerts), nil)
	incoming := certsByFingerprint(ctx, idpCertsToMaps(parsed.Certs), strPtr("metadata"))
	actorLabel := "daily_refresh"
	if actor != "system" {
		actorLabel = "admin"
	}

	entityChanged := parsed.EntityID != storedEntityID
	if entityChanged && !acceptChanges {
		return needsAttention(ctx, provider, "entity_id_changed")
	}

	added := diffKeys(certMapKeys(incoming), certMapKeys(stored))
	kept := intersectKeys(certMapKeys(stored), certMapKeys(incoming))
	missing := diffKeys(certMapKeys(stored), certMapKeys(incoming))
	noOverlap := !acceptChanges && len(stored) > 0 && len(kept) == 0

	var next map[string]map[string]any
	var removed []string
	switch {
	case acceptChanges:
		next = incoming
		removed = missing
	case noOverlap:
		// nothing in common with what is trusted: add, never drop, and ask an
		// administrator to look. The PHP $stored + $incoming keeps the stored
		// values for keys in both, so the stored map wins.
		next = mergeCertMaps(incoming, stored)
		removed = []string{}
	default:
		// The PHP array_diff_key($stored, $missing) + $incoming keeps the
		// stored values of the certificates that stay, so the kept (stored)
		// map wins over the incoming one.
		next = mergeCertMaps(incoming, diffCertMaps(stored, missing))
		removed = missing
	}

	// the one rule that never bends
	if len(next) == 0 {
		return needsAttention(ctx, provider, "would_remove_last_certificate")
	}

	nextSaml := copyAnyMap(saml)
	endpointsChanged := false
	for _, key := range []string{"sso_url", "slo_url", "slo_response_url"} {
		var incomingURL string
		switch key {
		case "sso_url":
			incomingURL = parsed.SSOURL
		case "slo_url":
			if parsed.SLOURL != nil {
				incomingURL = *parsed.SLOURL
			}
		case "slo_response_url":
			if parsed.SLOResponseURL != nil {
				incomingURL = *parsed.SLOResponseURL
			}
		}
		if urlAllowed(incomingURL, ConfigFrom(ctx).AllowInsecureURLs) && nextSaml[key] != any(incomingURL) {
			nextSaml[key] = incomingURL
			endpointsChanged = true
		}
	}
	if entityChanged {
		nextSaml["entity_id"] = parsed.EntityID
	}

	nothing := len(added) == 0 && len(removed) == 0 && !endpointsChanged && !entityChanged

	err = db.Transaction(ctx, func(ctx context.Context) error {
		provider.SAML = &db.JSON[map[string]any]{V: nextSaml}
		provider.SAMLIDPCerts = &db.JSON[[]map[string]any]{V: certMapValues(next)}
		refreshedAt := date.Now(ctx)
		provider.MetadataRefreshedAt = &refreshedAt

		lastError := provider.LastError
		if noOverlap && !nothing {
			value := "metadata_certificates_unrelated"
			lastError = &value
		} else if provider.LastError != nil && strings.HasPrefix(*provider.LastError, "metadata_") {
			lastError = nil
		}
		provider.LastError = lastError

		if err := model.Save(ctx, provider); err != nil {
			return err
		}

		if !nothing {
			auditActor := "user"
			if actor == "system" {
				auditActor = "system"
			}
			providerID := provider.ID
			if _, err := Record(ctx, "saml.metadata_refreshed", AuditContext{
				Actor:      &auditActor,
				ProviderID: &providerID,
				Data: map[string]any{
					"via":               actorLabel,
					"added":             added,
					"removed":           removed,
					"endpoints_changed": endpointsChanged,
					"entity_changed":    entityChanged,
					"no_overlap":        noOverlap,
				},
			}); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if noOverlap && !nothing {
		event.Dispatch(ctx, SamlMetadataNeedsAttention{
			ProviderID: provider.ID.String(),
			Slug:       provider.Slug,
			Reason:     "metadata_certificates_unrelated",
		})
	}

	status := "updated"
	if nothing {
		status = "unchanged"
	} else if noOverlap {
		status = "attention"
	}
	var reason *string
	if noOverlap {
		reason = strPtr("metadata_certificates_unrelated")
	}

	return &MetadataRefreshResult{Status: status, Added: added, Removed: removed, Reason: reason}, nil
}

// RotateSpKeys is the Go port of ProviderService::rotateSpKeys: it prepares or
// activates the next service provider key pair. prepare generates it and
// publishes it in the SP metadata next to the current one (the IdP imports
// both); promote makes it the current pair. It audits inside the transaction.
func RotateSpKeys(ctx context.Context, provider *IdentityProvider, step string) (*RotateSpKeysResult, error) {
	if provider.Protocol != ProtocolSAML {
		var invalid validation.Errors
		invalid.Add("step", "Only SAML providers have service provider keys.")

		return nil, &web.InputError{Fields: invalid}
	}

	var key, cert string
	if step == "promote" {
		nextKey := ""
		nextCert := ""
		if provider.SAMLSPNextKey != nil {
			nextKey = provider.SAMLSPNextKey.Value
		}
		if provider.SAMLSPNextCert != nil {
			nextCert = *provider.SAMLSPNextCert
		}
		if nextKey == "" || nextCert == "" {
			var invalid validation.Errors
			invalid.Add("step", "Prepare a next key pair first and give its certificate to the identity provider.")

			return nil, &web.InputError{Fields: invalid}
		}
		key, cert = nextKey, nextCert
		provider.SAMLSPKey = &crypt.Encrypted[string]{Value: key}
		provider.SAMLSPCert = &cert
		provider.SAMLSPNextKey = nil
		provider.SAMLSPNextCert = nil
	} else {
		pair, err := GenerateSpKeyPair(ctx, provider.Slug+" (ulams service provider)")
		if err != nil {
			return nil, err
		}
		key, cert = pair.Key, pair.Cert
		provider.SAMLSPNextKey = &crypt.Encrypted[string]{Value: key}
		provider.SAMLSPNextCert = &cert
	}

	fingerprint := SamlFingerprint(cert)

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := model.Save(ctx, provider); err != nil {
			return err
		}
		providerID := provider.ID
		if _, err := Record(ctx, "saml.sp_keys_rotated", AuditContext{
			ProviderID: &providerID,
			Data:       map[string]any{"step": step, "fingerprint": fingerprint},
		}); err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &RotateSpKeysResult{Fingerprint: fingerprint, Step: step}, nil
}

// fill is the Go port of ProviderService::fill: it applies the input to the
// model. The common fields first, then the protocol-specific part (fillSaml or
// the OIDC fields and the client secret).
func fill(ctx context.Context, provider *IdentityProvider, data ProviderData, imported *samlImport) error {
	var prepared *samlPrepared
	if imported != nil {
		prepared = imported.prepared
	}

	if data.Slug != nil {
		provider.Slug = *data.Slug
	}
	if data.Name != nil {
		provider.Name = *data.Name
	}
	if data.Enabled != nil {
		provider.Enabled = *data.Enabled
	}
	if data.TrustEmail != nil {
		provider.TrustEmail = *data.TrustEmail
	}
	if data.JitEnabled != nil {
		provider.JitEnabled = *data.JitEnabled
	}
	if data.DefaultRole != nil {
		provider.DefaultRole = *data.DefaultRole
	}
	if data.EmailDomains != nil {
		domains := make([]string, 0, len(*data.EmailDomains))
		seen := map[string]bool{}
		for _, domain := range *data.EmailDomains {
			lowered := strings.ToLower(domain)
			if !seen[lowered] {
				seen[lowered] = true
				domains = append(domains, lowered)
			}
		}
		provider.EmailDomains = &db.JSON[[]string]{V: domains}
	}
	if data.ScimGroupRoles != nil {
		// keys are matched case-insensitively; only student and tutor are valid
		// values (the controller validates)
		mapping := make(map[string]string, len(*data.ScimGroupRoles))
		for name, role := range *data.ScimGroupRoles {
			mapping[strings.ToLower(strings.TrimSpace(name))] = role
		}
		if len(mapping) == 0 {
			provider.ScimGroupRoles = nil
		} else {
			provider.ScimGroupRoles = &db.JSON[map[string]string]{V: mapping}
		}
	}

	if provider.Protocol == ProtocolSAML {
		return fillSaml(ctx, provider, data, prepared)
	}

	if data.OIDC != nil {
		current := derefAnyMap(provider.OIDC)
		oidc := map[string]any{
			"issuer":    mergeValue(data.OIDC, current, "issuer", nil),
			"client_id": mergeValue(data.OIDC, current, "client_id", nil),
			"scopes":    mergeScopes(data.OIDC, current),
			"token_auth": mergeValue(data.OIDC, current, "token_auth", "client_secret_basic"),
			"userinfo":  mergeBool(data.OIDC, current, "userinfo"),
		}
		provider.OIDC = &db.JSON[map[string]any]{V: oidc}
	}
	if data.ClientSecret != nil && *data.ClientSecret != "" {
		secret := *data.ClientSecret
		provider.OIDCClientSecret = &crypt.Encrypted[string]{Value: secret}
		if len(secret) >= 16 {
			hint := secret[len(secret)-4:]
			provider.OIDCSecretHint = &hint
		} else {
			provider.OIDCSecretHint = nil
		}
	}

	// enabling needs everything a login needs
	oidcMap := derefAnyMap(provider.OIDC)
	secretValue := ""
	if provider.OIDCClientSecret != nil {
		secretValue = provider.OIDCClientSecret.Value
	}
	if provider.Enabled &&
		(derefMapString(oidcMap, "issuer") == "" || derefMapString(oidcMap, "client_id") == "" || secretValue == "") {
		var invalid validation.Errors
		invalid.Add("enabled", "Set the issuer, client id and client secret before enabling the provider.")

		return &web.InputError{Fields: invalid}
	}

	return nil
}

// fillSaml is the Go port of ProviderService::fillSaml: it applies the SAML
// part of the input to the model — what the metadata import prepared, then the
// explicit fields.
func fillSaml(ctx context.Context, provider *IdentityProvider, data ProviderData, prepared *samlPrepared) error {
	saml := copyAnyMap(providerSaml(provider))

	if data.SAML != nil {
		input := data.SAML
		if prepared != nil {
			for key, value := range prepared.settings {
				saml[key] = value
			}
			provider.SAMLIDPCerts = &db.JSON[[]map[string]any]{V: prepared.certs}
			if prepared.refreshed {
				refreshedAt := date.Now(ctx)
				provider.MetadataRefreshedAt = &refreshedAt
			}
		}
		for _, field := range []string{"entity_id", "sso_url", "slo_url", "slo_response_url", "metadata_url", "name_id_format"} {
			if value, ok := input[field]; ok {
				if text, ok := value.(string); ok && text == "" {
					saml[field] = nil
				} else {
					saml[field] = value
				}
			}
		}
		for _, flag := range []string{"want_encrypted_assertions", "allow_sha1"} {
			if value, ok := input[flag]; ok {
				saml[flag] = toBool(value)
			}
		}
		if value, ok := input["attribute_map"]; ok {
			saml["attribute_map"] = filterAttributeMap(value)
		}
	}

	// $saml + ['want_encrypted_assertions' => false, 'allow_sha1' => false]:
	// the defaults only where the key is absent
	if _, ok := saml["want_encrypted_assertions"]; !ok {
		saml["want_encrypted_assertions"] = false
	}
	if _, ok := saml["allow_sha1"]; !ok {
		saml["allow_sha1"] = false
	}
	provider.SAML = &db.JSON[map[string]any]{V: saml}

	if provider.Enabled {
		certs := provider.SAMLIDPCerts
		certCount := 0
		if certs != nil {
			certCount = len(certs.V)
		}
		if samlString(saml, "entity_id") == "" || samlString(saml, "sso_url") == "" || certCount == 0 {
			var invalid validation.Errors
			invalid.Add("enabled", "Import the identity provider metadata (or set the entity id, sign-on URL and a certificate) before enabling the provider.")

			return &web.InputError{Fields: invalid}
		}
	}

	return nil
}

// importSaml is the Go port of ProviderService::importSaml: the metadata part
// of the input, fetched or parsed now (an administrator's action, so a new
// entity id and a new certificate set are accepted) and handed to fillSaml.
func importSaml(ctx context.Context, provider *IdentityProvider, input map[string]any) (*samlImport, error) {
	settings := map[string]any{}
	var certs map[string]map[string]any
	refreshed := false
	xml := ""
	hasXML := false

	if metadataXML, ok := input["metadata_xml"].(string); ok && metadataXML != "" {
		xml = metadataXML
		hasXML = true
	} else if metadataURL, ok := input["metadata_url"].(string); ok && metadataURL != "" &&
		metadataURL != samlString(providerSaml(provider), "metadata_url") {
		fetched, err := FetchIdPMetadata(ctx, metadataURL)
		if err != nil {
			return nil, metadataValidationError("saml.metadata_url", err)
		}
		xml = fetched
		hasXML = true
		settings["metadata_url"] = metadataURL
	}

	if hasXML {
		storedEntityID := samlString(providerSaml(provider), "entity_id")
		var entityId *string
		if explicit, ok := input["entity_id"].(string); ok && explicit != "" {
			entityId = &explicit
		} else if storedEntityID != "" {
			entityId = &storedEntityID
		}

		parsed, err := ParseIdPMetadata(ctx, xml, entityId)
		if err != nil {
			field := "saml.metadata_xml"
			if _, ok := input["metadata_xml"].(string); ok && input["metadata_xml"] != "" {
				field = "saml.metadata_xml"
			} else {
				field = "saml.metadata_url"
			}

			return nil, metadataValidationError(field, err)
		}

		// $settings += [...]: only where the key is absent
		for key, value := range map[string]any{
			"entity_id":        parsed.EntityID,
			"sso_url":          parsed.SSOURL,
			"slo_url":          derefStringPtr(parsed.SLOURL),
			"slo_response_url": derefStringPtr(parsed.SLOResponseURL),
		} {
			if _, ok := settings[key]; !ok {
				settings[key] = value
			}
		}
		if parsed.NameIDFormat != nil {
			if _, ok := input["name_id_format"]; !ok && samlString(providerSaml(provider), "name_id_format") == "" {
				settings["name_id_format"] = *parsed.NameIDFormat
			}
		}

		certs = certsByFingerprint(ctx, idpCertsToMaps(parsed.Certs), strPtr("metadata"))
		refreshed = true
	}

	if idpCertificates, ok := input["idp_certificates"].([]any); ok && len(idpCertificates) > 0 {
		certs = map[string]map[string]any{}
		for _, raw := range idpCertificates {
			pem, _ := raw.(string)
			cert, err := IdpCertificate(pem)
			if err != nil {
				return nil, metadataValidationError("saml.idp_certificates", err)
			}
			certMap := idpCertToMap(cert)
			certMap["added_at"] = isoNow(ctx)
			certMap["source"] = "admin"
			certs[cert.Fingerprint] = certMap
		}
	}

	before := certsByFingerprint(ctx, certMaps(provider.SAMLIDPCerts), nil)

	if certs == nil {
		prepared := (*samlPrepared)(nil)
		if len(settings) > 0 {
			prepared = &samlPrepared{settings: settings, certs: certMapValues(before), refreshed: false}
		}

		return &samlImport{added: []string{}, removed: []string{}, prepared: prepared}, nil
	}

	// keep the original added_at of certificates that stay
	for fingerprint := range certs {
		if original, ok := before[fingerprint]; ok {
			certs[fingerprint] = original
		}
	}

	return &samlImport{
		added:   diffKeys(certMapKeys(certs), certMapKeys(before)),
		removed: diffKeys(certMapKeys(before), certMapKeys(certs)),
		prepared: &samlPrepared{
			settings:  settings,
			certs:     certMapValues(certs),
			refreshed: refreshed,
		},
	}, nil
}

// auditSamlChanges is the Go port of ProviderService::auditSamlChanges: it
// records the saml.certs_changed audit row when an import added or removed
// certificates.
func auditSamlChanges(ctx context.Context, provider *IdentityProvider, imported *samlImport, via string) error {
	if imported == nil || (len(imported.added) == 0 && len(imported.removed) == 0) {
		return nil
	}

	providerID := provider.ID
	_, err := Record(ctx, "saml.certs_changed", AuditContext{
		ProviderID: &providerID,
		Data:       map[string]any{"via": via, "added": imported.added, "removed": imported.removed},
	})

	return err
}

// certsByFingerprint is the Go port of ProviderService::certsByFingerprint: it
// indexes the certificates by fingerprint, optionally stamping each with an
// added_at and a source (the PHP array + only where the key is absent).
func certsByFingerprint(ctx context.Context, certs []map[string]any, source *string) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, cert := range certs {
		fingerprint, _ := cert["fingerprint"].(string)
		stamped := copyAnyMap(cert)
		if source != nil {
			if _, ok := stamped["added_at"]; !ok {
				stamped["added_at"] = isoNow(ctx)
			}
			if _, ok := stamped["source"]; !ok {
				stamped["source"] = *source
			}
		}
		out[fingerprint] = stamped
	}

	return out
}

// urlAllowed is the Go port of ProviderService::urlAllowed: whether a URL is a
// valid absolute URL the refresh may store — https always, http only when the
// deployment allows insecure URLs.
func urlAllowed(rawURL string, allowInsecure bool) bool {
	if rawURL == "" {
		return false
	}

	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return false
	}

	scheme := strings.ToLower(parsed.Scheme)

	return scheme == "https" || (scheme == "http" && allowInsecure)
}

// metadataMessage is the Go port of ProviderService::metadataMessage: the
// user-facing message for a metadata failure, mapped from the fixed reason.
func metadataMessage(err error) string {
	var samlErr *SamlException
	if errors.As(err, &samlErr) {
		switch samlErr.Reason {
		case SamlMetadataUnreachable:
			return "The metadata could not be fetched. Use a public https URL."
		case SamlCertificateWeak:
			return "A certificate uses a key that is too weak (RSA below 2048 bits)."
		case SamlCertificateInvalid:
			return "A certificate is not a valid X.509 certificate."
		}
	}

	return "This is not valid SAML identity provider metadata (an IDPSSODescriptor with a sign-on URL and a signing certificate is required)."
}

// metadataValidationError builds the 422 for a metadata import failure.
func metadataValidationError(field string, err error) error {
	var invalid validation.Errors
	invalid.Add(field, metadataMessage(err))

	return &web.InputError{Fields: invalid}
}

// refreshFailed is the Go port of ProviderService::refreshFailed: the refresh
// could not fetch or parse the metadata. It stores the reason in last_error
// and audits.
func refreshFailed(ctx context.Context, provider *IdentityProvider, reason string) (*MetadataRefreshResult, error) {
	lastError := limitRunes("metadata_"+reason, 250)
	provider.LastError = &lastError
	if err := model.Save(ctx, provider); err != nil {
		return nil, err
	}

	providerID := provider.ID
	actor := ActorSystem
	if _, err := Record(ctx, "saml.metadata_failed", AuditContext{
		Actor:      &actor,
		ProviderID: &providerID,
		Data:       map[string]any{"reason": reason},
	}); err != nil {
		return nil, err
	}

	return &MetadataRefreshResult{Status: "failed", Added: []string{}, Removed: []string{}, Reason: &reason}, nil
}

// refreshFailedFromError is refreshFailed for a metadata error: it maps the
// SamlException to its reason and records the failure.
func refreshFailedFromError(ctx context.Context, provider *IdentityProvider, err error) (*MetadataRefreshResult, error) {
	reason := SamlMetadataInvalid
	var samlErr *SamlException
	if errors.As(err, &samlErr) {
		reason = samlErr.Reason
	}

	return refreshFailed(ctx, provider, reason)
}

// needsAttention is the Go port of ProviderService::needsAttention: the
// refresh found a change it will not apply on its own. It stores the reason in
// last_error, audits and dispatches SamlMetadataNeedsAttention.
func needsAttention(ctx context.Context, provider *IdentityProvider, reason string) (*MetadataRefreshResult, error) {
	lastError := "metadata_" + reason
	provider.LastError = &lastError
	if err := model.Save(ctx, provider); err != nil {
		return nil, err
	}

	providerID := provider.ID
	actor := ActorSystem
	if _, err := Record(ctx, "saml.metadata_attention", AuditContext{
		Actor:      &actor,
		ProviderID: &providerID,
		Data:       map[string]any{"reason": reason},
	}); err != nil {
		return nil, err
	}

	event.Dispatch(ctx, SamlMetadataNeedsAttention{
		ProviderID: provider.ID.String(),
		Slug:       provider.Slug,
		Reason:     reason,
	})

	return &MetadataRefreshResult{Status: "attention", Added: []string{}, Removed: []string{}, Reason: &reason}, nil
}

// revokeAllScimTokens is the Go port of
// Ulams\Identity\Services\Scim\ScimTokenService::revokeAll: every token of the
// provider stops working (the provider is deleted). It answers how many were
// active.
func revokeAllScimTokens(ctx context.Context, provider *IdentityProvider) (int, error) {
	if provider.ScimUserID == nil {
		return 0, nil
	}

	user, err := FindUser(ctx, *provider.ScimUserID)
	if err != nil || user == nil {
		return 0, err
	}

	tokens, err := auth.NewPersonalAccessTokenService().ListFor(ctx, &user.User, false)
	if err != nil {
		return 0, err
	}

	service := auth.NewPersonalAccessTokenService()
	for i := range tokens {
		if err := service.Revoke(ctx, &tokens[i]); err != nil {
			return 0, err
		}
	}

	return len(tokens), nil
}

// resyncProviderGroupRoles is the Go port of
// Ulams\Identity\Services\Scim\GroupRoleMapper::resyncProvider: after the
// mapping of a provider changed, every user it provisioned is brought in line
// with the groups they are in.
func resyncProviderGroupRoles(ctx context.Context, provider *IdentityProvider) error {
	rows, err := model.Query[ExternalId]().
		WhereEq("provider_id", provider.ID).
		WhereEq("resource_type", ExternalIdUser).
		WhereNull("deleted_at").
		Get(ctx)
	if err != nil {
		return err
	}

	for _, row := range rows {
		user, err := FindUser(ctx, row.LocalID)
		if err != nil {
			return err
		}
		if user != nil {
			if err := syncGroupRoles(ctx, provider, user); err != nil {
				return err
			}
		}
	}

	return nil
}

// groupRoleMappable are the roles the SCIM group mapping may grant or take
// away, the PHP GroupRoleMapper::MAPPABLE. admin can never be mapped or
// touched.
var groupRoleMappable = []string{string(core.UserRoleStudent), string(core.UserRoleTutor)}

// syncGroupRoles is the Go port of
// Ulams\Identity\Services\Scim\GroupRoleMapper::sync: it brings the user's
// roles in line with the groups they are in at this provider. Only roles this
// mapping added are ever taken away again; admin is never mapped or touched;
// every grant and revocation is an audit row.
func syncGroupRoles(ctx context.Context, provider *IdentityProvider, user *auth.User) error {
	ext, err := model.Query[ExternalId]().
		WhereEq("provider_id", provider.ID).
		WhereEq("resource_type", ExternalIdUser).
		WhereEq("local_id", user.ID).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil
		}

		return err
	}

	// the mapping, narrowed to the mappable roles
	mapping := map[string]string{}
	if provider.ScimGroupRoles != nil {
		for name, role := range provider.ScimGroupRoles.V {
			if slices.Contains(groupRoleMappable, role) {
				mapping[name] = role
			}
		}
	}

	// the roles the mapping granted before, narrowed to the mappable roles
	var trackedRaw []any
	meta := map[string]any{}
	if ext.Meta != nil {
		meta = ext.Meta.V
	}
	if value, ok := meta["mapped_roles"].([]any); ok {
		trackedRaw = value
	}
	tracked := make([]string, 0, len(trackedRaw))
	for _, raw := range trackedRaw {
		if role, ok := raw.(string); ok && slices.Contains(groupRoleMappable, role) {
			tracked = append(tracked, role)
		}
	}

	if len(mapping) == 0 && len(tracked) == 0 {
		return nil
	}

	isAdmin, err := permissions.HasRole(ctx, &user.User, string(core.UserRoleAdmin))
	if err != nil {
		return err
	}
	if isAdmin {
		return nil
	}

	// the roles the user's group membership wants
	wantedSet := map[string]bool{}
	if len(mapping) > 0 {
		names, err := providerGroupNames(ctx, provider, user.ID)
		if err != nil {
			return err
		}
		for _, name := range names {
			if role, ok := mapping[strings.ToLower(name)]; ok {
				wantedSet[role] = true
			}
		}
	}
	wanted := make([]string, 0, len(wantedSet))
	for role := range wantedSet {
		wanted = append(wanted, role)
	}
	slices.Sort(wanted)

	current, err := userRoleNames(ctx, user.ID)
	if err != nil {
		return err
	}
	currentSet := setOfStrings(current)

	for _, role := range wanted {
		if !currentSet[role] {
			if err := permissions.Assign(ctx, &user.User, role); err != nil {
				return err
			}
			tracked = append(tracked, role)
			if err := recordGroupRoleAudit(ctx, "role.granted_by_mapping", provider, user, role); err != nil {
				return err
			}
		}
	}
	for _, role := range tracked {
		if !slices.Contains(wanted, role) && currentSet[role] {
			if err := permissions.Remove(ctx, &user.User, role); err != nil {
				return err
			}
			if err := recordGroupRoleAudit(ctx, "role.revoked_by_mapping", provider, user, role); err != nil {
				return err
			}
		}
	}

	// the tracked roles are narrowed to the wanted ones and stored back
	newTracked := make([]string, 0, len(tracked))
	seen := map[string]bool{}
	for _, role := range tracked {
		if wantedSet[role] && !seen[role] {
			seen[role] = true
			newTracked = append(newTracked, role)
		}
	}
	slices.Sort(newTracked)

	if !equalStrings(newTracked, trackedRawStrings(meta["mapped_roles"])) {
		roles := make([]any, 0, len(newTracked))
		for _, role := range newTracked {
			roles = append(roles, role)
		}
		meta["mapped_roles"] = roles
		ext.Meta = &db.JSON[map[string]any]{V: meta}
		if err := model.Save(ctx, &ext); err != nil {
			return err
		}
	}

	return nil
}

// providerGroupNames answers the display names of the groups the user is in at
// this provider: the user's groups that are not deleted and that the provider
// manages (an external id of resource type group points at them). It is the Go
// counterpart of the PHP GroupRoleMapper::sync group query.
func providerGroupNames(ctx context.Context, provider *IdentityProvider, userID int64) ([]string, error) {
	userGroupIDs, err := model.Query[auth.GroupUser]().
		WhereEq("user_id", userID).
		Pluck[int64](ctx, "group_id")
	if err != nil {
		return nil, err
	}
	if len(userGroupIDs) == 0 {
		return nil, nil
	}

	providerGroupIDs, err := model.Query[ExternalId]().
		WhereEq("provider_id", provider.ID).
		WhereEq("resource_type", ExternalIdGroup).
		WhereNull("deleted_at").
		Pluck[int64](ctx, "local_id")
	if err != nil {
		return nil, err
	}
	if len(providerGroupIDs) == 0 {
		return nil, nil
	}

	providerSet := setOfInt64(providerGroupIDs)
	relevant := make([]int64, 0, len(userGroupIDs))
	for _, groupID := range userGroupIDs {
		if providerSet[groupID] {
			relevant = append(relevant, groupID)
		}
	}
	if len(relevant) == 0 {
		return nil, nil
	}

	return model.Query[auth.Group]().
		WhereIn("id", relevant).
		WhereNull("deleted_at").
		Pluck[string](ctx, "name")
}

// userRoleNames answers the names of the roles the user holds, on the api
// guard, the Go counterpart of the PHP getRoleNames.
func userRoleNames(ctx context.Context, userID int64) ([]string, error) {
	roleIDs, err := model.Query[permissions.ModelHasRole]().
		WhereEq("model_type", permissions.ModelType).
		WhereEq("model_id", userID).
		Pluck[int64](ctx, "role_id")
	if err != nil {
		return nil, err
	}
	if len(roleIDs) == 0 {
		return nil, nil
	}

	return model.Query[permissions.Role]().
		WhereIn("id", roleIDs).
		WhereEq("guard_name", permissions.Guard).
		Pluck[string](ctx, "name")
}

// recordGroupRoleAudit records a role.granted_by_mapping or
// role.revoked_by_mapping audit row, the PHP GroupRoleMapper::record.
func recordGroupRoleAudit(ctx context.Context, action string, provider *IdentityProvider, user *auth.User, role string) error {
	providerID := provider.ID
	subjectType := "user"
	subjectID := strconv.FormatInt(user.ID, 10)
	actor := ActorScim
	_, err := Record(ctx, action, AuditContext{
		Actor:       &actor,
		ActorID:     provider.ScimUserID,
		ProviderID:  &providerID,
		SubjectType: &subjectType,
		SubjectID:   &subjectID,
		Data:        map[string]any{"role": role},
	})

	return err
}

// providerAuditState snapshots the provider's auditable fields so the update
// can tell which ones changed (the PHP getDirty). The values are deep copies,
// so fill mutating a map in place does not change the snapshot.
func providerAuditState(provider *IdentityProvider) map[string]any {
	state := map[string]any{
		"slug":           provider.Slug,
		"name":           provider.Name,
		"enabled":        provider.Enabled,
		"trust_email":    provider.TrustEmail,
		"jit_enabled":    provider.JitEnabled,
		"default_role":   provider.DefaultRole,
		"email_domains":  copyStringSliceJSON(provider.EmailDomains),
		"scim_group_roles": copyStringMapJSON(provider.ScimGroupRoles),
		"oidc":               copyAnyMap(derefAnyMapPtr(provider.OIDC)),
		"oidc_client_secret": encryptedValue(provider.OIDCClientSecret),
		"oidc_secret_hint":   provider.OIDCSecretHint,
		"saml":               copyAnyMap(derefAnyMapPtr(provider.SAML)),
		"saml_idp_certs":     copyCertListJSON(provider.SAMLIDPCerts),
		"metadata_refreshed_at": provider.MetadataRefreshedAt,
	}

	return state
}

// changedAuditFields answers the column names whose value differs between the
// two snapshots, the PHP array_keys($provider->getDirty()).
func changedAuditFields(before, after map[string]any) []string {
	changed := make([]string, 0)
	for key, beforeValue := range before {
		if !reflect.DeepEqual(beforeValue, after[key]) {
			changed = append(changed, key)
		}
	}
	slices.Sort(changed)

	return changed
}

// certMaps answers the provider's stored IdP certificates as a list of maps.
func certMaps(certs *db.JSON[[]map[string]any]) []map[string]any {
	if certs == nil {
		return nil
	}

	return certs.V
}

// idpCertsToMaps converts parsed IdP certificates to the stored map shape.
func idpCertsToMaps(certs []IdpCert) []map[string]any {
	maps := make([]map[string]any, 0, len(certs))
	for _, cert := range certs {
		maps = append(maps, idpCertToMap(cert))
	}

	return maps
}

// idpCertToMap converts one IdP certificate to the stored map shape.
func idpCertToMap(cert IdpCert) map[string]any {
	m := map[string]any{
		"pem":         cert.PEM,
		"fingerprint": cert.Fingerprint,
	}
	if cert.NotBefore != nil {
		m["not_before"] = *cert.NotBefore
	}
	if cert.NotAfter != nil {
		m["not_after"] = *cert.NotAfter
	}

	return m
}

// certMapKeys answers the fingerprints of a certificate map, in a stable order.
func certMapKeys(certs map[string]map[string]any) []string {
	keys := make([]string, 0, len(certs))
	for key := range certs {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	return keys
}

// certMapValues answers the certificates of a map as a list, in fingerprint
// order, the PHP array_values.
func certMapValues(certs map[string]map[string]any) []map[string]any {
	values := make([]map[string]any, 0, len(certs))
	for _, key := range certMapKeys(certs) {
		values = append(values, certs[key])
	}

	return values
}

// diffKeys answers the keys of a that b does not hold, the PHP array_diff on
// the keys, in a stable order.
func diffKeys(a, b []string) []string {
	other := setOfStrings(b)
	diff := make([]string, 0)
	for _, key := range a {
		if !other[key] {
			diff = append(diff, key)
		}
	}

	return diff
}

// intersectKeys answers the keys both a and b hold, the PHP array_intersect on
// the keys, in a stable order.
func intersectKeys(a, b []string) []string {
	other := setOfStrings(b)
	intersection := make([]string, 0)
	for _, key := range a {
		if other[key] {
			intersection = append(intersection, key)
		}
	}

	return intersection
}

// mergeCertMaps merges two certificate maps, the right one winning, the PHP
// array + on the certificate lists.
func mergeCertMaps(a, b map[string]map[string]any) map[string]map[string]any {
	merged := map[string]map[string]any{}
	for key, value := range a {
		merged[key] = value
	}
	for key, value := range b {
		merged[key] = value
	}

	return merged
}

// diffCertMaps answers the certificates of a whose key is not in missing, the
// PHP array_diff_key.
func diffCertMaps(a map[string]map[string]any, missing []string) map[string]map[string]any {
	drop := setOfStrings(missing)
	out := map[string]map[string]any{}
	for key, value := range a {
		if !drop[key] {
			out[key] = value
		}
	}

	return out
}

// setOfStrings turns a list of strings into a set.
func setOfStrings(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}

	return set
}

// setOfInt64 turns a list of int64 into a set.
func setOfInt64(values []int64) map[int64]bool {
	set := make(map[int64]bool, len(values))
	for _, value := range values {
		set[value] = true
	}

	return set
}

// equalStrings answers whether two string lists are equal.
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}

// trackedRawStrings answers a stored mapped_roles value as a string list.
func trackedRawStrings(value any) []string {
	values, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, raw := range values {
		if text, ok := raw.(string); ok {
			out = append(out, text)
		}
	}

	return out
}

// filterAttributeMap is the Go port of the PHP attribute_map filter: it keeps
// only the email, first_name, last_name, name and subject keys, and only string
// non-empty values.
func filterAttributeMap(value any) map[string]any {
	input, ok := value.(map[string]any)
	if !ok {
		return map[string]any{}
	}

	out := map[string]any{}
	for _, key := range []string{"email", "first_name", "last_name", "name", "subject"} {
		if text, ok := input[key].(string); ok && text != "" {
			out[key] = text
		}
	}

	return out
}

// mergeValue answers the PHP $input[key] ?? $current[key] ?? $default.
func mergeValue(input, current map[string]any, key string, defaultValue any) any {
	if value, ok := input[key]; ok && value != nil {
		return value
	}
	if value, ok := current[key]; ok && value != nil {
		return value
	}

	return defaultValue
}

// mergeBool answers the PHP (bool) ($input[key] ?? $current[key] ?? false).
func mergeBool(input, current map[string]any, key string) bool {
	if value, ok := input[key]; ok && value != nil {
		return toBool(value)
	}
	if value, ok := current[key]; ok && value != nil {
		return toBool(value)
	}

	return false
}

// mergeScopes answers the PHP scopes merge: the input or current scopes, each
// cast to string, deduplicated, or the default email/profile.
func mergeScopes(input, current map[string]any) []string {
	var raw any
	if value, ok := input["scopes"]; ok && value != nil {
		raw = value
	} else if value, ok := current["scopes"]; ok && value != nil {
		raw = value
	} else {
		raw = []any{"email", "profile"}
	}

	list, ok := raw.([]any)
	if !ok {
		list = []any{"email", "profile"}
	}

	scopes := make([]string, 0, len(list))
	seen := map[string]bool{}
	for _, item := range list {
		text := toString(item)
		if !seen[text] {
			seen[text] = true
			scopes = append(scopes, text)
		}
	}

	return scopes
}

// toBool answers the PHP (bool) cast of a value.
func toBool(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return typed != "" && typed != "false" && typed != "0"
	default:
		return value != nil
	}
}

// toString answers the PHP (string) cast of a value.
func toString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case nil:
		return ""
	default:
		return ""
	}
}

// derefString answers a *string, the PHP (string) of a nullable value.
func derefString(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// derefStringPtr answers a *string as itself or nil.
func derefStringPtr(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

// strPtr builds a *string.
func strPtr(value string) *string {
	return &value
}

// derefAnyMap answers a *db.JSON map as a map, nil-safe.
func derefAnyMap(j *db.JSON[map[string]any]) map[string]any {
	if j == nil {
		return map[string]any{}
	}

	return j.V
}

// derefAnyMapPtr answers a *db.JSON map as a map or nil, nil-safe.
func derefAnyMapPtr(j *db.JSON[map[string]any]) map[string]any {
	if j == nil {
		return nil
	}

	return j.V
}

// derefMapString answers a string value of a map, the PHP (string) ($map[key]
// ?? '').
func derefMapString(m map[string]any, key string) string {
	if value, ok := m[key].(string); ok {
		return value
	}

	return ""
}

// encryptedValue answers an encrypted string's value, nil-safe.
func encryptedValue(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}

// copyAnyMap deep-copies a map[string]any, nil-safe.
func copyAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for key, value := range m {
		out[key] = copyAnyValue(value)
	}

	return out
}

// copyAnyValue deep-copies a value that may hold maps and lists.
func copyAnyValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return copyAnyMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = copyAnyValue(item)
		}

		return out
	case []string:
		return append([]string{}, typed...)
	default:
		return value
	}
}

// copyStringSliceJSON deep-copies a JSON string slice, nil-safe.
func copyStringSliceJSON(j *db.JSON[[]string]) []string {
	if j == nil {
		return nil
	}

	return append([]string{}, j.V...)
}

// copyStringMapJSON deep-copies a JSON string map, nil-safe.
func copyStringMapJSON(j *db.JSON[map[string]string]) map[string]string {
	if j == nil {
		return nil
	}
	out := make(map[string]string, len(j.V))
	for key, value := range j.V {
		out[key] = value
	}

	return out
}

// copyCertListJSON deep-copies a JSON certificate list, nil-safe.
func copyCertListJSON(j *db.JSON[[]map[string]any]) []map[string]any {
	if j == nil {
		return nil
	}
	out := make([]map[string]any, 0, len(j.V))
	for _, cert := range j.V {
		out = append(out, copyAnyMap(cert))
	}

	return out
}

// isoNow answers the current time as an ISO 8601 string, the PHP
// now()->toIso8601String().
func isoNow(ctx context.Context) string {
	return date.Now(ctx).UTC().Format("2006-01-02T15:04:05-07:00")
}