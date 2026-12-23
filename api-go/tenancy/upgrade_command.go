package tenancy

// The ulams:upgrade command: the per-target upgrade runner over the registry
// built in task 101108 (api/packages/tenancy/src/Console/UpgradeCommand.php).
//
// It brings the platform and every tenant to the current release: for each
// target it runs the registry's steps scoped to that target (UpgradeSteps::
// forScope), the platform in this process and each tenant through the tenant
// command runner. One-off steps are recorded in tenant_upgrade_steps so a
// second upgrade skips them; a step whose RequiresCommand is not registered in
// this build is skipped and NOT recorded, so it runs on the first upgrade that
// has the command; inactive tenants (or tenants whose provisioning has not
// finished) are skipped. It prints a per-target report and fails when any
// target failed.
//
// The command runs on the platform: a tenant context is refused, the PHP
// TenantContext::isPlatform guard.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/schema"
)

// UpgradeCommand is the Go port of UpgradeCommand: `ulams:upgrade
// {--tenant=* --platform-only --force-step=* --dry-run}`.
type UpgradeCommand struct {
	tenants      stringSliceFlag
	platformOnly bool
	forceSteps   stringSliceFlag
	dryRun       bool
}

// stringSliceFlag is a repeatable string option, the Laravel `{--name=*}`
// signature: each occurrence appends to the slice.
type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	if s == nil {
		return ""
	}

	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(value string) error {
	*s = append(*s, value)

	return nil
}

func (*UpgradeCommand) Name() string { return "ulams:upgrade" }

func (*UpgradeCommand) Description() string {
	return "Bring the platform and every tenant to the current release: migrations, permissions, keys and one-off data steps"
}

// Flags declares the command's options, the PHP signature's {--tenant=*},
// {--platform-only}, {--force-step=*} and {--dry-run}.
func (c *UpgradeCommand) Flags(flags *flag.FlagSet) {
	flags.Var(&c.tenants, "tenant", "Only these tenant slugs (the platform is then left out)")
	flags.BoolVar(&c.platformOnly, "platform-only", false, "Only the platform")
	flags.Var(&c.forceSteps, "force-step", "Run this one-off step again even if it already ran")
	flags.BoolVar(&c.dryRun, "dry-run", false, "List what would run; change and record nothing")
}

// upgradeTarget is one target of the upgrade: the platform (tenant nil) or a
// tenant.
type upgradeTarget struct {
	name   string
	tenant *Tenant
}

// upgradeResult is one target's line of the report.
type upgradeResult struct {
	target  string
	ran     int
	skipped int
	status  string
}

// Run upgrades the platform and the targeted tenants.
func (cmd *UpgradeCommand) Run(ctx context.Context, c *console.Console) error {
	// The PHP TenantContext::isPlatform guard: the Go counterpart is a
	// context carrying no tenant (the command runs on the platform).
	if _, ok := From(ctx); ok {
		c.Errorf("Run the upgrade on the platform, without --domain.")

		return console.Exit(1)
	}

	// Every --force-step must name a registered step.
	known := make([]string, 0)
	for _, step := range All() {
		known = append(known, step.Name)
	}
	for _, name := range cmd.forceSteps {
		if !slices.Contains(known, name) {
			c.Errorf("Unknown step '%s'. Steps: %s", name, strings.Join(known, ", "))

			return console.Exit(1)
		}
	}

	targets, err := cmd.targets(ctx, c)
	if err != nil {
		return err
	}

	results := make([]upgradeResult, 0, len(targets))
	for _, target := range targets {
		results = append(results, cmd.upgrade(ctx, c, target))
	}

	c.Line("")
	rows := make([][]string, 0, len(results))
	for _, r := range results {
		rows = append(rows, []string{r.target, strconv.Itoa(r.ran), strconv.Itoa(r.skipped), r.status})
	}
	c.Table([]string{"target", "ran", "skipped", "result"}, rows)

	var failed []string
	for _, r := range results {
		if r.status == "failed" {
			failed = append(failed, r.target)
		}
	}
	if len(failed) > 0 {
		c.Errorf("%d of %d targets failed: %s", len(failed), len(results), strings.Join(failed, ", "))

		return console.Exit(1)
	}

	if cmd.dryRun {
		c.Info("Dry run: nothing was changed.")
	} else {
		c.Info("Upgrade finished.")
	}

	return nil
}

