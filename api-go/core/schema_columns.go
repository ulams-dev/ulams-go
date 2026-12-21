package core

import (
	"context"
	"database/sql"
	"sync"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// This file ports Ulams\Core\Support\SchemaColumns
// (api/packages/core/src/Support/SchemaColumns.php): column listings,
// memoised per database and table for the life of the process. Runtime
// schema introspection is a catalogue query each time (a pg_attribute
// lookup on PostgreSQL); list and product endpoints made dozens per request.
//
// The PHP memo is keyed by connection name, database name and table prefix,
// so a php-fpm worker that serves several tenants keeps one entry per tenant
// database. The Go framework exposes no database-name accessor, so the port
// keys the memo by the connection's pool pointer instead: the pool is stable
// across transactions (the transaction wrappers share the database struct),
// and each tenant's connection carries its own pool, so a process that
// serves several tenants keeps one entry per tenant database just the same
// (see port/packages/core/deviations.md). Call Flush after a migration in
// the same process; task 101006 wires the migration listener.
type schemaColumnsKey struct {
	pool  *sql.DB
	table string
}

// schemaColumnsMemo is the Go counterpart of SchemaColumns::$columns.
var schemaColumnsMemo = struct {
	sync.Mutex
	listings map[schemaColumnsKey][]string
}{
	listings: make(map[schemaColumnsKey][]string),
}

// SchemaColumnsListing is the Go port of SchemaColumns::listing: the table's
// column names, memoised per connection and table. The PHP reads the listing
// through the schema builder's getColumnListing; the Go port reads it through
// schema.Columns and keeps the names.
func SchemaColumnsListing(ctx context.Context, table string) ([]string, error) {
	key := schemaColumnsKey{pool: db.From(ctx).Pool(), table: table}

	// Fast path: the memo is read without the lock once it is populated.
	schemaColumnsMemo.Lock()
	listing, ok := schemaColumnsMemo.listings[key]
	schemaColumnsMemo.Unlock()
	if ok {
		return listing, nil
	}

	// Slow path: one reader at a time populates the entry; the others wait
	// and then read the memo.
	schemaColumnsMemo.Lock()
	defer schemaColumnsMemo.Unlock()
	if listing, ok := schemaColumnsMemo.listings[key]; ok {
		return listing, nil
	}

	columns, err := schema.Columns(ctx, table)
	if err != nil {
		return nil, err
	}

	listing = make([]string, 0, len(columns))
	for _, column := range columns {
		listing = append(listing, column.Name)
	}
	schemaColumnsMemo.listings[key] = listing

	return listing, nil
}

// SchemaColumnsHas is the Go port of SchemaColumns::has: whether the table
// carries the column, compared case-insensitively the way the PHP
// strtolower comparison does.
func SchemaColumnsHas(ctx context.Context, table, column string) (bool, error) {
	listing, err := SchemaColumnsListing(ctx, table)
	if err != nil {
		return false, err
	}

	for _, name := range listing {
		if equalFold(name, column) {
			return true, nil
		}
	}

	return false, nil
}

// SchemaColumnsFlush is the Go port of SchemaColumns::flush: it drops every
// memoised listing, the way the PHP empties its static array. A migration in
// the same process must flush before the next listing reads the catalogue.
func SchemaColumnsFlush() {
	schemaColumnsMemo.Lock()
	defer schemaColumnsMemo.Unlock()
	schemaColumnsMemo.listings = make(map[schemaColumnsKey][]string)
}

// equalFold compares two strings without regard to case, the Go counterpart
// of the PHP strtolower pair comparison. strings.EqualFold answers it, but
// the port keeps a local helper so the comparison stays ASCII-identical to
// the PHP strtolower for the column names it reads (ASCII identifiers).
func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}

	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}

	return true
}