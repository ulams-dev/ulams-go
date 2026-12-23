package tenancy

// The ulams:db:recreate-views command (api/packages/tenancy/src/Console/
// RecreateViewsCommand.php): recreates the searchable_events SQL view over
// webinars and stationary_events with the current model class names, so a
// view created before a package rename stops carrying the old names in its
// event_type column. It runs for a tenant with --domain: the Go counterpart
// is the tenant-bound context it is given. The webinar and stationary-events
// packages are not ported, so the guard on the missing tables is what makes
// the command a no-op here (deviation 60).

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// RecreateViewsCommand is the Go port of RecreateViewsCommand:
// `ulams:db:recreate-views`.
type RecreateViewsCommand struct{}

func (*RecreateViewsCommand) Name() string { return "ulams:db:recreate-views" }

func (*RecreateViewsCommand) Description() string {
	return "Recreate the searchable_events SQL view with the current model class names"
}

// Run recreates the view. The PHP handle: the missing-tables guard, the
// class names with the MySQL backslash escaping, the DROP and CREATE
// statements and the success line.
func (*RecreateViewsCommand) Run(ctx context.Context, c *console.Console) error {
	webinarColumns, err := schema.HasColumns(ctx, "webinars", "yt_id", "yt_stream_key", "yt_stream_url", "active_from", "active_to", "status")
	if err != nil {
		return err
	}
	stationaryColumns, err := schema.HasColumns(ctx, "stationary_events", "started_at", "finished_at")
	if err != nil {
		return err
	}
	if !webinarColumns || !stationaryColumns {
		c.Line("webinars or stationary_events missing; nothing to recreate.")

		return nil
	}

	// The class names stay PHP class-name strings: the view's type columns
	// carry them as data, and the webinar and stationary-events packages are
	// not ported, so there is nothing to import.
	webinar := `\App\Models\Webinar`
	stationary := `\App\Models\StationaryEvent`

	// The PHP command escapes the backslashes on a MySQL connection, where
	// the backslash is the escape character inside string literals; the Go
	// application registers only the PostgreSQL driver, so the branch is
	// dormant (deviation 60).
	if db.From(ctx).Dialect() == db.MySQL {
		webinar = strings.ReplaceAll(webinar, `\`, `\\`)
		stationary = strings.ReplaceAll(stationary, `\`, `\\`)
	}

	// same definition as database/migrations/2022_05_06_122322_update_searchable_event_view.php
	query := fmt.Sprintf(`SELECT webinars.id as event_id,
                '%s' as event_type,
                webinars.active_from as start_date,
                webinars.active_to as end_date,
                created_at
                FROM webinars
                WHERE status='published' AND (yt_id IS NOT NULL AND yt_stream_key IS NOT NULL AND yt_stream_url IS NOT NULL)
                UNION
                SELECT
                stationary_events.id as event_id,
                '%s' as event_class,
                stationary_events.started_at as start_date,
                stationary_events.finished_at as end_date,
                created_at
                FROM stationary_events
                ORDER BY created_at desc`, webinar, stationary)

	if _, err := db.Exec(ctx, "DROP VIEW IF EXISTS searchable_events"); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, "CREATE VIEW searchable_events AS "+query); err != nil {
		return err
	}
	c.Line("searchable_events recreated.")

	return nil
}