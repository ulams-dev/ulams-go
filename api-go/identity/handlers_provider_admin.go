package identity

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
)

// This file ports the index, store, show and update actions of the identity
// package's admin ProviderController
// (api/packages/identity/src/Http/Controllers/Admin/ProviderController.php):
// the identity providers of the tenant behind the auth:api middleware, the
// ulams-identity-admin throttle and the identity_provider_manage permission
// the controller's authorizeManage checks. The client secret is write-only:
// the responses say whether one is set and, for long secrets, its last four
// characters (the present() shape below). The provider service (Create and
// Update) is task 101405 and the SAML core is task 101404; this file only
// wires them to the routes. See port/packages/identity/deviations.md.
//
// The permission is checked inside the controller in PHP
// ($request->user()->can(...), an AccessDeniedHttpException on failure); the
// port runs the same check through the permissions.Require middleware on the
// routes, which answers the generic "This action is unauthorized." 403.

// --- the input structs --------------------------------------------------------

// ProviderInput carries the fields the create and the update input share: the
// provider's switches, the oidc and saml blocks and the scim mapping. The
// create input adds the slug and the protocol; the update input adds nothing
// (the slug and the protocol are fixed after creation). The nested blocks are
// value structs so the parent's Rules can reference their subfields; the
// attribute map is a pointer so its presence is detectable and its own Rules
// runs only when the request carries it.
type ProviderInput struct {
	Name         *string   `json:"name"`
	Enabled      *bool     `json:"enabled"`
	EmailDomains []string  `json:"email_domains"`
	TrustEmail   *bool     `json:"trust_email"`
	JitEnabled   *bool     `json:"jit_enabled"`
	DefaultRole  *string   `json:"default_role"`
	ClientSecret *string   `json:"client_secret"`
	OIDC         oidcInput `json:"oidc"`
	SAML         samlInput `json:"saml"`
	Scim         scimInput `json:"scim"`
}

// oidcInput is the oidc block of the provider input, the PHP $data['oidc']:
// the issuer, the client id, the scopes, the token auth method and the
// userinfo flag. The pointers keep the absent keys apart from the empty ones
// so the service's merge leaves what the request does not carry.
type oidcInput struct {
	Issuer    *string  `json:"issuer"`
	ClientID  *string  `json:"client_id"`
	Scopes    []string `json:"scopes"`
	TokenAuth *string  `json:"token_auth"`
	Userinfo  *bool    `json:"userinfo"`
}

// samlInput is the saml block of the provider input, the PHP $data['saml']:
// the metadata import input (metadata_url or metadata_xml), the settings the
// import fills or the administrator sets by hand, the trusted certificates and
// the attribute map. The attribute map is a pointer so an absent one stays
// absent and the service never clears the stored mapping by accident.
type samlInput struct {
	MetadataURL             *string            `json:"metadata_url"`
	MetadataXML             *string            `json:"metadata_xml"`
	EntityID                *string            `json:"entity_id"`
	SSOURL                  *string            `json:"sso_url"`
	SLOURL                  *string            `json:"slo_url"`
	NameIDFormat            *string            `json:"name_id_format"`
	WantEncryptedAssertions *bool              `json:"want_encrypted_assertions"`
	AllowSHA1               *bool              `json:"allow_sha1"`
	IDPCertificates         []string           `json:"idp_certificates"`
	AttributeMap            *attributeMapInput `json:"attribute_map"`
}

// attributeMapInput is the saml.attribute_map object: the attribute names for
// email, first_name, last_name, name and subject.
type attributeMapInput struct {
	Email     *string `json:"email"`
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
	Name      *string `json:"name"`
	Subject   *string `json:"subject"`
}

// Rules validates the attribute map the way the PHP rules do: each of the five
// attribute names an optional string of at most 255 characters. The framework
// runs this only when the request carries the attribute_map key (the pointer
// is non-nil).
func (f *attributeMapInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.String, rule.Max(255)),
		rule.Field(&f.FirstName, rule.String, rule.Max(255)),
		rule.Field(&f.LastName, rule.String, rule.Max(255)),
		rule.Field(&f.Name, rule.String, rule.Max(255)),
		rule.Field(&f.Subject, rule.String, rule.Max(255)),
	)
}

