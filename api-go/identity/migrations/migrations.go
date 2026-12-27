// Package migrations holds the identity package's database migrations. The
// columns follow the PHP schema's naming exactly. Every migration guards on
// the table's (or column's) absence, the way the tenancy, permissions and
// tags packages' migrations do, so running it against a database the PHP
// application already migrated is a no-op.
package migrations

import (
	"context"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createIdentityProvidersTable creates the identity_providers and
// identity_links tables, as the PHP migration
// 2026_10_26_100000_create_identity_providers_table does: the tenant's
// single sign-on providers (UUID primary key, the protocol and e-mail
// settings, the encrypted OIDC client secret) and the links between their
// subjects and local users.
func createIdentityProvidersTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "identity_providers")
	if err != nil {
		return err
	}

	if !exists {
		err = schema.Create(ctx, "identity_providers", func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.String("slug").Length(64).Unique()
			table.String("name").Length(120)
			// oidc now; saml in a later milestone
			table.String("protocol").Length(16)
			table.Boolean("enabled").Default(false)
			// domains of the organisation, e.g. ["example.com"]; used to
			// decide who may be linked by e-mail
			table.JSON("email_domains").Nullable()
			// the provider is authoritative for e-mail addresses of
			// email_domains (allows linking an existing account)
			table.Boolean("trust_email").Default(false)
			// create an account on first sign-in
			table.Boolean("jit_enabled").Default(true)
			table.String("default_role").Length(16).Default("student")
			// issuer, client_id, scopes, token_auth, userinfo
			table.JSON("oidc").Nullable()
			table.Text("oidc_client_secret").Nullable()
			table.String("oidc_secret_hint").Length(8).Nullable()
			table.Timestamp("last_login_at").Nullable()
			table.String("last_error").Length(255).Nullable()
			table.Timestamps()
		})
		if err != nil {
			return err
		}
	}

	exists, err = schema.HasTable(ctx, "identity_links")
	if err != nil {
		return err
	}

	if !exists {
		err = schema.Create(ctx, "identity_links", func(table *schema.Blueprint) {
			table.ID()
			table.ForeignUUID("provider_id").References("identity_providers").CascadeOnDelete()
			table.ForeignID("user_id").Constrained().CascadeOnDelete()
			// the `sub` of the ID token: stable for a person at one provider
			table.String("subject").Length(255)
			table.String("email_at_link").Length(255).Nullable()
			// jit | email_trust | password_confirm | admin | scim
			table.String("linked_via").Length(24)
			table.Timestamps()

			table.Unique("provider_id", "subject")
			table.Unique("provider_id", "user_id")
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// immutableAuditFunction is the PostgreSQL trigger function that makes the
// audit trail append-only, the PHP migration's DB::unprepared block.
const immutableAuditFunction = `CREATE OR REPLACE FUNCTION identity_audit_immutable() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'identity_audit is append-only (% is not allowed)', TG_OP USING ERRCODE = 'integrity_constraint_violation';
END;
$$ LANGUAGE plpgsql`

// createIdentityAuditTables creates the identity_audit and
// identity_audit_head tables, as the PHP migration
// 2026_10_26_100100_create_identity_audit_tables does: the tamper-evident,
// hash-chained audit trail (no foreign keys, rows outlive providers and
// users), the head row that serialises writers, and — on PostgreSQL — the
// trigger function and the two triggers that reject UPDATE, DELETE and
// TRUNCATE.
func createIdentityAuditTables(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "identity_audit")
	if err != nil {
		return err
	}

	if !exists {
		err = schema.Create(ctx, "identity_audit", func(table *schema.Blueprint) {
			table.ID()
			// user | scim | hris | system | idp
			table.String("actor").Length(16)
			table.BigInteger("actor_id").Unsigned().Nullable()
			table.UUID("provider_id").Nullable().Index()
			table.String("action").Length(48).Index()
			table.String("subject_type").Length(32).Nullable()
			table.String("subject_id").Length(64).Nullable()
			table.JSON("data").Nullable()
			table.String("ip").Length(64).Nullable()
			table.String("user_agent").Length(255).Nullable()
			table.String("request_id").Length(64).Nullable()
			table.Timestamp("created_at").Precision(6).Index()
			table.String("prev_hash").Length(64)
			table.String("hash").Length(64)
		})
		if err != nil {
			return err
		}
	}

	exists, err = schema.HasTable(ctx, "identity_audit_head")
	if err != nil {
		return err
	}

	if !exists {
		err = schema.Create(ctx, "identity_audit_head", func(table *schema.Blueprint) {
			table.SmallInteger("id").Unsigned().Primary()
			table.BigInteger("last_id").Unsigned().Default(0)
			table.String("last_hash").Length(64).Default(strings.Repeat("0", 64))
		})
		if err != nil {
			return err
		}

		// The head row the PHP migration inserts.
		_, err = db.Exec(ctx,
			"insert into identity_audit_head (id, last_id, last_hash) values (?, ?, ?)",
			1, 0, strings.Repeat("0", 64))
		if err != nil {
			return err
		}
	}

	// The append-only triggers are PostgreSQL-only, the PHP migration's
	// DB::getDriverName() === 'pgsql' branch. CREATE OR REPLACE FUNCTION and
	// CREATE TRIGGER are idempotent, so re-running them on an existing
	// database changes nothing.
	if db.From(ctx).Dialect() == db.Postgres {
		if _, err := db.From(ctx).Unprepared(ctx, immutableAuditFunction); err != nil {
			return err
		}
		if _, err := db.From(ctx).Unprepared(ctx,
			"CREATE TRIGGER identity_audit_no_change BEFORE UPDATE OR DELETE ON identity_audit FOR EACH ROW EXECUTE FUNCTION identity_audit_immutable()"); err != nil {
			return err
		}
		if _, err := db.From(ctx).Unprepared(ctx,
			"CREATE TRIGGER identity_audit_no_truncate BEFORE TRUNCATE ON identity_audit FOR EACH STATEMENT EXECUTE FUNCTION identity_audit_immutable()"); err != nil {
			return err
		}
	}

	return nil
}

// addSamlToIdentityProviders adds the SAML settings to identity_providers
// and creates the saml_replays and identity_sessions tables, as the PHP
// migration 2026_10_28_100000_add_saml_to_identity_providers does: the
// provider's SAML settings, the IdP signing certificates it trusts, the SP
// key pairs (the private keys encrypted with the tenant's APP_KEY by the
// model cast), the replay table of assertion ids and the map from a Passport
// token to the IdP session it came from (single logout).
func addSamlToIdentityProviders(ctx context.Context) error {
	has, err := schema.HasColumns(ctx, "identity_providers", "saml")
	if err != nil {
		return err
	}

	if !has {
		err = schema.Alter(ctx, "identity_providers", func(table *schema.Blueprint) {
			// entity_id, sso_url, slo_url, metadata_url, name_id_format,
			// want_encrypted_assertions, allow_sha1, attribute_map
			table.JSON("saml").Nullable()
			// trusted IdP signing certificates: pem body, sha256
			// fingerprint, validity, source
			table.JSON("saml_idp_certs").Nullable()
			// this SP's key pair per provider (signs requests, decrypts
			// assertions); the next pair is published first
			table.Text("saml_sp_key").Nullable()
			table.Text("saml_sp_cert").Nullable()
			table.Text("saml_sp_next_key").Nullable()
			table.Text("saml_sp_next_cert").Nullable()
			table.Timestamp("metadata_refreshed_at").Nullable()
		})
		if err != nil {
			return err
		}
	}

	exists, err := schema.HasTable(ctx, "saml_replays")
	if err != nil {
		return err
	}

	if !exists {
		err = schema.Create(ctx, "saml_replays", func(table *schema.Blueprint) {
			table.ID()
			table.ForeignUUID("provider_id").References("identity_providers").CascadeOnDelete()
			// sha256 of the assertion (or logout request) id: ids are chosen
			// by the IdP, never stored raw
			table.String("id_hash").Length(64)
			table.Timestamp("expires_at").Index()

			table.Unique("provider_id", "id_hash")
		})
		if err != nil {
			return err
		}
	}

	exists, err = schema.HasTable(ctx, "identity_sessions")
	if err != nil {
		return err
	}

	if !exists {
		err = schema.Create(ctx, "identity_sessions", func(table *schema.Blueprint) {
			table.ID()
			table.ForeignUUID("provider_id").References("identity_providers").CascadeOnDelete()
			table.ForeignID("user_id").Constrained().CascadeOnDelete()
			// Passport token id of the login that came out of this IdP session
			table.String("token_id").Length(100).Unique()
			table.String("name_id").Length(512)
			table.String("name_id_format").Length(255).Nullable()
			table.String("session_index").Length(255).Nullable()
			table.Timestamp("created_at").Nullable()
			table.Timestamp("ended_at").Nullable()
			// a LogoutRequest of ours waiting for the IdP's answer: sha256 of
			// its id and where to send the browser after
			table.String("logout_request_hash").Length(64).Nullable().Index()
			table.Text("logout_return_to").Nullable()

			table.Index("provider_id", "name_id")
			table.Index("provider_id", "session_index")
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// createScimTables adds the SCIM service user to identity_providers and
// creates the identity_external_ids table, as the PHP migration
// 2026_11_02_100000_create_scim_tables does: the passwordless service user
// whose tokens a provider's SCIM client uses, and the table that maps a SCIM
// resource of one provider to a local user or group. A deprovisioned
// resource keeps its row with deleted_at set (a tombstone), so the same
// userName can be provisioned again.
func createScimTables(ctx context.Context) error {
	has, err := schema.HasColumns(ctx, "identity_providers", "scim_user_id")
	if err != nil {
		return err
	}

	if !has {
		err = schema.Alter(ctx, "identity_providers", func(table *schema.Blueprint) {
			// the passwordless service user that holds this provider's SCIM
			// tokens (kind `scim`); null until the first token
			table.BigInteger("scim_user_id").Unsigned().Nullable().Unique()
		})
		if err != nil {
			return err
		}
	}

	exists, err := schema.HasTable(ctx, "identity_external_ids")
	if err != nil {
		return err
	}

	if !exists {
		err = schema.Create(ctx, "identity_external_ids", func(table *schema.Blueprint) {
			table.ID()
			table.ForeignUUID("provider_id").References("identity_providers").CascadeOnDelete()
			// user | group
			table.String("resource_type").Length(8)
			table.BigInteger("local_id").Unsigned()
			// the client's own id for the resource (SCIM externalId)
			table.String("external_id").Length(255).Nullable()
			// SCIM userName as sent, and its lower-case key (unique per
			// tenant, case-insensitive); users only
			table.String("user_name").Length(255).Nullable()
			table.String("user_name_key").Length(255).Nullable()
			// scim | hris | jit
			table.String("source").Length(8).Default("scim")
			// attributes that round-trip through SCIM and have no column of
			// their own (displayName, title, enterprise)
			table.JSON("meta").Nullable()
			table.Timestamp("deleted_at").Nullable()
			table.Timestamps()

			table.Unique("provider_id", "resource_type", "local_id").Name("identity_external_ids_local")
			table.Unique("provider_id", "resource_type", "external_id").Name("identity_external_ids_external")
			table.Unique("resource_type", "user_name_key").Name("identity_external_ids_user_name")
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// addScimGroupRolesToIdentityProviders adds the scim_group_roles column to
// identity_providers, as the PHP migration
// 2026_11_03_100000_add_scim_group_roles_to_identity_providers does: which
// role a member of a SCIM-managed group gets, by the group's display name
// (`{"Instructors": "tutor"}`). Only student and tutor can be mapped; no
// mapping can grant admin.
func addScimGroupRolesToIdentityProviders(ctx context.Context) error {
	has, err := schema.HasColumns(ctx, "identity_providers", "scim_group_roles")
	if err != nil {
		return err
	}

	if has {
		return nil
	}

	return schema.Alter(ctx, "identity_providers", func(table *schema.Blueprint) {
		table.JSON("scim_group_roles").Nullable()
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The migrator orders migrations by name, so these run
// after the users table exists and their foreign keys resolve.
var All = []db.Migration{
	{Name: "2026_10_26_100000_create_identity_providers_table", Run: createIdentityProvidersTable},
	{Name: "2026_10_26_100100_create_identity_audit_tables", Run: createIdentityAuditTables},
	{Name: "2026_10_28_100000_add_saml_to_identity_providers", Run: addSamlToIdentityProviders},
	{Name: "2026_11_02_100000_create_scim_tables", Run: createScimTables},
	{Name: "2026_11_03_100000_add_scim_group_roles_to_identity_providers", Run: addScimGroupRolesToIdentityProviders},
}
