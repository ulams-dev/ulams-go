package auth

import (
	"context"
	"errors"
	"slices"
	"time"
	"unicode"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/passport"
)

// The auth package's models: one Go struct per PHP model under
// api/packages/auth/src/Models (the auth User lives in user.go). The
// columns follow the PHP schema's naming exactly; nullable columns are
// pointers; the PHP $hidden columns carry json:"-"; the PHP casts map onto
// the framework field types (db.JSON for the json columns, crypt.Encrypted
// for the encrypted ones, date.Date for the date column, *time.Time for the
// datetime columns). The PHP SoftDeletes traits have no framework
// counterpart: the models carry the deleted_at column and the compat
// package's soft-delete helpers filter it; see
// port/packages/auth/deviations.md.

// Group is a row of the tenant database's groups table, the Go port of
// Ulams\Auth\Models\Group. The PHP model soft-deletes (SoftDeletes) and
// guards its id; the deleted_at column carries the soft delete and the
// framework's key handling covers the id.
type Group struct {
	model.Model

	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	Registerable bool       `json:"registerable" db:",default"`
	ParentID     *int64     `json:"parent_id"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	DeletedAt    *time.Time `json:"deleted_at,omitempty"`

	// Users is the PHP Group::users relation: the users of the group
	// through the group_user pivot. The default pivot names match the PHP
	// table: group_user, group_id and user_id.
	Users []User `json:"users,omitzero" model:"belongs_to_many"`
	// Parent is the PHP Group::parent relation (parent_id, no foreign key
	// constraint in the schema).
	Parent *Group `json:"parent,omitzero" model:"belongs_to"`
	// Children is the PHP Group::children relation: the groups whose
	// parent_id is this group's id.
	Children []Group `json:"children,omitzero" model:"has_many,foreign_key=parent_id"`
}

// TableName is the PHP table name; the convention would infer "groups"
// anyway, and the explicit name keeps the pair with the migration obvious.
func (Group) TableName() string { return "groups" }

// NameWithBreadcrumbs is the Go counterpart of the PHP Group's
// getNameWithBreadcrumbsAttribute accessor: the group's name prefixed with
// its ancestors' names. The PHP version is cycle-safe — generateBreadcrumbs
// stops concatenating when it meets a group it already included — and so is
// this one.
func (g Group) NameWithBreadcrumbs() string {
	if g.Parent != nil {
		return g.Parent.generateBreadcrumbs([]int64{g.ID}) + ucfirst(g.Name)
	}

	return g.Name
}

// generateBreadcrumbs is the Go port of the PHP Group's protected
// generateBreadcrumbs: the ancestors' names, oldest first, each followed by
// a space, stopping at a group already in included.
func (g Group) generateBreadcrumbs(included []int64) string {
	result := ""
	if !slices.Contains(included, g.ID) {
		included = append(included, g.ID)
		if g.Parent != nil {
			result += g.Parent.generateBreadcrumbs(included)
		}
		result += ucfirst(g.Name) + ". "
	}

	return result
}

// BelongsToUser is the Go counterpart of the PHP Group's belongsToUser:
// whether the user is a member of the group. PHP checks the loaded users
// relation first and falls back to a pivot query; the framework has no lazy
// loading, so the port always queries the pivot.
func (g Group) BelongsToUser(ctx context.Context, userID int64) (bool, error) {
	return model.Query[GroupUser]().
		WhereEq("group_id", g.ID).
		WhereEq("user_id", userID).
		Exists(ctx)
}

// GroupUser is the Go port of Ulams\Auth\Models\GroupUser, the empty pivot
// model of the group_user table. The framework's belongs_to_many manages
// the pivot internally (model.Attach, model.Sync, model.Detach), so the
// struct exists for the pivot queries the PHP code runs and for parity with
// the PHP model list. The framework supports a single key field, so the ID
// field maps to the user_id column; the composite (user_id, group_id)
// primary key is enforced by the migration. See
// port/packages/auth/deviations.md.
type GroupUser struct {
	model.Model

	ID      int64 `json:"user_id" db:"user_id"`
	GroupID int64 `json:"group_id"`
}

// TableName is the PHP table name; the convention would infer "group_users".
func (GroupUser) TableName() string { return "group_user" }

// PreUser is a row of the tenant database's pre_users table, the Go port of
// Ulams\Auth\Models\PreUser: a social login identity that has not claimed an
// account yet. The PHP model casts its five string columns to string; the
// migration declares first_name and last_name nullable, so they are
// pointers.
type PreUser struct {
	model.Model

	ID         int64     `json:"id"`
	FirstName  *string   `json:"first_name"`
	LastName   *string   `json:"last_name"`
	Token      string    `json:"token"`
	Provider   string    `json:"provider"`
	ProviderID string    `json:"provider_id"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "pre_users"
// anyway.
func (PreUser) TableName() string { return "pre_users" }

// SocialAccount is a row of the tenant database's social_accounts table,
// the Go port of Ulams\Auth\Models\SocialAccount: one social login identity
// of a user. The unique (provider, provider_id) index is enforced by the
// migration 2026_10_22_100100.
type SocialAccount struct {
	model.Model

	ID         int64     `json:"id"`
	UserID     int64     `json:"user_id"`
	Provider   string    `json:"provider"`
	ProviderID string    `json:"provider_id"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`

	// User is the PHP SocialAccount::user relation.
	User *User `json:"user,omitzero" model:"belongs_to"`
}

// TableName is the PHP table name; the convention would infer "social_accounts"
// anyway.
func (SocialAccount) TableName() string { return "social_accounts" }

// UserSetting is a row of the tenant database's user_settings table, the Go
// port of Ulams\Auth\Models\UserSetting: one setting of a user. The PHP
// model carries the composite primary key (user_id, key) through
// HasCompositePrimaryKeyTrait ($incrementing=false, $timestamps=false); the
// framework supports a single key field, so the ID field maps to the
// user_id column and the operations that need both key columns — finding,
// updating or deleting one setting — go through the query builder with
// WhereEq on both columns. The value column reads through UserSettingValue
// (casts.go), the port of the PHP UserSettingValueCast. See
// port/packages/auth/deviations.md.
type UserSetting struct {
	model.Model

	ID    int64   `json:"user_id" db:"user_id"`
	Key   string  `json:"key"`
	Value *string `json:"value"`

	// User is the PHP UserSetting::user relation.
	User *User `json:"user,omitzero" model:"belongs_to"`
}

// TableName is the PHP table name; the convention would infer "user_settings"
// anyway.
func (UserSetting) TableName() string { return "user_settings" }

// Category is the minimal categories-table model the auth package's interests
// relation needs: the categories package is not ported yet and owns the full
// Category model, and a ported package may not import another ported package
// (port/CONTRACTS.md), so the auth package carries this placeholder. It
// names the PHP table and carries the key and the name the interests
// relation reads; the categories task's own model carries the rest. See
// port/packages/auth/deviations.md.
type Category struct {
	model.Model

	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TableName is the PHP table name; the convention would infer "categories"
// anyway.
func (Category) TableName() string { return "categories" }

// CategoryUser is a row of the tenant database's category_user pivot: one
// interest (category) of one user. The pivot is auth's — its migration
// 2020_12_28_103405_create_category_user_table is ported in this package —
// and carries the timestamps the PHP HasInterests trait's withTimestamps
// writes. As on GroupUser, the ID field maps to the user_id column; the
// composite (user_id, category_id) primary key is enforced by the migration.
// See port/packages/auth/deviations.md.
type CategoryUser struct {
	model.Model

	ID         int64     `json:"user_id" db:"user_id"`
	CategoryID int64     `json:"category_id"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "category_users".
func (CategoryUser) TableName() string { return "category_user" }

// CategoryUserJoin is the category_user pivot row's timestamp columns: the
// join row the interests relation's writes insert and update.
type CategoryUserJoin struct {
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CategoryInterest is one of a user's interests: a category with its row of
// the category_user pivot. The PHP HasInterests trait declares the relation
// withTimestamps; the Join field carries the pivot's timestamps, so the
// framework's write functions (model.Sync, model.AttachMissingTo,
// model.DetachFrom) set them the way Eloquent's withTimestamps does.
type CategoryInterest struct {
	Category

	Join CategoryUserJoin `json:"join" model:"join"`
}

// ModelFieldValue is a row of the tenant database's model_fields_values
// table: one additional field value of one morphable model, the Go
// counterpart of the model-fields package's Ulams\ModelFields\Models\Field.
// The model-fields package is not ported yet and owns this table; the auth
// package's additional-field criteria query it directly (the PHP criteria
// filter through the User model's fields() morphMany relation), so the
// placeholder model carries the PHP Field model's columns. The class_type
// column stores the morph alias (core.User for the users), the way the PHP
// HasMorphTypeColumns concern does. See port/packages/auth/deviations.md.
type ModelFieldValue struct {
	model.Model

	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Value     string    `json:"value"`
	ClassType string    `json:"class_type"`
	ClassID   int64     `json:"class_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName is the PHP table name; the convention would infer
// "model_field_values".
func (ModelFieldValue) TableName() string { return "model_fields_values" }

// The ApiTokenMeta kind and created_via values, the Go ports of the PHP
// model's KINDS, KIND_SCIM and CREATED_VIA constants.
const (
	ApiTokenKindCli         = "cli"
	ApiTokenKindAgent       = "agent"
	ApiTokenKindCi          = "ci"
	ApiTokenKindIntegration = "integration"
	// ApiTokenKindScim is held by the service user of one identity provider
	// (SCIM, ADR 0121). Not creatable through the token API: it is issued
	// only by the identity package, it is accepted only on api/scim/* and
	// refused everywhere else.
	ApiTokenKindScim = "scim"
)

// ApiTokenKinds are the PHP ApiTokenMeta::KINDS values.
var ApiTokenKinds = []string{ApiTokenKindCli, ApiTokenKindAgent, ApiTokenKindCi, ApiTokenKindIntegration}

// ApiTokenCreatedVia are the PHP ApiTokenMeta::CREATED_VIA values.
var ApiTokenCreatedVia = []string{"admin", "cli", "device"}

// ApiTokenMeta is a row of the tenant database's api_token_meta table, the
// Go port of Ulams\Auth\Models\ApiTokenMeta: the metadata that marks a
// Passport personal access token as a scoped token (ADR 0074). Tokens
// without a row are unscoped. The token_id foreign key to the
// oauth_access_tokens table cascades.
type ApiTokenMeta struct {
	model.Model

	ID                 int64              `json:"id"`
	TokenID            string             `json:"token_id"`
	Kind               string             `json:"kind" db:",default"`
	AgentName          *string            `json:"agent_name"`
	CreatedVia         string             `json:"created_via" db:",default"`
	RateLimitPerMinute *int64             `json:"rate_limit_per_minute"`
	LastUsedAt         *time.Time         `json:"last_used_at"`
	LastUsedIP         *string            `json:"last_used_ip"`
	CreatedAt          time.Time          `json:"created_at"`
	UpdatedAt          time.Time          `json:"updated_at"`
	ResourceIDs        *db.JSON[[]string] `json:"resource_ids"`

	// Token is the PHP ApiTokenMeta::token relation: the Passport access
	// token the metadata belongs to.
	Token *passport.AccessToken `json:"token,omitzero" model:"belongs_to"`
}

// TableName is the PHP table name; the convention would infer "api_token_metas".
func (ApiTokenMeta) TableName() string { return "api_token_meta" }

// ApiTokenUsage is a row of the tenant database's api_token_usage_daily
// table, the Go port of Ulams\Auth\Models\ApiTokenUsage: the request
// counters per scoped token and day (Phase 7.3 "usage stats"). The unique
// (token_id, day) index is enforced by the migration.
type ApiTokenUsage struct {
	model.Model

	ID          int64     `json:"id"`
	TokenID     string    `json:"token_id"`
	Day         date.Date `json:"day"`
	Requests    int64     `json:"requests" db:",default"`
	Errors      int64     `json:"errors" db:",default"`
	RateLimited int64     `json:"rate_limited" db:",default"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`

	// Token is the PHP ApiTokenUsage's token relation: the Passport access
	// token the counters belong to.
	Token *passport.AccessToken `json:"token,omitzero" model:"belongs_to"`
}

// TableName is the PHP table name; the convention would infer "api_token_usages".
func (ApiTokenUsage) TableName() string { return "api_token_usage_daily" }

// ErrAgentAuditLogImmutable aborts an update of an agent audit log row. The
// PHP model makes its rows immutable with booted()'s
// updating(fn () => false), which cancels the update silently; the
// framework's Updating hook aborts with an error, so the port answers this
// error. Query-level updates (model.Query[T]().Update) do not run hooks,
// the way they skip the PHP model events too. See
// port/packages/auth/deviations.md.
var ErrAgentAuditLogImmutable = errors.New("auth: agent_audit_log rows are immutable")

// AgentAuditLog is a row of the tenant database's agent_audit_log table,
// the Go port of Ulams\Auth\Models\AgentAuditLog: the append-only record of
// what scoped tokens did (ADR 0074). No foreign keys on purpose — the rows
// must outlive a revoked or purged token — and no updated_at (the PHP
// model's UPDATED_AT = null): the rows are immutable, written by
// RecordAgentAudit and deleted only by retention pruning.
type AgentAuditLog struct {
	model.Model

	ID             int64                    `json:"id"`
	TokenID        *string                  `json:"token_id"`
	UserID         *int64                   `json:"user_id"`
	AgentName      *string                  `json:"agent_name"`
	Client         *string                  `json:"client"`
	UserAgent      *string                  `json:"user_agent"`
	Method         string                   `json:"method"`
	RouteName      *string                  `json:"route_name"`
	Path           string                   `json:"path"`
	RouteParams    *db.JSON[map[string]any] `json:"route_params"`
	Status         int64                    `json:"status"`
	DryRun         bool                     `json:"dry_run" db:",default"`
	IdempotencyKey *string                  `json:"idempotency_key"`
	RequestID      *string                  `json:"request_id"`
	DurationMs     *int64                   `json:"duration_ms"`
	IP             *string                  `json:"ip"`
	CreatedAt      time.Time                `json:"created_at"`
}

// TableName is the PHP table name; the convention would infer "agent_audit_logs".
func (AgentAuditLog) TableName() string { return "agent_audit_log" }

// Updating makes the rows immutable, the Go port of the PHP model's
// booted() updating(fn () => false): every update aborts.
func (a *AgentAuditLog) Updating(ctx context.Context, values db.Values) error {
	return ErrAgentAuditLogImmutable
}

// The DeviceAuthorization status values, the Go ports of the PHP model's
// PENDING, APPROVED, DENIED, CONSUMED and EXPIRED constants.
const (
	DeviceAuthorizationPending  = "pending"
	DeviceAuthorizationApproved = "approved"
	DeviceAuthorizationDenied   = "denied"
	DeviceAuthorizationConsumed = "consumed"
	DeviceAuthorizationExpired  = "expired"
)

// DeviceAuthorization is a row of the tenant database's
// device_authorizations table, the Go port of Ulams\Auth\Models\
// DeviceAuthorization: RFC 8628 device login (ADR 0075). Codes are kept
// only as keyed hashes (the PHP $hidden columns); the scoped token minted
// on approval waits encrypted until the first poll collects it.
type DeviceAuthorization struct {
	model.Model

	ID                   int64                    `json:"id"`
	DeviceCodeHash       string                   `json:"-"`
	UserCodeHash         string                   `json:"-"`
	ClientName           string                   `json:"client_name"`
	AgentName            *string                  `json:"agent_name"`
	RequestedScopes      db.JSON[[]string]        `json:"requested_scopes"`
	ApprovedScopes       *db.JSON[[]string]       `json:"approved_scopes"`
	Status               string                   `json:"status" db:",default"`
	UserID               *int64                   `json:"user_id"`
	TokenID              *string                  `json:"token_id"`
	AccessTokenEncrypted *crypt.Encrypted[string] `json:"-"`
	IP                   *string                  `json:"ip"`
	UserAgent            *string                  `json:"user_agent"`
	LastPolledAt         *time.Time               `json:"last_polled_at"`
	ExpiresAt            time.Time                `json:"expires_at"`
	CreatedAt            time.Time                `json:"created_at"`
	UpdatedAt            time.Time                `json:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "device_authorizations"
// anyway.
func (DeviceAuthorization) TableName() string { return "device_authorizations" }

// IsExpired is the Go counterpart of the PHP DeviceAuthorization's
// isExpired: whether the authorization's expiry is in the past.
func (d DeviceAuthorization) IsExpired() bool {
	return d.ExpiresAt.Before(time.Now())
}

// IsPending is the Go counterpart of the PHP DeviceAuthorization's
// isPending: whether the authorization is pending and not expired.
func (d DeviceAuthorization) IsPending() bool {
	return d.Status == DeviceAuthorizationPending && !d.IsExpired()
}

// The LoginHandoffCode kind values, the Go ports of the PHP model's
// KIND_LOGIN and KIND_COMPLETE constants.
const (
	LoginHandoffKindLogin    = "login"
	LoginHandoffKindComplete = "complete"
)

// LoginHandoffCode is a row of the tenant database's login_handoff_codes
// table, the Go port of Ulams\Auth\Models\LoginHandoffCode: the one-time
// code that carries a login hand-off result back to the front end (ADR
// 0121). Only the hash of the code is stored; the payload is encrypted.
type LoginHandoffCode struct {
	model.Model

	ID         int64                    `json:"id"`
	CodeHash   string                   `json:"-"`
	Kind       string                   `json:"kind"`
	Host       string                   `json:"host"`
	UserID     *int64                   `json:"user_id"`
	Challenge  string                   `json:"challenge"`
	RememberMe bool                     `json:"remember_me" db:",default"`
	Payload    *crypt.Encrypted[string] `json:"-"`
	ExpiresAt  time.Time                `json:"expires_at"`
	ConsumedAt *time.Time               `json:"consumed_at"`
	CreatedAt  time.Time                `json:"created_at"`
	UpdatedAt  time.Time                `json:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "login_handoff_codes"
// anyway.
func (LoginHandoffCode) TableName() string { return "login_handoff_codes" }

// LoginHandoffState is a row of the tenant database's
// login_handoff_states table, the Go port of Ulams\Auth\Models\
// LoginHandoffState: the state of a login that goes through another party
// (ADR 0121). Only the hash of the state is stored; the data is encrypted
// (the PHP cast is encrypted:array).
type LoginHandoffState struct {
	model.Model

	ID         int64                            `json:"id"`
	StateHash  string                           `json:"-"`
	Protocol   string                           `json:"protocol"`
	Provider   string                           `json:"provider"`
	Host       string                           `json:"host"`
	ReturnTo   string                           `json:"return_to"`
	Challenge  string                           `json:"challenge"`
	Data       *crypt.Encrypted[map[string]any] `json:"data"`
	ExpiresAt  time.Time                        `json:"expires_at"`
	ConsumedAt *time.Time                       `json:"consumed_at"`
	CreatedAt  time.Time                        `json:"created_at"`
	UpdatedAt  time.Time                        `json:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "login_handoff_states"
// anyway.
func (LoginHandoffState) TableName() string { return "login_handoff_states" }

// ucfirst upper-cases the first rune of s, the Go counterpart of PHP's
// ucfirst for the names the Group breadcrumbs carry.
func ucfirst(s string) string {
	if s == "" {
		return s
	}

	runes := []rune(s)
	runes[0] = unicode.ToUpper(runes[0])

	return string(runes)
}
