// Package passport holds the Go port of the data layer Laravel Passport uses
// in the tenant database: the oauth_access_tokens and oauth_clients tables
// and their models. The JWT verification logic comes with task
// 000060-auth-guardb and the request guard with 000060-auth-guardc.
package passport

import (
	"time"

	"github.com/google/uuid"

	"go.laravel.com/model"
)

// AccessToken is a row of the tenant database's oauth_access_tokens table, the
// token Passport issues and the Go port verifies. The id column is the JWT's
// jti claim, a string of up to 100 characters, so it is not an auto-increment
// key and must be provided when the row is created. The PHP migration that
// created the table is
// api/database/migrations/2016_06_01_000002_create_oauth_access_tokens_table.php.
type AccessToken struct {
	model.Model

	ID        string     `json:"id" db:"id"`
	UserID    *int64     `json:"user_id" db:"user_id"`
	ClientID  uuid.UUID  `json:"client_id" db:"client_id"`
	Name      *string    `json:"name" db:"name"`
	Scopes    *string    `json:"scopes" db:"scopes"`
	Revoked   bool       `json:"revoked" db:"revoked"`
	CreatedAt time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt time.Time  `json:"updated_at" db:"updated_at"`
	ExpiresAt *time.Time `json:"expires_at" db:"expires_at"`
}

// TableName is the PHP table name; the convention would infer "access_tokens".
func (AccessToken) TableName() string { return "oauth_access_tokens" }

// Client is a row of the tenant database's oauth_clients table. The id is a
// UUID string; the framework generates a version 7 UUID when the field is
// left zero on create. The PHP migrations are
// api/database/migrations/2016_06_01_000004_create_oauth_clients_table.php
// and the Passport 13 upgrade
// api/database/migrations/2026_10_08_140000_upgrade_oauth_clients_to_passport_13.php,
// whose final column set this model carries: owner_type/owner_id replace
// user_id, redirect_uris and grant_types replace redirect,
// personal_access_client and password_client, and secret is hashed.
type Client struct {
	model.Model

	ID           uuid.UUID `json:"id" db:"id"`
	OwnerType    *string   `json:"owner_type" db:"owner_type"`
	OwnerID      *int64    `json:"owner_id" db:"owner_id"`
	Name         string    `json:"name" db:"name"`
	Secret       *string   `json:"secret" db:"secret"`
	Provider     *string   `json:"provider" db:"provider"`
	RedirectURIs string    `json:"redirect_uris" db:"redirect_uris"`
	GrantTypes   string    `json:"grant_types" db:"grant_types"`
	Revoked      bool      `json:"revoked" db:"revoked"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "clients".
func (Client) TableName() string { return "oauth_clients" }