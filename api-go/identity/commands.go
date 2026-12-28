package identity

// The identity package's console commands (task 101421), the Go ports of
// api/packages/identity/src/Console/RefreshMetadataCommand.php and
// PruneIdentityCommand.php. The PHP commands run inside each domain's
// scheduler loop, so every tenant is refreshed and pruned daily; the Go port
// has one scheduler process, so the commands visit every active tenant
// themselves (tenancy.Each, the csp-reports:prune precedent in the core
// package) and the prune sums the deleted rows across the tenants
// (port/packages/identity/deviations.md).

import (
	"context"
	"flag"
	"strconv"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/model"

	"app/tenancy"
)

// Commands lists the identity package's commands; Package.Register installs
// them with app.Commands and the schedule runs them (the Go counterpart of
// UlamsIdentityServiceProvider::boot).
var Commands = []laravel.Command{
	&RefreshMetadataCommand{},
	&PruneIdentityCommand{},
}

// ---------------------------------------------------------------------------
// identity:refresh-metadata (RefreshMetadataCommand.php)
// ---------------------------------------------------------------------------

// RefreshMetadataCommand is the Go port of RefreshMetadataCommand: it
// fetches the metadata of every enabled SAML provider that has a metadata
// URL and applies what the policy allows — new signing certificates are
// added by itself, other changes wait for an administrator (the provider
// service's RefreshMetadata). The --provider option narrows the run to one
// provider slug.
type RefreshMetadataCommand struct {
	// Provider is the --provider option: only this provider slug. The empty
	// string (the default) refreshes every eligible provider.
	Provider string
}

// Name is the command's signature name.
func (*RefreshMetadataCommand) Name() string { return "identity:refresh-metadata" }

// Description is the command's description.
func (*RefreshMetadataCommand) Description() string {
	return "Refresh the SAML identity provider metadata (new signing certificates are added; other changes wait for an administrator)"
}

// Flags declares the --provider option, the PHP signature's {--provider= }.
func (c *RefreshMetadataCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.Provider, "provider", "", "Only this provider slug")
}

// Run refreshes the metadata of every eligible provider of every active
// tenant. It answers the PHP FAILURE exit status when at least one refresh
// failed or needs attention.
func (cmd *RefreshMetadataCommand) Run(ctx context.Context, con *console.Console) error {
	failed := 0

	if err := tenancy.Each(ctx, func(ctx context.Context, tenant tenancy.Tenant) error {
		n, err := refreshMetadataForTenant(ctx, cmd.Provider, con)
		failed += n

		return err
	}); err != nil {
		return err
	}

	if failed > 0 {
		return console.Exit(1)
	}

	return nil
}

// refreshMetadataForTenant refreshes the metadata of one tenant's eligible
// providers — the enabled SAML providers that carry a metadata URL, ordered
// by slug, the PHP query — and answers how many refreshes failed or need
// attention. It prints one line per provider, the PHP $this->line does.
func refreshMetadataForTenant(ctx context.Context, slug string, con *console.Console) (int, error) {
	query := model.Query[IdentityProvider]().
		WhereEq("protocol", ProtocolSAML).
		WhereEq("enabled", true).
		WhereNotNull("saml").
		OrderBy("slug")
	if slug != "" {
		query = query.WhereEq("slug", slug)
	}

	providers, err := query.Get(ctx)
	if err != nil {
		return 0, err
	}

	failed := 0
	for _, provider := range providers {
		// a provider without a metadata URL has nothing to fetch
		if samlString(providerSaml(&provider), "metadata_url") == "" {
			continue
		}

		result, err := RefreshMetadata(ctx, &provider, false, "system")
		if err != nil {
			return failed, err
		}

		line := provider.Slug + ": " + result.Status
		if result.Reason != nil {
			line += " (" + *result.Reason + ")"
		}
		if len(result.Added) > 0 {
			line += ", " + strconv.Itoa(len(result.Added)) + " certificate(s) added"
		}
		if len(result.Removed) > 0 {
			line += ", " + strconv.Itoa(len(result.Removed)) + " removed"
		}
		con.Line(line)

		if result.Status == "failed" || result.Status == "attention" {
			failed++
		}
	}

	return failed, nil
}

// ---------------------------------------------------------------------------
// identity:prune (PruneIdentityCommand.php)
// ---------------------------------------------------------------------------

// PruneIdentityCommand is the Go port of PruneIdentityCommand: it drops the
// replay records that can no longer matter (the SAML service's PruneReplays)
// and the IdP sessions whose tokens expired long ago — the identity sessions
// older than 60 days.
type PruneIdentityCommand struct{}

// Name is the command's signature name.
func (*PruneIdentityCommand) Name() string { return "identity:prune" }

// Description is the command's description.
func (*PruneIdentityCommand) Description() string {
	return "Delete expired SAML replay records and old identity sessions"
}

// Run prunes every active tenant and prints the PHP info line with the
// summed deleted rows.
func (*PruneIdentityCommand) Run(ctx context.Context, con *console.Console) error {
	replays, sessions := int64(0), int64(0)

	if err := tenancy.Each(ctx, func(ctx context.Context, tenant tenancy.Tenant) error {
		pruned, err := PruneReplays(ctx)
		if err != nil {
			return err
		}
		replays += pruned

		old, err := model.Query[IdentitySession]().
			Where("created_at", "<", date.Now(ctx).AddDate(0, 0, -60)).
			Delete(ctx)
		if err != nil {
			return err
		}
		sessions += old

		return nil
	}); err != nil {
		return err
	}

	con.Infof("Deleted %d replay record(s) and %d session(s).", replays, sessions)

	return nil
}
