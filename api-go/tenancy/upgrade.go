package tenancy

// The upgrade registry: the steps `ulams:upgrade` runs, in registration
// order (api/packages/tenancy/src/Upgrade). Packages register their own steps
// from their Register; the tenancy package registers the ten default steps
// every installation has (DefaultUpgradeSteps).
//
// A step runs once per target (the platform and every tenant) and is then
// recorded in tenant_upgrade_steps, unless it is registered with once false
// (it then runs on every upgrade, for migrations and other idempotent work).
// A step whose RequiresCommand is not registered in this build is skipped and
// not recorded, so it runs later, on the first upgrade that has the command.
// A step must be safe to run again (--force-step=<name> does so).

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"

	laravel "go.laravel.com"
	"go.laravel.com/console"
)

// The upgrade step scopes, the PHP UpgradeSteps::BOTH, PLATFORM and TENANT.
const (
	ScopeBoth     = "both"
	ScopePlatform = "platform"
	ScopeTenant   = "tenant"
)

// UpgradeCallback is one step's work for the target it runs for. It answers
// the line of output the report shows (empty when there is none) and an error
// when the step fails, the PHP Closure(UpgradeContext): (string|null) that
// throws.
type UpgradeCallback func(ctx context.Context, c *UpgradeContext) (string, error)

// UpgradeStep is one registered upgrade step, the PHP UpgradeStep DTO.
type UpgradeStep struct {
	// Name identifies the step in the report and in tenant_upgrade_steps.
	Name string
	// Callback is the step's work.
	Callback UpgradeCallback
	// Since is the release that introduced the step, shown in the report.
	Since *string
	// Once is false for a step that runs on every upgrade.
	Once bool
	// Scope is ScopeBoth, ScopePlatform or ScopeTenant.
	Scope string
	// RequiresCommand is the console command the step needs; the step is
	// skipped while the command is not registered in this build.
	RequiresCommand *string
}

// UpgradeContext is what a step can do for the target it runs for: the
// platform (in this process) or one tenant (tenant-bound, so the tenant's own
// configuration applies), the PHP UpgradeContext.
type UpgradeContext struct {
	// Target is the platform (Platform) or a tenant slug.
	Target string
	// Host is the tenant's api_host, or nil for the platform.
	Host *string

	// artisan runs a command for the target and answers its output.
	artisan func(ctx context.Context, command string, arguments []string) (string, error)
}

// NewUpgradeContext builds the upgrade context for a target with the given
// artisan function, the PHP UpgradeContext constructor: the artisan runs a
// command for the target and answers its output.
func NewUpgradeContext(target string, host *string, artisan func(ctx context.Context, command string, arguments []string) (string, error)) *UpgradeContext {
	return &UpgradeContext{Target: target, Host: host, artisan: artisan}
}

// UpgradeContextFor builds the standard context for a target: the platform
// (host nil) or one tenant (its api_host). The Artisan method runs a console
// command for the target — in-process for the platform, tenant-bound for a
// tenant — and answers its output; a non-zero exit is an error, the PHP
// RuntimeException. The upgrade command (task 101109) builds its contexts with
// this.
func UpgradeContextFor(target string, host *string) *UpgradeContext {
	return NewUpgradeContext(target, host, func(ctx context.Context, command string, arguments []string) (string, error) {
		if host == nil {
			return runArtisanOnPlatform(ctx, command, arguments)
		}

		return CommandRunnerFrom(ctx).Run(ctx, *host, append([]string{command}, arguments...))
	})
}

// IsPlatform reports whether the context targets the platform itself.
func (c *UpgradeContext) IsPlatform() bool {
	return c.Host == nil
}

// Artisan runs a console command for this target and answers its output. A
// non-zero exit is an error, the PHP artisan throwing.
func (c *UpgradeContext) Artisan(ctx context.Context, command string, arguments []string) (string, error) {
	return c.artisan(ctx, command, arguments)
}

