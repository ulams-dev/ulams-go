package settings

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/tenancy"
)

// Setting is a row of the tenant database's settings table: one named
// setting of the tenant. The columns follow the PHP schema's naming exactly
// (api/packages/settings/database/migrations/2021_09_01_110218_create_settings_tables.php):
// a big increment id, a key and a group (both varchar 100), the value text,
// the public and enumerable booleans, the sort integer, the type enum and
// the timestamps.
//
// The PHP model appends a computed data attribute (getDataAttribute) that
// types the raw value by type; the framework has no model accessors, so the
// Go port carries it as the Data method below and the handlers call it to
// build the data JSON field (task 101206). See
// port/packages/settings/deviations.md.
type Setting struct {
	model.Model

	ID         int64       `json:"id"`
	Key        string      `json:"key"`
	Group      string      `json:"group"`
	Value      string      `json:"value"`
	Public     bool        `json:"public"`
	Enumerable bool        `json:"enumerable"`
	Sort       int         `json:"sort"`
	Type       SettingType `json:"type"`
	CreatedAt  time.Time   `json:"created_at"`
	UpdatedAt  time.Time   `json:"updated_at"`
}

// TableName is the table name; the convention would infer "settings" anyway,
// and the explicit name keeps the pair with the migration obvious.
func (Setting) TableName() string { return "settings" }

// Data is the Go counterpart of the PHP Setting model's getDataAttribute
// accessor: it types the raw value by type. config reads the application
// config by key; json and array JSON-decode the value; image and file return
// the value as-is when it starts with http, else the tenant disk URL of the
// trimmed path; boolean applies filter_var's boolean rule; number parses a
// float; anything else returns the raw value. The PHP model appends it to
// the JSON through $appends; the handlers call it to build the data field.
func (s Setting) Data(ctx context.Context) (any, error) {
	switch s.Type {
	case SettingTypeConfig:
		return configValue(ctx, s.Value), nil

	case SettingTypeJSON, SettingTypeArray:
		var decoded any
		if err := json.Unmarshal([]byte(s.Value), &decoded); err != nil {
			return nil, err
		}

		return decoded, nil

	case SettingTypeImage, SettingTypeFile:
		if strings.HasPrefix(s.Value, "http") {
			return s.Value, nil
		}

		// PHP trims the slashes off both ends and then the whitespace
		// before asking the disk for the URL (trim(trim($value, '/'))).
		path := strings.TrimSpace(strings.Trim(s.Value, "/"))

		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return nil, err
		}

		// The tenant's disk is the platform's S3 bucket in production, whose
		// url() always answers. The Go tenancy.Disk falls back to a local
		// directory beneath storage/app/tenants when the platform has no S3
		// configured, and a built local disk has no public URL, so the data
		// degrades to the empty string instead of failing the request. See
		// port/packages/settings/deviations.md.
		url, err := disk.URL(ctx, path)
		if err != nil {
			return "", nil
		}

		return url, nil

	case SettingTypeBoolean:
		return filterVarBoolean(s.Value), nil

	case SettingTypeNumber:
		number, err := strconv.ParseFloat(strings.TrimSpace(s.Value), 64)
		if err != nil {
			// PHP's floatval answers 0.0 for a value with no leading
			// number; the port answers 0 too.
			number = 0
		}

		return number, nil

	default:
		return s.Value, nil
	}
}

// configValue is the Go counterpart of PHP's config($key) for the config
// type: it reads the application config by key. The framework has no config
// files and no generic config('key') getter — config.From(ctx) answers a
// struct — so the keys the settings package seeds (app.name, app.env) and
// the other core app keys resolve to their struct fields, and an unknown
// key answers nil the way PHP's config() answers null for a missing key.
func configValue(ctx context.Context, key string) any {
	cfg := config.From(ctx)

	switch key {
	case "app.name":
		return cfg.App.Name
	case "app.env":
		return string(cfg.App.Env)
	case "app.debug":
		return cfg.App.Debug
	case "app.url":
		return cfg.App.URL
	case "app.key":
		return cfg.App.Key
	default:
		return nil
	}
}

// filterVarBoolean is the Go counterpart of PHP's
// filter_var($value, FILTER_VALIDATE_BOOLEAN): "1", "true", "on" and "yes"
// (any case, surrounding space ignored) are true, everything else is false.
func filterVarBoolean(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

// Config is a row of the tenant database's config table: the single
// application config row (id 1) holding a JSON object. The PHP model
// (api/packages/settings/src/Models/Config.php) is non-incrementing, has no
// timestamps and casts value to an array; the Go port maps the id to the
// config table's primary key and carries the JSON value as a decoded map.
type Config struct {
	model.Model

	ID    int64                     `json:"id"`
	Value *db.JSON[map[string]any]  `json:"value"`
}

// TableName is the table name; the convention would infer "config" anyway,
// and the explicit name keeps the pair with the migration obvious.
func (Config) TableName() string { return "config" }