package auth

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"

	"app/core"
	"app/models"
	"app/passport"
	"app/permissions"
)

// This file ports the auth package's console commands
// (api/packages/auth/src/Console/Commands): the admin account creator, the
// legacy social password disarmer, the token scope exporter and the three
// retention pruners. The PHP schedule (UlamsAuthServiceProvider::boot) runs
// the pruners daily, hourly and daily; the Go schedule registers them the
// same way (commands/schedule.go). See port/packages/auth/deviations.md.

// Commands lists the auth package's commands; Package.Register installs them
// with app.Commands.
var Commands = []laravel.Command{
	&CreateAdminCommand{},
	&DisarmLegacySocialPasswordsCommand{},
	&ExportTokenScopesCommand{},
	&PruneAgentAuditCommand{},
	&PruneDeviceAuthorizationsCommand{},
	&PruneLoginHandoffCommand{},
}

// --- ulams:admin --------------------------------------------------------------

// CreateAdminCommand is the Go port of CreateAdminCommand
// (api/packages/auth/src/Console/Commands/CreateAdminCommand.php): it asks
// for the admin's email and password, creates the account verified and
// active, and assigns the admin role. The PHP command validates the password
// against User::PASSWORD_RULES and re-asks until it complies; the Go port
// validates the same rules (PasswordRules: required, string, min 6).
type CreateAdminCommand struct{}

// Name is the command's signature name.
func (CreateAdminCommand) Name() string { return "ulams:admin" }

// Description is the command's description.
func (CreateAdminCommand) Description() string { return "Create a new admin account" }

// Run creates the admin account.
func (CreateAdminCommand) Run(ctx context.Context, c *console.Console) error {
	email, err := c.Ask(ctx, "Email", console.Default("admin@ulams.app"))
	if err != nil {
		return err
	}

	password, err := askAdminPassword(ctx, c)
	if err != nil {
		return err
	}

	hashed, err := hash.Make(ctx, password)
	if err != nil {
		return err
	}

	now := date.Now(ctx)
	user := User{User: models.User{
		FirstName:       "Admin",
		LastName:        "A",
		Email:           &email,
		Password:        hashed,
		IsActive:        true,
		EmailVerifiedAt: &now,
	}}

	if err := model.Create(ctx, &user); err != nil {
		c.Error(err.Error())

		return nil
	}

	// The PHP assigns the admin role through Spatie's assignRole after
	// Role::findOrCreate; permissions.Assign find-or-creates the role and
	// attaches it, the same pair in one call.
	if err := permissions.Assign(ctx, &user.User, string(core.UserRoleAdmin)); err != nil {
		c.Error(err.Error())

		return nil
	}

	c.Line(fmt.Sprintf("%s account created and %s roles have been assigned.",
		user.FirstName, core.UserRoleAdmin))

	return nil
}

// askAdminPassword asks for the admin's password until it complies with the
// password rules, the PHP askUserPassword loop. The PHP default is a random
// string; the Go port asks without a default, the prompt requiring an answer.
func askAdminPassword(ctx context.Context, c *console.Console) (string, error) {
	for {
		password, err := c.Secret(ctx, "Password", console.Required())
		if err != nil {
			return "", err
		}

		if passwordComplies(password) {
			return password, nil
		}

		c.Error("This password does not comply with the password security rules.")
	}
}

// passwordComplies answers whether the password passes the PHP
// User::PASSWORD_RULES the Go port carries (PasswordRules: required, string,
// min 6).
func passwordComplies(password string) bool {
	return strings.TrimSpace(password) != "" && len(password) >= 6
}

// --- ulams:auth:disarm-legacy-social-passwords --------------------------------

// DisarmLegacySocialPasswordsCommand is the Go port of
// DisarmLegacySocialPasswordsCommand
// (api/packages/auth/src/Console/Commands/DisarmLegacySocialPasswordsCommand.php):
// the social login before ADR 0120 created accounts with the password "1";
// the command replaces that hash with a random one nobody knows and revokes
// the tokens of the affected accounts. It only touches accounts with a linked
// social account and is safe to run again.
type DisarmLegacySocialPasswordsCommand struct {
	// DryRun counts the accounts and changes nothing, the --dry-run option.
	DryRun bool
}