// runArtisanOnPlatform runs a command in this process, the PHP
// UpgradeCommand::runOnPlatform: Artisan::call plus Artisan::output, throwing
// on a non-zero exit.
func runArtisanOnPlatform(ctx context.Context, command string, arguments []string) (string, error) {
	app := laravel.ServicesOf[*laravel.App](ctx)

	var stdout, stderr bytes.Buffer
	con := console.New(strings.NewReader(""), &stdout, &stderr)

	err := app.Call(ctx, con, append([]string{command}, arguments...)...)

	output := strings.TrimSpace(stdout.String() + "\n" + stderr.String())
	if err != nil {
		return output, fmt.Errorf("artisan %s failed:\n%s", command, output)
	}

	return output, nil
}

// The process-wide step registry, the PHP UpgradeSteps::$steps. A mutex
// guards it: the Go API is one long-lived process whose web server, queue
// workers and scheduler register and read steps concurrently.
var upgradeSteps = struct {
	mu    sync.RWMutex
	steps []UpgradeStep
}{}

// Register adds a step to the registry under name, the PHP UpgradeSteps::
// register. Registering a name again replaces the earlier step and keeps its
// position. since is the release that introduced the step (nil when unknown);
// once is false for a step that runs on every upgrade; scope is ScopeBoth,
// ScopePlatform or ScopeTenant; requiresCommand is the console command the
// step needs (nil when the step needs none).
func Register(name string, callback UpgradeCallback, since *string, once bool, scope string, requiresCommand *string) {
	step := UpgradeStep{
		Name:            name,
		Callback:        callback,
		Since:           since,
		Once:            once,
		Scope:           scope,
		RequiresCommand: requiresCommand,
	}

	upgradeSteps.mu.Lock()
	defer upgradeSteps.mu.Unlock()

	for i := range upgradeSteps.steps {
		if upgradeSteps.steps[i].Name == name {
			upgradeSteps.steps[i] = step

			return
		}
	}

	upgradeSteps.steps = append(upgradeSteps.steps, step)
}

// Command registers a step that runs one console command, the PHP
// UpgradeSteps::command — the common case. arguments are the command's
// arguments and options as command line tokens, as for app.Call; the PHP
// Artisan::call-style array is converted to these tokens at registration.
// requiresCommand is true when the step needs command to be registered in this
// build, which is then the step's RequiresCommand.
func Command(name, command string, arguments []string, since *string, once bool, scope string, requiresCommand bool) {
	var requires *string
	if requiresCommand {
		requires = &command
	}

	Register(name, func(ctx context.Context, c *UpgradeContext) (string, error) {
		return c.Artisan(ctx, command, arguments)
	}, since, once, scope, requires)
}

// All returns every registered step, in registration order, the PHP
// UpgradeSteps::all.
func All() []UpgradeStep {
	upgradeSteps.mu.RLock()
	defer upgradeSteps.mu.RUnlock()

	return append([]UpgradeStep(nil), upgradeSteps.steps...)
}

// ForScope returns the registered steps that run for the given target, the
// PHP UpgradeSteps::forScope: the steps scoped to both, plus the platform
// steps when isPlatform is true or the tenant steps when it is false.
func ForScope(isPlatform bool) []UpgradeStep {
	wanted := ScopeTenant
	if isPlatform {
		wanted = ScopePlatform
	}

	upgradeSteps.mu.RLock()
	defer upgradeSteps.mu.RUnlock()

	var steps []UpgradeStep
	for _, step := range upgradeSteps.steps {
		if step.Scope == ScopeBoth || step.Scope == wanted {
			steps = append(steps, step)
		}
	}

	return steps
}

// Flush empties the registry, the PHP UpgradeSteps::flush. Tests use it to
// start from a known state.
func Flush() {
	upgradeSteps.mu.Lock()
	defer upgradeSteps.mu.Unlock()

	upgradeSteps.steps = nil
}