// scimInput is the scim block of the provider input: the SCIM group display
// name to role mapping. A nil pointer means the key is absent and the stored
// mapping stays; the service replaces the whole mapping when it is present.
type scimInput struct {
	GroupRoles *map[string]string `json:"group_roles"`
}

// StoreProvider is the input the PHP store() validates into: the provider
// input plus the slug and the protocol, both fixed at creation.
type StoreProvider struct {
	ProviderInput
	Protocol *string `json:"protocol"`
	Slug     *string `json:"slug"`
}

// UpdateProvider is the input the PHP update() validates into: the provider
// input without the slug and the protocol (both fixed after creation). The
// storedProtocol carries the route provider's protocol so the Rules pick the
// rules of its protocol, the PHP routeProvider()?->protocol. The handler sets
// it before the validation; the binder never touches the unexported field.
type UpdateProvider struct {
	ProviderInput
	storedProtocol string
}

// --- the validation rules -----------------------------------------------------

// The regexes the PHP rules carry.
const (
	slugPattern        = `^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`
	scopePattern       = `^[\x21\x23-\x5B\x5D-\x7E]+$`
	domainPattern      = `(?i)^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`
	nameIDFormatPatter = `^urn:oasis:names:tc:SAML:[0-9.]+:nameid-format:[A-Za-z0-9]+$`
)

// Rules validates the create input the way the PHP rules(true) does: the slug
// a required unique lowercase slug, the protocol an optional oidc or saml, the
// name a required string, and — for the protocol the request carries — the
// oidc block (required, with a required issuer and client id) or the saml
// block. The common switches and the scim mapping validate the same way on
// both endpoints.
func (f *StoreProvider) Rules() validation.Rules {
	isSAML := f.Protocol != nil && *f.Protocol == ProtocolSAML

	fields := []validation.FieldRules{
		rule.Field(&f.Slug, rule.Required, rule.String, rule.Max(64),
			rule.Regex(slugPattern), rule.Unique("identity_providers", "slug")),
		rule.Field(&f.Protocol, rule.In("oidc", "saml")),
		rule.Field(&f.Name, rule.Required, rule.String, rule.Min(1), rule.Max(120)),
	}
	fields = append(fields, oidcProviderRules(&f.ProviderInput, isSAML, true)...)
	fields = append(fields, commonProviderRules(&f.ProviderInput, isSAML)...)

	return validation.For(f, fields...)
}

// Rules validates the update input the way the PHP rules(false) does: no slug
// and no protocol (both fixed after creation, so the keys are not validated
// and never reach the service), the name an optional string, and — for the
// route provider's protocol — the oidc or the saml block, every field
// optional.
func (f *UpdateProvider) Rules() validation.Rules {
	isSAML := f.storedProtocol == ProtocolSAML

	fields := []validation.FieldRules{
		rule.Field(&f.Name, rule.String, rule.Min(1), rule.Max(120)),
	}
	fields = append(fields, oidcProviderRules(&f.ProviderInput, isSAML, false)...)
	fields = append(fields, commonProviderRules(&f.ProviderInput, isSAML)...)

	return validation.For(f, fields...)
}

// oidcProviderRules builds the oidc block rules of the PHP rules(): the
// issuer, the client id, the scopes, the token auth and the userinfo flag,
// plus the top-level client secret. They apply only to the oidc protocol; the
// required flag marks the create, where the oidc block, the issuer and the
// client id are required.
func oidcProviderRules(f *ProviderInput, isSAML bool, required bool) []validation.FieldRules {
	oidcGate := !isSAML

	issuerRules := []validation.Rule{rule.String, rule.Max(255), issuerURLRule()}
	clientRules := []validation.Rule{rule.String, rule.Min(1), rule.Max(255)}
	if required {
		issuerRules = append([]validation.Rule{rule.Required}, issuerRules...)
		clientRules = append([]validation.Rule{rule.Required}, clientRules...)
	}

	return []validation.FieldRules{
		rule.Field(&f.OIDC.Issuer, rule.When(oidcGate, issuerRules...)),
		rule.Field(&f.OIDC.ClientID, rule.When(oidcGate, clientRules...)),
		rule.Field(&f.OIDC.Scopes, rule.When(oidcGate, rule.Max(20),
			rule.Each(rule.String, rule.Max(100), rule.Regex(scopePattern)))),
		rule.Field(&f.OIDC.TokenAuth, rule.When(oidcGate,
			rule.In("client_secret_basic", "client_secret_post"))),
		rule.Field(&f.OIDC.Userinfo, rule.When(oidcGate, rule.Boolean)),
		rule.Field(&f.ClientSecret, rule.When(oidcGate, rule.String, rule.Min(1), rule.Max(512))),
	}
}

