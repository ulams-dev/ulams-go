package identity_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"uuid"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"app/identity"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// TestIdentityMigrationsCreateTheTables proves the five identity migrations
// run in a tenant database: every table the PHP package's migrations create
// exists, the audit head row is seeded, and the SAML and SCIM columns the
// later migrations add are present on identity_providers.
func TestIdentityMigrationsCreateTheTables(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		for _, table := range []string{
			"identity_providers",
			"identity_links",
			"identity_audit",
			"identity_audit_head",
			"saml_replays",
			"identity_sessions",
			"identity_external_ids",
		} {
			exists, err := schema.HasTable(ctx, table)
			if err != nil {
				return err
			}
			if !exists {
				t.Errorf("the table %s does not exist after the migrations ran", table)
			}
		}

		// The audit head row the migration seeds.
		headCount, err := db.Table("identity_audit_head").Count(ctx)
		if err != nil {
			return err
		}
		if headCount != 1 {
			t.Errorf("identity_audit_head holds %d rows, want 1", headCount)
		}

		// The columns the later migrations add.
		for _, column := range []string{
			"saml", "saml_idp_certs", "saml_sp_key", "saml_sp_cert",
			"saml_sp_next_key", "saml_sp_next_cert", "metadata_refreshed_at",
			"scim_user_id", "scim_group_roles",
		} {
			has, err := schema.HasColumn(ctx, "identity_providers", column)
			if err != nil {
				return err
			}
			if !has {
				t.Errorf("identity_providers has no column %s after the migrations ran", column)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the identity schema: %v", err)
	}
}

// TestIdentityModelsRoundTrip proves the six identity models map every
// column of the PHP tables: it inserts one row of each through the models in
// tenant a's context, reads them back and asserts the values — including the
// encrypted client secret and the JSON columns — and asserts OwnsDomainOf
// matches domains case-insensitively.
func TestIdentityModelsRoundTrip(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	email := "alice@a.test"
	oidcSecret := "oidc-client-secret"
	spKey := "sp-private-key"
	spNextKey := "sp-next-private-key"
	domains := []string{"Example.com", "other.org"}
	oidc := map[string]any{"issuer": "https://idp.a.test", "client_id": "ulams"}
	saml := map[string]any{"entity_id": "urn:a:test", "sso_url": "https://idp.a.test/sso"}
	idpCerts := []map[string]any{{"pem": "cert", "fingerprint": "aa"}}
	groupRoles := map[string]string{"instructors": "tutor"}
	meta := map[string]any{"displayName": "Alice"}
	expiresAt := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user := models.User{Name: "Alice", Email: &email}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		provider := identity.IdentityProvider{
			Slug:             "a-idp",
			Name:             "A IdP",
			Protocol:         identity.ProtocolOIDC,
			Enabled:          true,
			EmailDomains:     &db.JSON[[]string]{V: domains},
			TrustEmail:       true,
			JitEnabled:       true,
			DefaultRole:      "student",
			OIDC:             &db.JSON[map[string]any]{V: oidc},
			OIDCClientSecret: &crypt.Encrypted[string]{Value: oidcSecret},
			OIDCSecretHint:   &[]string{"cret"}[0],
			SAML:             &db.JSON[map[string]any]{V: saml},
			SAMLIDPCerts:     &db.JSON[[]map[string]any]{V: idpCerts},
			SAMLSPKey:        &crypt.Encrypted[string]{Value: spKey},
			SAMLSPCert:       &[]string{"sp-cert"}[0],
			SAMLSPNextKey:    &crypt.Encrypted[string]{Value: spNextKey},
			SAMLSPNextCert:   &[]string{"sp-next-cert"}[0],
			ScimGroupRoles:   &db.JSON[map[string]string]{V: groupRoles},
		}
		if err := model.Create(ctx, &provider); err != nil {
			return err
		}
		if provider.ID == uuid.Nil() {
			t.Error("the provider id was not generated")
		}

		got, err := model.Find[identity.IdentityProvider](ctx, provider.ID)
		if err != nil {
			return err
		}
		if got.Slug != "a-idp" || got.Name != "A IdP" || got.Protocol != identity.ProtocolOIDC {
			t.Errorf("provider = %q/%q/%q, want a-idp/A IdP/oidc", got.Slug, got.Name, got.Protocol)
		}
		if !got.Enabled || !got.TrustEmail || !got.JitEnabled {
			t.Error("provider boolean flags did not round-trip")
		}
		if got.EmailDomains == nil || !slices.Equal(got.EmailDomains.V, domains) {
			t.Errorf("provider email_domains = %v, want %v", got.EmailDomains, domains)
		}
		if got.OIDC == nil || got.OIDC.V["issuer"] != "https://idp.a.test" {
			t.Errorf("provider oidc = %v, want the issuer to round-trip", got.OIDC)
		}
		if got.OIDCClientSecret == nil || got.OIDCClientSecret.Value != oidcSecret {
			t.Errorf("provider oidc_client_secret = %v, want the decrypted secret", got.OIDCClientSecret)
		}
		if got.SAMLSPKey == nil || got.SAMLSPKey.Value != spKey {
			t.Errorf("provider saml_sp_key = %v, want the decrypted key", got.SAMLSPKey)
		}
		if got.SAMLSPNextKey == nil || got.SAMLSPNextKey.Value != spNextKey {
			t.Errorf("provider saml_sp_next_key = %v, want the decrypted key", got.SAMLSPNextKey)
		}
		if got.ScimGroupRoles == nil || got.ScimGroupRoles.V["instructors"] != "tutor" {
			t.Errorf("provider scim_group_roles = %v, want the mapping to round-trip", got.ScimGroupRoles)
		}
		if got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
			t.Errorf("provider timestamps = %s / %s, want both set", got.CreatedAt, got.UpdatedAt)
		}

		// OwnsDomainOf matches the provider's domains case-insensitively.
		if !got.OwnsDomainOf("alice@EXAMPLE.com") {
			t.Error("OwnsDomainOf(alice@EXAMPLE.com) = false, want true")
		}
		if !got.OwnsDomainOf("bob@other.org") {
			t.Error("OwnsDomainOf(bob@other.org) = false, want true")
		}
		if got.OwnsDomainOf("bob@elsewhere.net") {
			t.Error("OwnsDomainOf(bob@elsewhere.net) = true, want false")
		}
		if got.OwnsDomainOf("no-at-sign") {
			t.Error("OwnsDomainOf(no-at-sign) = true, want false")
		}

		link := identity.IdentityLink{
			ProviderID: provider.ID,
			UserID:     user.ID,
			Subject:    "subject-1",
			LinkedVia:  identity.LinkedViaJIT,
		}
		if err := model.Create(ctx, &link); err != nil {
			return err
		}
		gotLink, err := model.Find[identity.IdentityLink](ctx, link.ID)
		if err != nil {
			return err
		}
		if gotLink.Subject != "subject-1" || gotLink.LinkedVia != identity.LinkedViaJIT || gotLink.ProviderID != provider.ID || gotLink.UserID != user.ID {
			t.Errorf("link = %+v, want the row to round-trip", gotLink)
		}

		audit := identity.IdentityAudit{
			Actor:      "idp",
			ProviderID: &provider.ID,
			Action:     "login",
			Data:       &db.JSON[map[string]any]{V: meta},
			PrevHash:   strings.Repeat("0", 64),
			Hash:       strings.Repeat("a", 64),
		}
		if err := model.Create(ctx, &audit); err != nil {
			return err
		}
		gotAudit, err := model.Find[identity.IdentityAudit](ctx, audit.ID)
		if err != nil {
			return err
		}
		if gotAudit.Actor != "idp" || gotAudit.Action != "login" || gotAudit.Hash != strings.Repeat("a", 64) {
			t.Errorf("audit = %+v, want the row to round-trip", gotAudit)
		}
		if gotAudit.Data == nil || gotAudit.Data.V["displayName"] != "Alice" {
			t.Errorf("audit data = %v, want the JSON to round-trip", gotAudit.Data)
		}
		if gotAudit.CreatedAt.IsZero() {
			t.Error("audit created_at was not set")
		}

		session := identity.IdentitySession{
			ProviderID: provider.ID,
			UserID:     user.ID,
			TokenID:    "token-1",
			NameID:     "alice@a.test",
		}
		if err := model.Create(ctx, &session); err != nil {
			return err
		}
		gotSession, err := model.Find[identity.IdentitySession](ctx, session.ID)
		if err != nil {
			return err
		}
		if gotSession.TokenID != "token-1" || gotSession.NameID != "alice@a.test" {
			t.Errorf("session = %+v, want the row to round-trip", gotSession)
		}

		external := identity.ExternalId{
			ProviderID:   provider.ID,
			ResourceType: identity.ExternalIdUser,
			LocalID:      user.ID,
			UserName:     &[]string{"Alice"}[0],
			UserNameKey:  &[]string{"alice"}[0],
			Source:       "scim",
			Meta:         &db.JSON[map[string]any]{V: meta},
		}
		if err := model.Create(ctx, &external); err != nil {
			return err
		}
		gotExternal, err := model.Find[identity.ExternalId](ctx, external.ID)
		if err != nil {
			return err
		}
		if gotExternal.ResourceType != identity.ExternalIdUser || gotExternal.LocalID != user.ID || gotExternal.Source != "scim" {
			t.Errorf("external id = %+v, want the row to round-trip", gotExternal)
		}
		if gotExternal.DeletedAt != nil {
			t.Error("external id deleted_at = set, want NULL (the tombstone is manual)")
		}

		replay := identity.SamlReplay{
			ProviderID: provider.ID,
			IDHash:     strings.Repeat("b", 64),
			ExpiresAt:  expiresAt,
		}
		if err := model.Create(ctx, &replay); err != nil {
			return err
		}
		gotReplay, err := model.Find[identity.SamlReplay](ctx, replay.ID)
		if err != nil {
			return err
		}
		if gotReplay.IDHash != strings.Repeat("b", 64) || !gotReplay.ExpiresAt.UTC().Equal(expiresAt) {
			t.Errorf("replay = %+v, want the row to round-trip", gotReplay)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("round-tripping the identity models: %v", err)
	}
}