// CommandRegistered reports whether the named console command is registered in
// this build, the PHP UpgradeCommand's check against array_keys(Artisan::all
// ()): a step whose RequiresCommand is not registered is skipped and not
// recorded, so it runs on the first upgrade that has the command.
//
// The framework keeps the application's commands private, so the check probes
// the command with --help: a registered command answers its help and no error,
// an unregistered one answers the unknown-command error.
func CommandRegistered(ctx context.Context, name string) bool {
	app := laravel.ServicesOf[*laravel.App](ctx)

	var out bytes.Buffer
	con := console.New(strings.NewReader(""), &out, &out)

	return app.Call(ctx, con, name, "--help") == nil
}

// RegisterDefaultUpgradeSteps registers the ten steps every installation has,
// in the order they must run: the platform first (it rebuilds the tenants' env
// files and keys that the tenant steps need), then each tenant, the PHP
// DefaultUpgradeSteps::register.
//
// It is idempotent: it flushes the registry first, so the package's Register
// can call it on every application build and the result is the same registry
// (port/packages/tenancy/deviations.md). The steps whose commands come from
// packages that are not ported yet (lti, cmi5, meetings, auth) are registered
// with their RequiresCommand; the upgrade command skips them while the command
// is not registered (CommandRegistered).
func RegisterDefaultUpgradeSteps() {
	Flush()

	// rebuild .env.<host>, registrations and Passport keys of every tenant (a
	// fresh container loses them)
	Command("sync_env", "ulams:tenant:sync-env", nil, nil, false, ScopePlatform, false)
	// least-privilege env files and public keys the H5P service mounts in
	// production (no-op without H5P_SERVICE_CONFIG_DIR)
	Command("h5p_export_config", "ulams:h5p:export-config", nil, nil, false, ScopePlatform, false)
	Command("migrate", "migrate", []string{"--force"}, nil, false, ScopeBoth, false)
	// new permissions of the release (the seeder only adds what is missing)
	Command("permissions", "db:seed", []string{"--class=PermissionsSeeder", "--force"}, nil, false, ScopeBoth, false)
	// the commerce channel of tenants made before commerce was switched on
	// (ADR 0131); a no-op without a provider that has channels
	Command("commerce_channel", "ulams:tenant:commerce-channel", nil, nil, false, ScopePlatform, false)
	// per-tenant LTI signing keys (ADR 0012); a no-op when the key set exists
	Command("lti_keys", "ulams:lti:rotate-keys", []string{"--init"}, nil, false, ScopeBoth, true)
	// SCORM and cmi5 packages uploaded to the local disk move to the bucket
	// (L0-09)
	Command("cmi5_move_to_bucket", "cmi5:move-to-bucket", nil, upgradeString("0.2"), true, ScopeBoth, true)
	// the meetings frames purge runs a dry run first, so the report shows what
	// the real run removes, the PHP DefaultUpgradeSteps custom callback
	Register("meetings_purge_frames", func(ctx context.Context, c *UpgradeContext) (string, error) {
		preview, err := c.Artisan(ctx, "meetings:purge-frames", []string{"--dry-run"})
		if err != nil {
			return "", err
		}

		out, err := c.Artisan(ctx, "meetings:purge-frames", nil)
		if err != nil {
			return "", err
		}

		return strings.TrimSpace(preview + "\n" + out), nil
	}, upgradeString("0.2"), true, ScopeBoth, upgradeString("meetings:purge-frames"))
	// accounts of the old social login carry the password "1": make it unusable
	// and revoke their tokens
	Command("disarm_legacy_social_passwords", "ulams:auth:disarm-legacy-social-passwords", nil, upgradeString("0.3"), true, ScopeBoth, true)
	// views created before the package rename carry the old class names
	Command("recreate_views", "ulams:db:recreate-views", nil, upgradeString("0.2"), true, ScopeBoth, false)
}

// upgradeString returns a pointer to s, for the optional Since and
// RequiresCommand fields.
func upgradeString(s string) *string {
	return &s
}