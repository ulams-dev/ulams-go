package migrations

import (
	"context"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// ulamsUserColumn is one users-table column the PHP core package declares
// and the Go scaffold does not create: its name and how to add it.
type ulamsUserColumn struct {
	name   string
	define func(*schema.Blueprint)
}

// ulamsUserColumns are the users-table columns the PHP core package
// declares (Ulams\Core\Models\User; the PHP migrations
// 2019_02_18_000001_ulams_create_users_table and
// 2022_05_04_090525_add_column_timezone_in_users_table) plus
// onboarding_completed, which the auth package reads and writes but no PHP
// migration adds (see port/packages/core/deviations.md). The columns follow
// the PHP schema's naming, types and nullability exactly.
var ulamsUserColumns = []ulamsUserColumn{
	{"phone", func(table *schema.Blueprint) { table.String("phone").Nullable() }},
	{"is_active", func(table *schema.Blueprint) { table.Boolean("is_active").Default(true) }},
	{"password_reset_token", func(table *schema.Blueprint) { table.String("password_reset_token").Length(32).Nullable() }},
	{"path_avatar", func(table *schema.Blueprint) { table.String("path_avatar").Nullable() }},
	{"gender", func(table *schema.Blueprint) { table.Integer("gender").Nullable() }},
	{"age", func(table *schema.Blueprint) { table.Integer("age").Nullable() }},
	{"country", func(table *schema.Blueprint) { table.String("country").Nullable() }},
	{"city", func(table *schema.Blueprint) { table.String("city").Nullable() }},
	{"street", func(table *schema.Blueprint) { table.String("street").Nullable() }},
	{"postcode", func(table *schema.Blueprint) { table.String("postcode").Nullable() }},
	{"current_timezone", func(table *schema.Blueprint) { table.String("current_timezone").Length(50).Nullable().Default("UTC") }},
	{"onboarding_completed", func(table *schema.Blueprint) { table.Boolean("onboarding_completed").Default(false) }},
}

// addUlamsUserColumns completes the users table the PHP core package
// declares. The Go scaffold's users migration predates the PHP columns and
// the create migration already ran elsewhere, so the columns are added by a
// guarded migration the way every package migration guards on the state it
// changes: each column is added only when the table does not carry it, so
// against a database that already has the columns — a PHP-migrated one, or
// one this migration already ran on — it is a no-op. The per-column guard
// matters because a PHP-migrated users table carries every column except
// onboarding_completed, which no PHP migration adds.
//
// The migration also aligns the email column with the PHP schema: PHP
// declares string('email', 120)->nullable() (the 2019 create migration and
// the 2021_09_17_000000_make_email_unique migration), while the scaffold
// created it non-null varchar(255). The unique index the scaffold creates is
// named users_email_unique, the PHP index's name, so no separate migration
// adds it.
func addUlamsUserColumns(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "users")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	existing, err := schema.Columns(ctx, "users")
	if err != nil {
		return err
	}

	have := make(map[string]db.ColumnInfo, len(existing))
	for _, column := range existing {
		have[strings.ToLower(column.Name)] = column
	}

	missing := make([]ulamsUserColumn, 0, len(ulamsUserColumns))
	for _, column := range ulamsUserColumns {
		if _, ok := have[column.name]; !ok {
			missing = append(missing, column)
		}
	}

	// The email column: align its nullability and length with the PHP
	// schema when it differs. A PHP-migrated database already carries
	// varchar(120) nullable and is left alone.
	email, emailExists := have["email"]
	emailNeedsChange := emailExists && (!email.Nullable || !strings.Contains(email.Type, "(120)"))

	// The password column: align its nullability and length with the PHP
	// schema when it differs. The PHP 2019 create migration declares
	// string('password', 60)->nullable() — a social-only account carries no
	// password — while the scaffold created it non-null. A PHP-migrated
	// database already carries varchar(60) nullable and is left alone.
	password, passwordExists := have["password"]
	passwordNeedsChange := passwordExists && (!password.Nullable || !strings.Contains(password.Type, "(60)"))

	if len(missing) == 0 && !emailNeedsChange && !passwordNeedsChange {
		return nil
	}

	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		for _, column := range missing {
			column.define(table)
		}
		if emailNeedsChange {
			// Change replaces the column's definition, so every modifier
			// the column should keep is listed: the PHP schema declares it
			// nullable with a 120-character limit. The unique index is a
			// separate schema object and survives the change.
			table.String("email").Length(120).Nullable().Change()
		}
		if passwordNeedsChange {
			// The PHP schema declares the password nullable with a
			// 60-character limit (a bcrypt hash); the scaffold created it
			// non-null. Change replaces the column's definition, so every
			// modifier the column should keep is listed.
			table.String("password").Length(60).Nullable().Change()
		}
	})
}