// Name is the command's signature name.
func (DisarmLegacySocialPasswordsCommand) Name() string {
	return "ulams:auth:disarm-legacy-social-passwords"
}

// Description is the command's description.
func (DisarmLegacySocialPasswordsCommand) Description() string {
	return "Replace the password \"1\" of accounts created by the old social login with an unusable one and revoke their tokens"
}

// Flags declares the --dry-run option.
func (c *DisarmLegacySocialPasswordsCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.DryRun, "dry-run", false, "Count the accounts, change nothing")
}

// legacyPassword is the password the old code stored.
const legacyPassword = "1"

// Run disarms the legacy passwords.
func (c *DisarmLegacySocialPasswordsCommand) Run(ctx context.Context, con *console.Console) error {
	// The PHP chunks the users by id; the account count stays small, so the
	// port reads the whole set at once (see
	// port/packages/auth/deviations.md).
	socialUserIDs, err := db.Table("social_accounts").Pluck[int64](ctx, "user_id")
	if err != nil {
		return err
	}

	users, err := model.Query[User]().
		WhereIn("id", socialUserIDs).
		WhereNotNull("password").
		Get(ctx)
	if err != nil {
		return err
	}

	checked, fixed := 0, 0
	for _, user := range users {
		checked++
		if !hash.Check(legacyPassword, user.Password) {
			continue
		}

		fixed++
		if c.DryRun {
			continue
		}

		hashed, err := hash.Make(ctx, randomAlphanumeric(64))
		if err != nil {
			return err
		}

		if _, err := model.Query[User]().
			WhereEq("id", user.ID).
			Update(ctx, db.Values{"password": hashed}); err != nil {
			return err
		}

		if _, err := model.Query[passport.AccessToken]().
			WhereEq("user_id", user.ID).
			Update(ctx, db.Values{"revoked": true}); err != nil {
			return err
		}
	}

	// counts only: no address, name or id
	verb := "Disarmed "
	if c.DryRun {
		verb = "Would disarm "
	}

	con.Info(fmt.Sprintf("%s%d of %d social login accounts with the legacy password.", verb, fixed, checked))

	if !c.DryRun {
		slog.InfoContext(ctx, "auth.legacy_social_passwords",
			"checked", checked, "disarmed", fixed)
	}

	return nil
}

// --- ulams:tokens:export-scopes -------------------------------------------------

// TokenScopesPath is the file the ExportTokenScopesCommand writes, relative
// to the api-go directory the command runs from: the Go counterpart of the
// PHP package's resources/token-scopes.json, the CLI generator's input. It
// is a variable so the tests can point it at a temporary file.
var TokenScopesPath = "auth/resources/token-scopes.json"

// ExportTokenScopesCommand is the Go port of ExportTokenScopesCommand
// (api/packages/auth/src/Console/Commands/ExportTokenScopesCommand.php): it
// writes the token scope vocabulary and route map as JSON for the CLI
// generator; --check fails when the committed JSON is out of date.
type ExportTokenScopesCommand struct {
	// Check fails when the committed JSON is out of date, the --check
	// option.
	Check bool
}

// Name is the command's signature name.
func (ExportTokenScopesCommand) Name() string { return "ulams:tokens:export-scopes" }

// Description is the command's description.
func (ExportTokenScopesCommand) Description() string {
	return "Write the token scope vocabulary and route map as JSON for the CLI generator"
}

// Flags declares the --check option.
func (c *ExportTokenScopesCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.Check, "check", false, "Fail when the committed JSON is out of date")
}