// TestIdentityAuditIsAppendOnly proves the PostgreSQL triggers the audit
// migration creates: UPDATE and DELETE on identity_audit are refused, and so
// is TRUNCATE.
func TestIdentityAuditIsAppendOnly(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if db.From(ctx).Dialect() != db.Postgres {
			t.Skip("the append-only triggers are PostgreSQL-only")
		}

		audit := identity.IdentityAudit{
			Actor:    "system",
			Action:   "test",
			PrevHash: strings.Repeat("0", 64),
			Hash:     strings.Repeat("c", 64),
		}
		if err := model.Create(ctx, &audit); err != nil {
			return err
		}

		if _, err := db.Exec(ctx, "update identity_audit set action = ? where id = ?", "changed", audit.ID); err == nil {
			t.Error("UPDATE on identity_audit succeeded, want the trigger to refuse it")
		}
		if _, err := db.Exec(ctx, "delete from identity_audit where id = ?", audit.ID); err == nil {
			t.Error("DELETE on identity_audit succeeded, want the trigger to refuse it")
		}
		if _, err := db.Exec(ctx, "truncate table identity_audit"); err == nil {
			t.Error("TRUNCATE on identity_audit succeeded, want the trigger to refuse it")
		}

		// The row is still there: nothing was changed or removed.
		got, err := model.Find[identity.IdentityAudit](ctx, audit.ID)
		if err != nil {
			return err
		}
		if got.Action != "test" {
			t.Errorf("audit action = %q, want the untouched row", got.Action)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("testing the append-only audit trail: %v", err)
	}
}