// targets resolves the upgrade targets, the PHP UpgradeCommand::targets: the
// platform when no --tenant slug is given, every named tenant (or every tenant
// when none is named) unless --platform-only. A named tenant that does not
// exist is an error.
func (cmd *UpgradeCommand) targets(ctx context.Context, c *console.Console) ([]upgradeTarget, error) {
	var slugs []string
	for _, slug := range cmd.tenants {
		if slug != "" {
			slugs = append(slugs, slug)
		}
	}

	hasTenants, err := schema.HasTable(ctx, "tenants")
	if err != nil {
		return nil, err
	}

	var targets []upgradeTarget
	if len(slugs) == 0 {
		targets = append(targets, upgradeTarget{name: Platform})
	}
	if cmd.platformOnly || !hasTenants {
		return targets, nil
	}

	query := model.Query[Tenant]().OrderBy("slug")
	if len(slugs) > 0 {
		query = query.WhereIn("slug", slugs)
	}
	tenants, err := query.Get(ctx)
	if err != nil {
		return nil, err
	}

	found := make(map[string]bool, len(tenants))
	for _, tenant := range tenants {
		found[tenant.Slug] = true
	}
	for _, slug := range slugs {
		if !found[slug] {
			c.Errorf("Tenant '%s' does not exist.", slug)

			return nil, console.Exit(1)
		}
	}

	for i := range tenants {
		targets = append(targets, upgradeTarget{name: tenants[i].Slug, tenant: &tenants[i]})
	}

	return targets, nil
}

// upgrade runs the steps scoped to one target and answers its report line, the
// PHP UpgradeCommand::upgrade.
func (cmd *UpgradeCommand) upgrade(ctx context.Context, c *console.Console, target upgradeTarget) upgradeResult {
	c.Line(target.name)
	result := upgradeResult{target: target.name, status: "ok"}

	// An inactive tenant, or one whose provisioning has not finished, is
	// skipped: finish it with ulams:tenant:create first.
	if target.tenant != nil && (target.tenant.Status != StatusActive || !target.tenant.HasCompleted(StepEnv)) {
		c.Warnf("  skipped: status is '%s' (finish provisioning with ulams:tenant:create first)", target.tenant.Status)
		result.status = "skipped"

		return result
	}

	var host *string
	if target.tenant != nil {
		host = &target.tenant.APIHost
	}
	upgradeContext := UpgradeContextFor(target.name, host)

	done, err := recordedSteps(ctx, target.name)
	if err != nil {
		c.Errorf("  %s failed: %s", target.name, strings.TrimSpace(err.Error()))
		result.status = "failed"

		return result
	}
	forced := cmd.forceSteps

	for _, step := range ForScope(target.tenant == nil) {
		// A step whose command is not registered in this build is skipped and
		// not recorded, so it runs on the first upgrade that has the command.
		if step.RequiresCommand != nil && !CommandRegistered(ctx, *step.RequiresCommand) {
			c.Line(fmt.Sprintf("  skip %s (command %s is not available in this release)", step.Name, *step.RequiresCommand))
			result.skipped++

			continue
		}
		// A one-off step that already ran is skipped unless --force-step names
		// it.
		if step.Once && slices.Contains(done, step.Name) && !slices.Contains(forced, step.Name) {
			c.Line(fmt.Sprintf("  skip %s (already ran)", step.Name))
			result.skipped++

			continue
		}
		if cmd.dryRun {
			every := ""
			if !step.Once {
				every = " (every upgrade)"
			}
			c.Line(fmt.Sprintf("  would run %s%s", step.Name, every))
			result.ran++

			continue
		}

		since := ""
		if step.Since != nil {
			since = fmt.Sprintf(" (since %s)", *step.Since)
		}
		c.Line(fmt.Sprintf("  run %s%s", step.Name, since))

		output, err := step.Callback(ctx, upgradeContext)
		if err != nil {
			c.Errorf("  %s failed: %s", step.Name, strings.TrimSpace(err.Error()))
			result.status = "failed"

			return result
		}
		output = strings.TrimSpace(output)
		if output != "" {
			c.Line("    " + strings.ReplaceAll(output, "\n", "\n    "))
		}
		if step.Once {
			if err := recordUpgradeStep(ctx, target.name, step.Name, step.Since); err != nil {
				c.Errorf("  %s failed: %s", step.Name, strings.TrimSpace(err.Error()))
				result.status = "failed"

				return result
			}
		}
		result.ran++
	}

	return result
}

