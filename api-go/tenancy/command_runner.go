package tenancy

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"
)

// inProcessCommandRunner is the Go TenantCommandRunner. PHP spawns
// `php artisan <arguments> --domain=<host>` in a child process with a scrubbed
// environment; the Go port runs the command in-process in the one long-lived
// process: it resolves the tenant by host, binds it with Run and invokes the
// named command on the application, laravel.App.Call being the Artisan::call
// equivalent. The application is reached with
// laravel.ServicesOf[*laravel.App]: the app-level wiring registers it as a
// service (app/services.New), so package code reads it from the context it
// carries.
//
// The env scrubbing — PHP unsets every key of .env and .env.<host> plus $_ENV,
// keeping PATH/HOME/USER/HOSTNAME/TMPDIR/LANG/TERM — has no in-process
// counterpart: one process shares one environment, and a tenant's values come
// from its row's env_overrides, not from a child process's env.
type inProcessCommandRunner struct{}

// Run runs `artisan <arguments>` for the tenant that answers on host and
// answers the combined output. It answers an error carrying the command's
// output when the command fails, the PHP RuntimeException.
func (inProcessCommandRunner) Run(ctx context.Context, host string, arguments []string) (string, error) {
	app := laravel.ServicesOf[*laravel.App](ctx)

	tenant, found, err := RegistryFrom(ctx).Lookup(ctx, host)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("tenancy: no tenant answers on host %q", host)
	}

	var stdout, stderr bytes.Buffer
	con := console.New(strings.NewReader(""), &stdout, &stderr)

	err = Run(ctx, tenant, func(ctx context.Context) error {
		return app.Call(ctx, con, arguments...)
	})

	output := strings.TrimSpace(stdout.String() + "\n" + stderr.String())
	if err != nil {
		return output, fmt.Errorf("artisan %s failed for %s:\n%s", strings.Join(arguments, " "), host, output)
	}

	return output, nil
}