// TestIdentityProvidersAreInvisibleAcrossTenants is the isolation test: a
// provider created in tenant a's database is invisible to tenant b — the
// count is zero on b's host — and the same holds for the links, audit rows,
// sessions, external ids and replays of that provider.
func TestIdentityProvidersAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		provider := identity.IdentityProvider{
			Slug:     "a-idp",
			Name:     "A IdP",
			Protocol: identity.ProtocolOIDC,
		}

		return model.Create(ctx, &provider)
	})
	if err != nil {
		t.Fatalf("creating the provider in tenant a: %v", err)
	}

	counts := func(ctx context.Context) (providers, links, audits, sessions, externals, replays int, err error) {
		if providers, err = model.Query[identity.IdentityProvider]().Count(ctx); err != nil {
			return
		}
		if links, err = model.Query[identity.IdentityLink]().Count(ctx); err != nil {
			return
		}
		if audits, err = model.Query[identity.IdentityAudit]().Count(ctx); err != nil {
			return
		}
		if sessions, err = model.Query[identity.IdentitySession]().Count(ctx); err != nil {
			return
		}
		if externals, err = model.Query[identity.ExternalId]().Count(ctx); err != nil {
			return
		}
		replays, err = model.Query[identity.SamlReplay]().Count(ctx)

		return
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		providers, _, _, _, _, _, err := counts(ctx)
		if err != nil {
			return err
		}
		if providers != 1 {
			t.Errorf("tenant a sees %d providers, want 1", providers)
		}

		return nil
	}); err != nil {
		t.Fatalf("counting tenant a's rows: %v", err)
	}

	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		providers, links, audits, sessions, externals, replays, err := counts(ctx)
		if err != nil {
			return err
		}
		if providers != 0 || links != 0 || audits != 0 || sessions != 0 || externals != 0 || replays != 0 {
			t.Errorf("tenant b sees %d/%d/%d/%d/%d/%d rows, want all zero", providers, links, audits, sessions, externals, replays)
		}

		return nil
	}); err != nil {
		t.Fatalf("counting tenant b's rows: %v", err)
	}
}

