package tenancy

// The ulams:tenant:seed-demo command: the Go port of SeedTenantDemoCommand
// (api/packages/tenancy/src/Console/SeedTenantDemoCommand.php). It creates
// the demo users — the admin, the tutor and the students — and the public
// settings the front reads. It runs inside a tenant (`--domain=<host>`);
// ulams:tenant:create calls it as its last provisioning step.
//
// The users and the roles are written through db.Table, not through the
// models or the permissions package: the tenancy package cannot import
// app/models, app/permissions or app/core (each imports tenancy back), so
// the guard "api" and the morph type "user" are the literals the permissions
// package documents (permissions.Guard, permissions.ModelType).

import (
	"context"
	"flag"
	"math/rand"
	"slices"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"

	"app/contracts"
)

// The DefaultLanguage constants the demo seeder writes, the PHP
// Ulams\Settings\Support\DefaultLanguage. The settings package is not
// ported yet, so the constants live here until its task moves them.
const (
	defaultLanguageGroup = "global"
	defaultLanguageKey   = "language"
)

// defaultLanguageValues are the languages the learner app knows, the PHP
// DefaultLanguage::VALUES.
var defaultLanguageValues = []string{"en", "pl", "zh"}

// demoFirstNames and demoLastNames stand in for Faker: the PHP seeder draws
// the demo names from Faker\Factory, and Go has no faker dependency, so the
// names come from a small built-in list picked at random (deviations.md).
var demoFirstNames = []string{
	"Ada", "Grace", "Alan", "Edsger", "Barbara",
	"Donald", "Margaret", "Linus", "Radia", "Ken",
}
var demoLastNames = []string{
	"Lovelace", "Hopper", "Turing", "Dijkstra", "Liskov",
	"Knuth", "Hamilton", "Torvalds", "Perlman", "Thompson",
}

// SeedTenantDemoCommand is the Go port of SeedTenantDemoCommand:
// `ulams:tenant:seed-demo {--users=5} {--name=} {--theme=} {--accent=}
// {--language=} {--front-url=} {--email-domain=}`.
type SeedTenantDemoCommand struct {
	users       string
	name        string
	theme       string
	accent      string
	language    string
	frontURL    string
	emailDomain string
}

func (*SeedTenantDemoCommand) Name() string { return "ulams:tenant:seed-demo" }

func (*SeedTenantDemoCommand) Description() string {
	return "Create demo users and public settings for the current tenant (internal step of ulams:tenant:create)"
}

// Flags declares the command's options, the PHP signature's {--users=5} and
// friends.
func (cmd *SeedTenantDemoCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&cmd.users, "users", "5", "Number of students")
	flags.StringVar(&cmd.name, "name", "", "Display name, stored as global.companyName")
	flags.StringVar(&cmd.theme, "theme", "", "Front theme preset key, stored as theme.theme")
	flags.StringVar(&cmd.accent, "accent", "", "Accent colour, stored as theme.accent")
	flags.StringVar(&cmd.language, "language", "", "Default language of the account pages and of courses without one (en, pl or zh), stored as global.language; without it an existing value is kept, else en")
	flags.StringVar(&cmd.frontURL, "front-url", "", "Stored as global.frontURL")
	flags.StringVar(&cmd.emailDomain, "email-domain", "", "Domain of the demo e-mail addresses")
}

// Run seeds the demo users and the public settings. The PHP handle: the
// platform guard, the language validation, the demo users, the settings and
// the info message.
func (cmd *SeedTenantDemoCommand) Run(ctx context.Context, c *console.Console) error {
	// The PHP TenantContext::isPlatform guard: the command seeds a tenant, so
	// a platform context is refused.
	tenant, ok := From(ctx)
	if !ok {
		c.Error("This command seeds a tenant: run it with --domain=<tenant host>.")

		return console.Exit(1)
	}

	// The language validation: --language must be one of the languages the
	// learner app knows.
	if cmd.language != "" && !slices.Contains(defaultLanguageValues, cmd.language) {
		c.Errorf("--language must be one of: %s.", strings.Join(defaultLanguageValues, ", "))

		return console.Exit(1)
	}

	// The settings contract: the settings package provides it; until it is
	// ported contracts.Use answers the missing-provider error (deviations.md).
	settings, err := contracts.Use[contracts.Settings](ctx)
	if err != nil {
		return err
	}

	// The demo e-mail domain and the shared password, the PHP handle's $domain
	// and $password: the --email-domain option or the tenant's email domain,
	// and INITIAL_USER_PASSWORD or the deployment's demo password.
	domain := cmd.emailDomain
	if domain == "" {
		domain = EmailDomain(ctx, tenant)
	}
	password := namingEnv(ctx, "INITIAL_USER_PASSWORD", namingEnv(ctx, "TENANT_DEMO_PASSWORD", "secret"))

	// The demo users: the admin, the tutor and the students, the PHP
	// seedUser calls. The admin e-mail is INITIAL_USER_EMAIL or admin@domain.
	adminEmail := namingEnv(ctx, "INITIAL_USER_EMAIL", "admin@"+domain)
	if err := cmd.seedUser(ctx, c, adminEmail, "admin", password); err != nil {
		return err
	}
	if err := cmd.seedUser(ctx, c, "tutor@"+domain, "tutor", password); err != nil {
		return err
	}
	students, convErr := strconv.Atoi(cmd.users)
	if convErr != nil {
		// the PHP (int) cast of a non-numeric string is 0
		students = 0
	}
	for i := 1; i <= students; i++ {
		if err := cmd.seedUser(ctx, c, "student"+strconv.Itoa(i)+"@"+domain, "student", password); err != nil {
			return err
		}
	}

	// The public settings, the PHP handle's setting() calls. An option wins;
	// without one an existing value is kept, else the default is written.
	if err := cmd.writeSettings(ctx, settings); err != nil {
		return err
	}

	c.Info("Demo users and settings ready.")

	return nil
}