// commonProviderRules builds the rules the PHP rules() carry for both
// protocols: the switches, the email domains, the scim group mapping and the
// saml block. The saml rules apply only to the saml protocol.
func commonProviderRules(f *ProviderInput, isSAML bool) []validation.FieldRules {
	return []validation.FieldRules{
		rule.Field(&f.Enabled, rule.Boolean),
		rule.Field(&f.EmailDomains, rule.Max(20),
			rule.Each(rule.String, rule.Max(253), rule.Regex(domainPattern))),
		rule.Field(&f.TrustEmail, rule.Boolean),
		rule.Field(&f.JitEnabled, rule.Boolean),
		rule.Field(&f.DefaultRole, rule.In("student", "tutor")),
		rule.Field(&f.Scim.GroupRoles, rule.Max(100), groupRolesRule{}),
		rule.Field(&f.SAML.MetadataURL, rule.When(isSAML, rule.String, rule.Max(2048), providerURLRule())),
		rule.Field(&f.SAML.MetadataXML, rule.When(isSAML, rule.String, rule.Max(2097152))),
		rule.Field(&f.SAML.EntityID, rule.When(isSAML, rule.String, rule.Max(1024))),
		rule.Field(&f.SAML.SSOURL, rule.When(isSAML, rule.String, rule.Max(2048), providerURLRule())),
		rule.Field(&f.SAML.SLOURL, rule.When(isSAML, rule.String, rule.Max(2048), providerURLRule())),
		rule.Field(&f.SAML.NameIDFormat, rule.When(isSAML, rule.String, rule.Max(255), rule.Regex(nameIDFormatPatter))),
		rule.Field(&f.SAML.WantEncryptedAssertions, rule.When(isSAML, rule.Boolean)),
		rule.Field(&f.SAML.AllowSHA1, rule.When(isSAML, rule.Boolean)),
		rule.Field(&f.SAML.IDPCertificates, rule.When(isSAML, rule.Min(1), rule.Max(10),
			rule.Each(rule.String, rule.Max(8192)))),
	}
}

// providerURLRule is the Go port of the controller's $urlRule closure: the URL
// must be an https URL (http only when the deployment allows insecure URLs)
// without credentials or fragment.
func providerURLRule() validation.Rule {
	return rule.Func(func(ctx context.Context, field validation.Field) error {
		cfg := ConfigFrom(ctx)
		if !adminURLAllowed(field.String(), cfg.AllowInsecureURLs, false) {
			return field.Fail("The URL must be an https URL without credentials or fragment.")
		}

		return nil
	})
}

// issuerURLRule is the Go port of the controller's $issuerRule closure: the
// issuer must be an https URL (http only when the deployment allows insecure
// URLs) without credentials, query or fragment.
func issuerURLRule() validation.Rule {
	return rule.Func(func(ctx context.Context, field validation.Field) error {
		cfg := ConfigFrom(ctx)
		if !adminURLAllowed(field.String(), cfg.AllowInsecureURLs, true) {
			return field.Fail("The issuer must be an https URL without credentials, query or fragment.")
		}

		return nil
	})
}