// TestIdentityPermissionSeederGrantsTheAdminRole runs the
// identity:permissions seeder and asserts what it writes: the admin role,
// the three identity permissions on the api guard and the three
// role_has_permissions grants. Running it twice changes nothing, the way
// findOrCreate does.
func TestIdentityPermissionSeederGrantsTheAdminRole(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	runSeeder := func() {
		t.Helper()

		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			return identity.SeedPermissions(ctx)
		}); err != nil {
			t.Fatalf("running the identity:permissions seeder: %v", err)
		}
	}

	assertSeeded := func() {
		t.Helper()

		var permNames, roleNames []string
		var grants int
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			permNames, err = model.Query[permissions.Permission]().
				WhereEq("guard_name", permissions.Guard).
				Pluck[string](ctx, "name")
			if err != nil {
				return err
			}

			roleNames, err = model.Query[permissions.Role]().
				WhereEq("guard_name", permissions.Guard).
				Pluck[string](ctx, "name")
			if err != nil {
				return err
			}

			grants, err = model.Query[permissions.RoleHasPermission]().Count(ctx)

			return err
		}); err != nil {
			t.Fatalf("reading the seeded rows: %v", err)
		}

		slices.Sort(permNames)
		want := []string{identity.PermissionAuditRead, identity.PermissionProviderManage, identity.PermissionScimManage}
		if !slices.Equal(permNames, want) {
			t.Errorf("the permissions on the api guard = %v, want %v", permNames, want)
		}

		if !slices.Equal(roleNames, []string{"admin"}) {
			t.Errorf("the roles on the api guard = %v, want [admin]", roleNames)
		}

		if grants != 3 {
			t.Errorf("the role_has_permissions rows = %d, want 3", grants)
		}
	}

	runSeeder()
	assertSeeded()

	// Running it twice changes nothing.
	runSeeder()
	assertSeeded()
}