// tokenScopesJSON is the JSON document's shape: the PHP command's
// json_encode payload (contract 1: areas, scopes, presets, routes).
type tokenScopesJSON struct {
	Contract int               `json:"contract"`
	Areas    []string          `json:"areas"`
	Scopes   []string          `json:"scopes"`
	Presets  map[string][]string `json:"presets"`
	Routes   []tokenScopeRoute `json:"routes"`
}

// tokenScopeRoute is one route → scope area entry of the JSON.
type tokenScopeRoute struct {
	Pattern string             `json:"pattern"`
	Area    string             `json:"area"`
	Options *tokenScopeOptions `json:"options,omitempty"`
}

// tokenScopeOptions carries the entry's options, the PHP entry's third
// element; empty options omit the key, the way the PHP array merge does.
type tokenScopeOptions struct {
	Methods  []string               `json:"methods,omitempty"`
	Level    string                 `json:"level,omitempty"`
	Resource *tokenScopeResourceOut `json:"resource,omitempty"`
}

// tokenScopeResourceOut is the resource option of a route entry.
type tokenScopeResourceOut struct {
	Param    string `json:"param"`
	Prefix   string `json:"prefix,omitempty"`
	Optional bool   `json:"optional,omitempty"`
}

// Run writes or checks the JSON.
func (c *ExportTokenScopesCommand) Run(ctx context.Context, con *console.Console) error {
	document := tokenScopesJSON{
		Contract: 1,
		Areas:    TokenAreas,
		Scopes:   AllScopes(),
		Presets:  Presets(),
		Routes:   make([]tokenScopeRoute, 0, len(tokenScopeMap)),
	}

	for _, entry := range tokenScopeMap {
		route := tokenScopeRoute{Pattern: entry.Pattern, Area: entry.Area}
		if len(entry.Methods) > 0 || entry.Level != "" || entry.Resource != nil {
			options := &tokenScopeOptions{Methods: entry.Methods, Level: entry.Level}
			if entry.Resource != nil {
				options.Resource = &tokenScopeResourceOut{
					Param:    entry.Resource.Param,
					Prefix:   entry.Resource.Prefix,
					Optional: entry.Resource.Optional,
				}
			}

			route.Options = options
		}

		document.Routes = append(document.Routes, route)
	}

	// The PHP writes JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES: four-space
	// indentation, unescaped slashes, a trailing newline. Go marshals with
	// sorted map keys, so the output is deterministic across runs; the PHP
	// preset order differs (see port/packages/auth/deviations.md).
	encoded, err := marshalTokenScopes(document)
	if err != nil {
		return err
	}

	if c.Check {
		current, readErr := os.ReadFile(TokenScopesPath)
		if readErr != nil || string(current) != encoded {
			con.Error("token-scopes.json is out of date; run go run . ulams:tokens:export-scopes")

			return console.Exit(1)
		}

		return nil
	}

	if err := os.MkdirAll(filepath.Dir(TokenScopesPath), 0o755); err != nil {
		return err
	}

	if err := os.WriteFile(TokenScopesPath, []byte(encoded), 0o644); err != nil {
		return err
	}

	absolute, err := filepath.Abs(TokenScopesPath)
	if err != nil {
		absolute = TokenScopesPath
	}

	con.Info("Wrote " + absolute)

	return nil
}

// marshalTokenScopes renders the JSON document the way the PHP
// json_encode(JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES) does: four-space
// indentation and a trailing newline.
func marshalTokenScopes(document tokenScopesJSON) (string, error) {
	encoded, err := json.MarshalIndent(document, "", "    ")
	if err != nil {
		return "", err
	}

	return string(encoded) + "\n", nil
}

// --- ulams:auth:prune-agent-audit ----------------------------------------------

// PruneAgentAuditCommand is the Go port of PruneAgentAuditCommand
// (api/packages/auth/src/Console/Commands/PruneAgentAuditCommand.php): it
// deletes the agent audit log rows older than the retention period
// (ulams_auth.agent_audit_days, 365 by default) and the daily usage rows
// older than the usage window plus a margin.
type PruneAgentAuditCommand struct {
	// Days keeps this many days, the --days option; zero falls back to
	// the ulams_auth.agent_audit_days config.
	Days int
}