// adminURLAllowed is the Go port of the controller's $urlRule and
// $issuerRule closures: parse the URL, require an https scheme (http only when
// allowInsecure is set) and a host, and refuse credentials and fragments; the
// issuer form also refuses a query.
func adminURLAllowed(raw string, allowInsecure bool, issuer bool) bool {
	if raw == "" {
		return false
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return false
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && !(scheme == "http" && allowInsecure) {
		return false
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	if issuer && parsed.RawQuery != "" {
		return false
	}

	return true
}

// groupRolesRule is the Go port of the PHP scim.group_roles closure: every
// group display name must be a non-empty string of at most 255 characters and
// map to student or tutor; no group can grant another role.
type groupRolesRule struct{}

// Validate answers the rule's outcome over the submitted mapping.
func (groupRolesRule) Validate(ctx context.Context, field validation.Field) error {
	for name, role := range groupRoleEntries(field) {
		if strings.TrimSpace(name) == "" || len([]rune(name)) > 255 || !slices.Contains(GroupRoleMappable, role) {
			return field.Fail("Map the display name of a group to student or tutor; no group can grant another role.")
		}
	}

	return nil
}

// groupRoleEntries answers the submitted group mapping as a string map, from
// the bound value or the raw decoded one.
func groupRoleEntries(field validation.Field) map[string]string {
	switch typed := field.Value.(type) {
	case map[string]string:
		return typed
	case map[string]any:
		out := make(map[string]string, len(typed))
		for name, role := range typed {
			if text, ok := role.(string); ok {
				out[name] = text
			}
		}

		return out
	}

	if bound, ok := field.Bound(); ok {
		if typed, ok := bound.(map[string]string); ok {
			return typed
		}
	}

	return nil
}

// --- the input to the service -------------------------------------------------

// toData converts the create input into the ProviderData the service creates
// the provider from.
func (f *StoreProvider) toData() ProviderData {
	data := ProviderData{
		Protocol:     f.Protocol,
		Slug:         f.Slug,
		Name:         f.Name,
		Enabled:      f.Enabled,
		TrustEmail:   f.TrustEmail,
		JitEnabled:   f.JitEnabled,
		DefaultRole:  f.DefaultRole,
		ClientSecret: f.ClientSecret,
	}
	f.fillShared(&data)

	return data
}

// toData converts the update input into the ProviderData the service changes
// the provider with. The slug and the protocol are absent: they are fixed
// after creation.
func (f *UpdateProvider) toData() ProviderData {
	data := ProviderData{
		Name:         f.Name,
		Enabled:      f.Enabled,
		TrustEmail:   f.TrustEmail,
		JitEnabled:   f.JitEnabled,
		DefaultRole:  f.DefaultRole,
		ClientSecret: f.ClientSecret,
	}
	f.fillShared(&data)

	return data
}

// fillShared copies the fields the create and the update input share into the
// ProviderData. The nested blocks stay nil when the request does not carry
// them, so the service leaves what it does not carry; the merge functions
// treat an empty block like an absent one either way.
func (f *ProviderInput) fillShared(data *ProviderData) {
	if f.EmailDomains != nil {
		domains := f.EmailDomains
		data.EmailDomains = &domains
	}
	if f.Scim.GroupRoles != nil {
		data.ScimGroupRoles = f.Scim.GroupRoles
	}
	if oidc := oidcToMap(f.OIDC); len(oidc) > 0 {
		data.OIDC = oidc
	}
	if saml := samlToMap(f.SAML); len(saml) > 0 {
		data.SAML = saml
	}
}

// oidcToMap converts the oidc input into the map the service merges, keeping
// only the keys the request carries.
func oidcToMap(f oidcInput) map[string]any {
	out := map[string]any{}
	if f.Issuer != nil {
		out["issuer"] = *f.Issuer
	}
	if f.ClientID != nil {
		out["client_id"] = *f.ClientID
	}
	if f.Scopes != nil {
		// The service merges the scopes through a []any assertion, the way
		// the decoded request body carries them.
		scopes := make([]any, len(f.Scopes))
		for i, scope := range f.Scopes {
			scopes[i] = scope
		}
		out["scopes"] = scopes
	}
	if f.TokenAuth != nil {
		out["token_auth"] = *f.TokenAuth
	}
	if f.Userinfo != nil {
		out["userinfo"] = *f.Userinfo
	}

	return out
}

// samlToMap converts the saml input into the map the service imports and
// merges, keeping only the keys the request carries. The attribute map stays
// out when the request does not carry it, so the service never clears the
// stored mapping by accident.
func samlToMap(f samlInput) map[string]any {
	out := map[string]any{}
	if f.MetadataURL != nil {
		out["metadata_url"] = *f.MetadataURL
	}
	if f.MetadataXML != nil {
		out["metadata_xml"] = *f.MetadataXML
	}
	if f.EntityID != nil {
		out["entity_id"] = *f.EntityID
	}
	if f.SSOURL != nil {
		out["sso_url"] = *f.SSOURL
	}
	if f.SLOURL != nil {
		out["slo_url"] = *f.SLOURL
	}
	if f.NameIDFormat != nil {
		out["name_id_format"] = *f.NameIDFormat
	}
	if f.WantEncryptedAssertions != nil {
		out["want_encrypted_assertions"] = *f.WantEncryptedAssertions
	}
	if f.AllowSHA1 != nil {
		out["allow_sha1"] = *f.AllowSHA1
	}
	if f.IDPCertificates != nil {
		// The service imports the certificates through a []any assertion, the
		// way the decoded request body carries them.
		certs := make([]any, len(f.IDPCertificates))
		for i, cert := range f.IDPCertificates {
			certs[i] = cert
		}
		out["idp_certificates"] = certs
	}
	if f.AttributeMap != nil {
		out["attribute_map"] = attributeMapToMap(*f.AttributeMap)
	}

	return out
}

// attributeMapToMap converts the attribute map input into the map the service
// filters, keeping only the keys the request carries.
func attributeMapToMap(f attributeMapInput) map[string]any {
	out := map[string]any{}
	if f.Email != nil {
		out["email"] = *f.Email
	}
	if f.FirstName != nil {
		out["first_name"] = *f.FirstName
	}
	if f.LastName != nil {
		out["last_name"] = *f.LastName
	}
	if f.Name != nil {
		out["name"] = *f.Name
	}
	if f.Subject != nil {
		out["subject"] = *f.Subject
	}

	return out
}

// --- the handlers -------------------------------------------------------------

// AdminProviderIndex answers GET api/admin/identity/providers, the Go port of
// ProviderController@index: the tenant's identity providers ordered by name,
// each in the present() shape. The provider rows live in the tenant's own
// database, so another tenant's providers never appear here.
func AdminProviderIndex(r *web.Request) *web.Response {
	rows, err := model.Query[IdentityProvider]().
		OrderBy("name").
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	providers := make([]map[string]any, 0, len(rows))
	for i := range rows {
		presented, err := presentProvider(r, &rows[i])
		if err != nil {
			return web.Fail(err)
		}
		providers = append(providers, presented)
	}

	// The PHP sendResponse carries the empty default message.
	return compat.OK(providers, "")
}

// AdminProviderStore answers POST api/admin/identity/providers, the Go port of
// ProviderController@store: it validates the input, creates the provider
// through the provider service and answers the present() shape behind the PHP
// success envelope with the "Identity provider created." message and the 201.
// The max-providers limit and the "enabling needs everything" check answer the
// service's 422.
func AdminProviderStore(r *web.Request) *web.Response {
	form, err := r.Validate[StoreProvider]()
	if err != nil {
		return web.Fail(err)
	}

	provider, err := Create(r, form.toData())
	if err != nil {
		return web.Fail(err)
	}

	presented, err := presentProvider(r, provider)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(presented, compat.T(r.Context(), "Identity provider created.", nil)).
		WithStatus(compat.StatusCreated)
}

// AdminProviderShow answers GET api/admin/identity/providers/{provider}, the
// Go port of ProviderController@show: the route provider in the present()
// shape. A missing or non-uuid provider answers the 404 the PHP find() does.
func AdminProviderShow(r *web.Request) *web.Response {
	provider, err := model.FromRoute[IdentityProvider](r, "provider")
	if err != nil {
		return web.Fail(err)
	}

	presented, err := presentProvider(r, &provider)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(presented, "")
}

// AdminProviderUpdate answers PUT api/admin/identity/providers/{provider}, the
// Go port of ProviderController@update: it loads the route provider, validates
// the input against the rules of its protocol, changes the provider through
// the provider service and answers the present() shape behind the PHP success
// envelope with the "Identity provider updated." message. The slug and the
// protocol are fixed after creation: the update rules do not carry them, so
// they never reach the service.
func AdminProviderUpdate(r *web.Request) *web.Response {
	provider, err := model.FromRoute[IdentityProvider](r, "provider")
	if err != nil {
		return web.Fail(err)
	}

	var form UpdateProvider
	form.storedProtocol = provider.Protocol
	if err := r.ValidateInto(&form); err != nil {
		return web.Fail(err)
	}

	updated, err := Update(r, &provider, form.toData())
	if err != nil {
		return web.Fail(err)
	}

	presented, err := presentProvider(r, updated)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(presented, compat.T(r.Context(), "Identity provider updated.", nil))
}

// --- the remaining admin actions (task 101413) --------------------------------

// RefreshProviderMetadata is the input the PHP refreshMetadata() validates
// into: accept_changes, an optional boolean. An administrator's decision:
// apply a changed entity id and replace the trusted certificates with the
// ones the metadata lists.
type RefreshProviderMetadata struct {
	AcceptChanges *bool `json:"accept_changes"`
}

// Rules validates the input the way the PHP rule does: accept_changes an
// optional boolean. The pointer keeps the absent key apart from an explicit
// false; the handler treats both as "do not accept".
func (f *RefreshProviderMetadata) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.AcceptChanges, rule.Boolean),
	)
}

