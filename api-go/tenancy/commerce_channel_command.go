package tenancy

// The ulams:tenant:commerce-channel command: the Go port of
// CommerceChannelCommand (api/packages/tenancy/src/Console/
// CommerceChannelCommand.php). It creates or repairs the commerce channel of
// tenants that were provisioned before commerce was switched on, or whose
// channel was lost. Idempotent; also runs as an upgrade step. It does nothing
// without a provider that has channels. It runs on the platform only.

import (
	"context"
	"flag"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/model"
)

// CommerceChannelCommand is the Go port of CommerceChannelCommand:
// `ulams:tenant:commerce-channel {slug?}`.
type CommerceChannelCommand struct{}

func (*CommerceChannelCommand) Name() string { return "ulams:tenant:commerce-channel" }

func (*CommerceChannelCommand) Description() string {
	return "Create the commerce channel (and webhook link) of tenants that have none"
}

// Arguments declares the optional slug positional argument, the PHP
// signature's {slug?}.
func (*CommerceChannelCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{
			Name:        "slug",
			Description: "One tenant; default every active tenant",
			Required:    false,
		},
	}
}

// Flags declares the command's options; the PHP signature has none.
func (*CommerceChannelCommand) Flags(flags *flag.FlagSet) {}

// Run ensures the commerce channel of one or every active tenant. The PHP
// handle: the platform guard, the commerce-enabled check, the active tenants
// (filtered by the slug argument) and the ensure call per tenant.
func (cmd *CommerceChannelCommand) Run(ctx context.Context, c *console.Console) error {
	// The PHP TenantContext::isPlatform guard: the command runs on the
	// platform, a tenant context is refused.
	if _, ok := From(ctx); ok {
		c.Errorf("Run tenant commands on the platform, without --domain.")

		return console.Exit(1)
	}

	// The commerce-enabled check: without a provider there is nothing to do.
	enabled, err := CommerceEnabled(ctx)
	if err != nil {
		return err
	}
	if !enabled {
		c.Line("No commerce provider with channels is configured (COMMERCE_PROVIDER=sylius); nothing to do.")

		return nil
	}

	// The slug argument, the PHP {slug?}.
	var slug string
	if len(c.Args) > 0 {
		slug = c.Args[0]
	}

	// The active tenants ordered by slug, filtered by the slug argument when
	// it is given, the PHP query.
	query := model.Query[Tenant]().WhereEq("status", StatusActive)
	if slug != "" {
		query = query.WhereEq("slug", slug)
	}
	tenants, err := query.OrderBy("slug").Get(ctx)
	if err != nil {
		return err
	}

	if len(tenants) == 0 {
		if slug != "" {
			c.Warnf("No active tenant %q.", slug)

			return console.Exit(1)
		}
		c.Warn("No active tenants.")

		return nil
	}

	// The ensure call per tenant, the PHP loop.
	failed := false
	for i := range tenants {
		tenant := &tenants[i]
		channel, err := EnsureCommerceChannel(ctx, tenant)
		if err != nil {
			failed = true
			c.Errorf("  %s: %s", tenant.APIHost, err.Error())

			continue
		}
		c.Linef("  channel %s %s", channel, tenant.APIHost)
	}

	if failed {
		return console.Exit(1)
	}

	return nil
}

// compile-time check that the command satisfies the framework's Command
// interface, the way every registered command does.
var _ laravel.Command = (*CommerceChannelCommand)(nil)