// recordedSteps answers the one-off steps already recorded for a target, the
// PHP TenantUpgradeStep::query()->where('target', $target)->pluck('step')->all().
func recordedSteps(ctx context.Context, target string) ([]string, error) {
	rows, err := model.Query[TenantUpgradeStep]().WhereEq("target", target).Get(ctx)
	if err != nil {
		return nil, err
	}

	steps := make([]string, 0, len(rows))
	for _, row := range rows {
		steps = append(steps, row.Step)
	}

	return steps, nil
}

// recordUpgradeStep records a one-off step for a target, the PHP
// TenantUpgradeStep::query()->updateOrCreate: it writes the step's since and
// the current time, creating the row when the target has not run it before.
func recordUpgradeStep(ctx context.Context, target, name string, since *string) error {
	row, err := model.Query[TenantUpgradeStep]().
		WhereEq("target", target).
		WhereEq("step", name).
		First(ctx)

	var notFound *db.NotFoundError
	switch {
	case err == nil:
		return model.Update(ctx, &row, db.Values{"since": since, "ran_at": date.Now(ctx)})
	case errors.As(err, &notFound):
		row = TenantUpgradeStep{Target: target, Step: name, Since: since, RanAt: date.Now(ctx)}

		return model.Create(ctx, &row)
	default:
		return err
	}
}

// UpgradeArgument is one Artisan::call-style argument the PHP
// UpgradeCommand::tokens converts to a command line token: Key empty for a
// positional argument, the option name for a named one; Value a string, bool,
// nil, or a slice of values for a repeated option.
type UpgradeArgument struct {
	Key   string
	Value any
}

// Tokens converts Artisan::call-style arguments to command line tokens, the
// PHP UpgradeCommand::tokens: a positional argument (empty Key) becomes its
// value, a true option becomes its bare name, false and nil are dropped, and
// every other value becomes --key=value (a slice repeats the option once per
// item).
//
// The in-process execution does not need this conversion — the registry's
// Command helper takes command line tokens directly and the in-process command
// runner hands them to app.Call unchanged (port/packages/tenancy/deviations.md)
// — but it is ported for parity and for a ported package that registers a step
// from a PHP Artisan::call-style argument array.
func Tokens(arguments []UpgradeArgument) []string {
	var tokens []string
	for _, argument := range arguments {
		if argument.Key == "" {
			tokens = append(tokens, fmt.Sprint(argument.Value))

			continue
		}

		switch value := argument.Value.(type) {
		case nil:
			continue
		case bool:
			if value {
				tokens = append(tokens, argument.Key)
			}
		default:
			if rv := reflect.ValueOf(value); rv.Kind() == reflect.Slice {
				for i := 0; i < rv.Len(); i++ {
					tokens = append(tokens, fmt.Sprintf("%s=%v", argument.Key, rv.Index(i).Interface()))
				}

				continue
			}
			tokens = append(tokens, fmt.Sprintf("%s=%v", argument.Key, value))
		}
	}

	return tokens
}