// RotateSpKeysInput is the input the PHP rotateSpKeys() validates into: the
// step of the two-step service provider key rotation, prepare or promote.
type RotateSpKeysInput struct {
	Step string `json:"step"`
}

// Rules validates the input the way the PHP rule does: step a required
// prepare or promote.
func (f *RotateSpKeysInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Step, rule.Required, rule.In("prepare", "promote")),
	)
}

// AdminProviderDestroy answers DELETE api/admin/identity/providers/{provider},
// the Go port of ProviderController@destroy: it deletes the route provider
// through the provider service — its SCIM tokens stop working with it and the
// account links cascade, the accounts themselves stay — and answers the PHP
// sendSuccess confirmation envelope: the message without a data key.
func AdminProviderDestroy(r *web.Request) *web.Response {
	provider, err := model.FromRoute[IdentityProvider](r, "provider")
	if err != nil {
		return web.Fail(err)
	}

	if err := Delete(r, &provider); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, compat.T(r.Context(), "Identity provider deleted.", nil))
}

// AdminProviderRefreshMetadata answers POST
// api/admin/identity/providers/{provider}/metadata/refresh, the Go port of
// ProviderController@refreshMetadata: it loads the route provider, validates
// the optional accept_changes flag, refuses the refresh of a provider that is
// not a SAML provider with a metadata URL (the PHP sendError 422), and
// otherwise re-fetches the IdP metadata through the provider service and
// answers the {status, added, removed, reason} shape behind the PHP success
// envelope with the "Metadata refreshed." message. The service dispatches
// SamlMetadataNeedsAttention in-process when the refresh finds a change it
// will not apply on its own; no listener exists yet
// (port/packages/identity/deviations.md).
func AdminProviderRefreshMetadata(r *web.Request) *web.Response {
	provider, err := model.FromRoute[IdentityProvider](r, "provider")
	if err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[RefreshProviderMetadata]()
	if err != nil {
		return web.Fail(err)
	}

	if provider.Protocol != ProtocolSAML || samlString(providerSaml(&provider), "metadata_url") == "" {
		return compat.Error(http.StatusUnprocessableEntity, "Only SAML providers with a metadata URL can be refreshed.", nil)
	}

	acceptChanges := form.AcceptChanges != nil && *form.AcceptChanges
	result, err := RefreshMetadata(r, &provider, acceptChanges, "user")
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(result, compat.T(r.Context(), "Metadata refreshed.", nil))
}