// writeSettings writes the public settings the front reads, the PHP handle's
// setting() block: global.companyName, global.language, global.frontURL,
// theme.theme and theme.accent.
func (cmd *SeedTenantDemoCommand) writeSettings(ctx context.Context, settings contracts.Settings) error {
	// Each setting is written on its own, the PHP handle's independent
	// if/elseif blocks: an option wins, else an existing value is kept, else
	// the default is written.
	if cmd.name != "" {
		if err := settings.Put(ctx, "global", "companyName", cmd.name); err != nil {
			return err
		}
	} else {
		exists, err := settings.Has(ctx, "global", "companyName")
		if err != nil {
			return err
		}
		if !exists {
			if err := settings.Put(ctx, "global", "companyName", config.From(ctx).App.Name); err != nil {
				return err
			}
		}
	}

	if cmd.language != "" {
		if err := settings.Put(ctx, defaultLanguageGroup, defaultLanguageKey, cmd.language); err != nil {
			return err
		}
	} else {
		exists, err := settings.Has(ctx, defaultLanguageGroup, defaultLanguageKey)
		if err != nil {
			return err
		}
		if !exists {
			if err := settings.Put(ctx, defaultLanguageGroup, defaultLanguageKey, "en"); err != nil {
				return err
			}
		}
	}

	if cmd.frontURL != "" {
		if err := settings.Put(ctx, "global", "frontURL", cmd.frontURL); err != nil {
			return err
		}
	}
	if cmd.theme != "" {
		if err := settings.Put(ctx, "theme", "theme", cmd.theme); err != nil {
			return err
		}
	}
	if cmd.accent != "" {
		if err := settings.Put(ctx, "theme", "accent", cmd.accent); err != nil {
			return err
		}
	}

	return nil
}

// seedUser creates the demo user with the given email and role when no user
// carries the email yet, gives the user the role and prints the account line.
// The PHP seedUser: firstWhere the email, forceFill a new user when absent,
// Role::findOrCreate and assignRole under the "api" guard.
func (cmd *SeedTenantDemoCommand) seedUser(ctx context.Context, c *console.Console, email, role, password string) error {
	exists, err := db.Table("users").WhereEq("email", email).Exists(ctx)
	if err != nil {
		return err
	}

	var userID int64
	if !exists {
		hashed, hashErr := hash.Make(ctx, password)
		if hashErr != nil {
			return hashErr
		}
		now := date.Now(ctx)
		first, last := demoName()
		userID, err = db.Table("users").InsertGetID(ctx, db.Values{
			// The Go users table carries a name column the PHP one does not
			// (deviations.md); the full name is the demo name.
			"name":              first + " " + last,
			"email":             email,
			"first_name":        first,
			"last_name":         last,
			"password":          hashed,
			"is_active":         true,
			"email_verified_at": now,
			"created_at":        now,
			"updated_at":        now,
		})
		if err != nil {
			return err
		}
	} else {
		userID, err = db.Table("users").WhereEq("email", email).Value[int64](ctx, "id")
		if err != nil {
			return err
		}
	}

	roleID, err := findOrCreateRole(ctx, role)
	if err != nil {
		return err
	}

	attached, err := db.Table("model_has_roles").
		WhereEq("role_id", roleID).
		WhereEq("model_type", "user").
		WhereEq("model_id", userID).
		Exists(ctx)
	if err != nil {
		return err
	}
	if !attached {
		if err := db.Table("model_has_roles").Insert(ctx, db.Values{
			"role_id":    roleID,
			"model_type": "user",
			"model_id":   userID,
		}); err != nil {
			return err
		}
	}

	c.Linef("  %s: %s", role, email)

	return nil
}

// findOrCreateRole answers the id of the role with the given name under the
// "api" guard, creating it when absent, the PHP Role::findOrCreate.
func findOrCreateRole(ctx context.Context, name string) (int64, error) {
	exists, err := db.Table("roles").WhereEq("name", name).WhereEq("guard_name", "api").Exists(ctx)
	if err != nil {
		return 0, err
	}
	if exists {
		return db.Table("roles").WhereEq("name", name).WhereEq("guard_name", "api").Value[int64](ctx, "id")
	}

	now := date.Now(ctx)

	return db.Table("roles").InsertGetID(ctx, db.Values{
		"name":       name,
		"guard_name": "api",
		"created_at": now,
		"updated_at": now,
	})
}

// demoName answers a random demo first and last name, the PHP
// $faker->firstName() and $faker->lastName().
func demoName() (string, string) {
	return demoFirstNames[rand.Intn(len(demoFirstNames))], demoLastNames[rand.Intn(len(demoLastNames))]
}

// compile-time check that the command satisfies the framework's Command
// interface, the way every registered command does.
var _ laravel.Command = (*SeedTenantDemoCommand)(nil)