// Name is the command's signature name.
func (PruneAgentAuditCommand) Name() string { return "ulams:auth:prune-agent-audit" }

// Description is the command's description.
func (PruneAgentAuditCommand) Description() string {
	return "Delete agent audit log rows older than the retention period"
}

// Flags declares the --days option.
func (c *PruneAgentAuditCommand) Flags(flags *flag.FlagSet) {
	flags.IntVar(&c.Days, "days", 0, "Keep this many days (default: ulams_auth.agent_audit_days)")
}

// Run prunes the audit and usage rows.
func (c *PruneAgentAuditCommand) Run(ctx context.Context, con *console.Console) error {
	days := c.Days
	if days == 0 {
		days = AgentAuditDays()
	}
	if days < 1 {
		days = 1 // the PHP max(1, $days)
	}

	deleted, err := model.Query[AgentAuditLog]().
		Where("created_at", "<", date.Now(ctx).AddDate(0, 0, -days)).
		Delete(ctx)
	if err != nil {
		return err
	}

	con.Info(fmt.Sprintf("Deleted %d audit rows older than %d days.", deleted, days))

	// the usage endpoint serves at most 90 days; keep a margin
	usageDays := MaxUsageDays + 7
	usageCutoff := date.Now(ctx).AddDate(0, 0, -usageDays).Format("2006-01-02")

	usageDeleted, err := model.Query[ApiTokenUsage]().
		Where("day", "<", usageCutoff).
		Delete(ctx)
	if err != nil {
		return err
	}

	con.Info(fmt.Sprintf("Deleted %d daily usage rows older than %d days.", usageDeleted, usageDays))

	return nil
}

// --- ulams:auth:prune-device-authorizations ------------------------------------

// PruneDeviceAuthorizationsCommand is the Go port of
// PruneDeviceAuthorizationsCommand
// (api/packages/auth/src/Console/Commands/PruneDeviceAuthorizationsCommand.php):
// it revokes the device-login tokens nobody collected and deletes the device
// requests expired for over a day, through the device authorization service.
type PruneDeviceAuthorizationsCommand struct{}

// Name is the command's signature name.
func (PruneDeviceAuthorizationsCommand) Name() string {
	return "ulams:auth:prune-device-authorizations"
}

// Description is the command's description.
func (PruneDeviceAuthorizationsCommand) Description() string {
	return "Revoke device-login tokens nobody collected and delete device requests expired for over a day"
}

// Run prunes the device authorizations.
func (PruneDeviceAuthorizationsCommand) Run(ctx context.Context, con *console.Console) error {
	result, err := NewDeviceAuthorizationService().Prune(ctx)
	if err != nil {
		return err
	}

	con.Info(fmt.Sprintf("Revoked %d uncollected tokens, deleted %d requests.", result.Revoked, result.Deleted))

	return nil
}

// --- ulams:auth:prune-login-handoff --------------------------------------------

// PruneLoginHandoffCommand is the Go port of PruneLoginHandoffCommand
// (api/packages/auth/src/Console/Commands/PruneLoginHandoffCommand.php): it
// deletes the login states and one-time login codes that expired more than a
// day ago, through the login handoff service.
type PruneLoginHandoffCommand struct{}

// Name is the command's signature name.
func (PruneLoginHandoffCommand) Name() string { return "ulams:auth:prune-login-handoff" }

// Description is the command's description.
func (PruneLoginHandoffCommand) Description() string {
	return "Delete login states and one-time login codes that expired more than a day ago"
}

// Run prunes the login handoff states and codes.
func (PruneLoginHandoffCommand) Run(ctx context.Context, con *console.Console) error {
	deleted, err := NewLoginHandoffService().Prune(ctx)
	if err != nil {
		return err
	}

	con.Info(fmt.Sprintf("Deleted %d expired login states and codes.", deleted))

	return nil
}