// AdminProviderRotateSpKeys answers POST
// api/admin/identity/providers/{provider}/sp-keys/rotate, the Go port of
// ProviderController@rotateSpKeys: it loads the route provider, validates the
// step and runs the two-step service provider key rotation through the
// provider service — prepare generates the next key pair and publishes it in
// the SP metadata next to the current one, promote makes it the current pair
// once the identity provider has imported it — and answers the
// {fingerprint, step} shape behind the PHP success envelope with the
// "Service provider keys rotated." message.
func AdminProviderRotateSpKeys(r *web.Request) *web.Response {
	provider, err := model.FromRoute[IdentityProvider](r, "provider")
	if err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[RotateSpKeysInput]()
	if err != nil {
		return web.Fail(err)
	}

	result, err := RotateSpKeys(r, &provider, form.Step)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(result, compat.T(r.Context(), "Service provider keys rotated.", nil))
}

// --- the presentation ---------------------------------------------------------

// presentProvider is the Go port of ProviderController::present: the provider
// in the admin shape. The client secret is write-only — the shape says whether
// one is set and, for long secrets, its last four characters — and the private
// SAML keys never leave the API.
func presentProvider(r *web.Request, p *IdentityProvider) (map[string]any, error) {
	origin := schemeAndHost(r)

	out := map[string]any{
		"id":                   p.ID.String(),
		"slug":                 p.Slug,
		"name":                 p.Name,
		"protocol":             p.Protocol,
		"enabled":              p.Enabled,
		"email_domains":        emailDomainsValue(p),
		"trust_email":          p.TrustEmail,
		"jit_enabled":          p.JitEnabled,
		"default_role":         p.DefaultRole,
		"oidc":                 presentOIDC(p),
		"saml":                 presentSAML(r, p),
		"scim":                 presentSCIM(r, p),
		"metadata_refreshed_at": iso8601Ptr(p.MetadataRefreshedAt),
		"client_secret_set":    p.OIDCClientSecret != nil,
		"client_secret_hint":   p.OIDCSecretHint,
		"redirect_uri":         presentRedirectURI(p, origin),
		"last_login_at":        iso8601Ptr(p.LastLoginAt),
		"last_error":           p.LastError,
		"created_at":           iso8601Time(p.CreatedAt),
		"updated_at":           iso8601Time(p.UpdatedAt),
	}

	return out, nil
}

// presentOIDC is the oidc section of the present() shape, nil for the saml
// protocol.
func presentOIDC(p *IdentityProvider) any {
	if p.Protocol != ProtocolOIDC {
		return nil
	}

	oidc := derefAnyMap(p.OIDC)

	return map[string]any{
		"issuer":     nullableAny(oidc, "issuer"),
		"client_id":  nullableAny(oidc, "client_id"),
		"scopes":     scopesValue(oidc),
		"token_auth": tokenAuthValue(oidc),
		"userinfo":   toBool(oidc["userinfo"]),
	}
}

// presentSAML is the Go port of ProviderController::presentSaml: the saml
// section of the present() shape, nil for the oidc protocol. The private keys
// never leave the API; the shape carries the settings, the trusted
// certificates and what to give the identity provider.
func presentSAML(r *web.Request, p *IdentityProvider) any {
	if p.Protocol != ProtocolSAML {
		return nil
	}

	saml := derefAnyMapPtr(p.SAML)
	if saml == nil {
		saml = map[string]any{}
	}
	urls := SpUrlsFor(p, SamlContextFromRequest(r))

	certs := make([]map[string]any, 0)
	for _, cert := range certMaps(p.SAMLIDPCerts) {
		source := cert["source"]
		if source == nil {
			source = "metadata"
		}
		certs = append(certs, map[string]any{
			"fingerprint": cert["fingerprint"],
			"not_before":  cert["not_before"],
			"not_after":   cert["not_after"],
			"added_at":    cert["added_at"],
			"source":      source,
		})
	}

	return map[string]any{
		"entity_id":                nullableAny(saml, "entity_id"),
		"sso_url":                  nullableAny(saml, "sso_url"),
		"slo_url":                  nullableAny(saml, "slo_url"),
		"metadata_url":             nullableAny(saml, "metadata_url"),
		"name_id_format":           nullableAny(saml, "name_id_format"),
		"want_encrypted_assertions": toBool(saml["want_encrypted_assertions"]),
		"allow_sha1":               toBool(saml["allow_sha1"]),
		"attribute_map":            attributeMapValue(saml),
		"idp_certificates":         certs,
		"sp": map[string]any{
			"entity_id":                   urls.EntityID,
			"metadata_url":                urls.MetadataURL,
			"acs_url":                     urls.AcURL,
			"slo_url":                     urls.SLOURL,
			"certificate_fingerprint":     fingerprintOrNull(p.SAMLSPCert),
			"next_certificate_fingerprint": fingerprintOrNull(p.SAMLSPNextCert),
		},
	}
}

// presentSCIM is the scim section of the present() shape: the tenant URL to
// enter in the identity provider's SCIM settings, the group role mapping and
// the number of active SCIM tokens.
func presentSCIM(r *web.Request, p *IdentityProvider) map[string]any {
	groupRoles := map[string]string{}
	if p.ScimGroupRoles != nil {
		groupRoles = p.ScimGroupRoles.V
	}

	metas, err := NewScimTokenService().List(r, p)
	if err != nil {
		// The PHP list() answers the rows or throws; the port answers the
		// empty count when the service user is gone.
		metas = nil
	}

	active := 0
	now := time.Now()
	for _, meta := range metas {
		if meta.Token != nil && !meta.Token.Revoked && meta.Token.ExpiresAt != nil && meta.Token.ExpiresAt.After(now) {
			active++
		}
	}

	return map[string]any{
		"base_url":      schemeAndHost(r) + "/api/scim/v2",
		"group_roles":   groupRoles,
		"active_tokens": active,
	}
}

// presentRedirectURI is the redirect_uri of the present() shape: the URL to
// register at the provider, oidc only.
func presentRedirectURI(p *IdentityProvider, origin string) any {
	if p.Protocol != ProtocolOIDC {
		return nil
	}

	return origin + "/api/identity/oidc/" + p.Slug + "/callback"
}

// schemeAndHost answers the request's scheme and host, the PHP
// getSchemeAndHttpHost().
func schemeAndHost(r *web.Request) string {
	scheme := "http"
	if r.IsSecure() {
		scheme = "https"
	}

	return scheme + "://" + r.Host
}

// emailDomainsValue answers the email_domains of the present() shape, the
// empty list when the provider carries none.
func emailDomainsValue(p *IdentityProvider) []string {
	if p.EmailDomains == nil {
		return []string{}
	}

	return p.EmailDomains.V
}

// nullableAny answers a map value or nil, the PHP $map[key] ?? null.
func nullableAny(m map[string]any, key string) any {
	if value, ok := m[key]; ok && value != nil {
		return value
	}

	return nil
}

// scopesValue answers the scopes of the oidc section, the empty list when the
// provider carries none.
func scopesValue(m map[string]any) any {
	if value, ok := m["scopes"]; ok && value != nil {
		return value
	}

	return []any{}
}

// tokenAuthValue answers the token_auth of the oidc section, the
// client_secret_basic default when the provider carries none.
func tokenAuthValue(m map[string]any) string {
	if value, ok := m["token_auth"].(string); ok && value != "" {
		return value
	}

	return "client_secret_basic"
}

// attributeMapValue answers the attribute_map of the saml section as an
// object, the empty one when the provider carries none.
func attributeMapValue(saml map[string]any) any {
	if value, ok := saml["attribute_map"].(map[string]any); ok {
		return value
	}

	return map[string]any{}
}

// fingerprintOrNull answers the SHA-256 fingerprint of a certificate, nil for
// a missing or empty one, the PHP $fingerprint closure.
func fingerprintOrNull(cert *string) any {
	if cert != nil && *cert != "" {
		return SamlFingerprint(*cert)
	}

	return nil
}

// iso8601Time answers a timestamp as an ISO 8601 string, the PHP
// toIso8601String().
func iso8601Time(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05-07:00")
}

// iso8601Ptr answers an optional timestamp as an ISO 8601 string or nil.
func iso8601Ptr(t *time.Time) any {
	if t == nil {
		return nil
	}

	return iso8601Time(*t)
}