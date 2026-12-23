package settings

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/web"
)

// The service holds the package's queries and writes, the way the PHP
// packages keep their services behind their handlers
// (api/packages/settings/src/Services/SettingsService.php): handlers
// validate and authorize, the service touches the database, handlers shape
// the response. Every function takes the context the caller carries, so its
// queries run on the tenant's database — the service never chooses a
// connection.
//
// The PHP SettingsService does not use the SettingsRepository: it queries
// the Setting model directly, and the repository serves the admin
// controller's find/update/delete/findOrCreate calls. The Go port keeps
// that split — the functions below query directly and the repository
// (repository.go) carries the admin CRUD — because the PHP split is the
// behaviour the handlers were written against. See
// port/packages/settings/deviations.md.

// PublicList is the Go port of SettingsService::publicList: the settings
// that are public and enumerable, ordered by the sort column. The public
// GET api/settings endpoint answers it.
func PublicList(ctx context.Context) ([]Setting, error) {
	return model.Query[Setting]().
		WhereEq("public", true).
		WhereEq("enumerable", true).
		OrderBy("sort").
		Get(ctx)
}

// Find is the Go port of SettingsService::find: the setting with the given
// group and key, or the *db.NotFoundError when none matches — web.Fail
// renders it as the 404 the PHP firstOrFail throws. A non-nil public adds
// the public-flag condition the way the PHP $public parameter does; the
// public GET api/settings/{group}/{key} endpoint passes true.
func Find(ctx context.Context, group, key string, public *bool) (Setting, error) {
	query := model.Query[Setting]().
		WhereEq("group", group).
		WhereEq("key", key)
	if public != nil {
		query = query.WhereEq("public", *public)
	}

	return query.First(ctx)
}

// SearchAndPaginate is the Go port of SettingsService::searchAndPaginate:
// the settings the search filters match, paginated when perPage is positive
// and the full list otherwise. The search map carries the optional group and
// key query parameters of the admin GET api/settings endpoint; an empty
// value filters nothing, the way the PHP Arr::get truthiness check does.
//
// The PHP paginate($perPage) reads the page number from the current
// request. The Go port reads it the same way when the context is the
// *web.Request the handler carries (the request is a context.Context): the
// page number comes from the request's page query parameter. A context that
// is not a request (a test, a command) paginates the first page. The answer
// is a *pagination.Paginator[Setting] when paginated and a []Setting
// otherwise; the handler type-switches it and answers the pagination or the
// plain envelope accordingly. See port/packages/settings/deviations.md.
func SearchAndPaginate(ctx context.Context, search map[string]string, perPage int) (any, error) {
	query := model.Query[Setting]()
	if group := search["group"]; group != "" {
		query = query.WhereEq("group", group)
	}
	if key := search["key"]; key != "" {
		query = query.WhereEq("key", key)
	}

	if perPage <= 0 {
		return query.Get(ctx)
	}

	page := pagination.Page{Number: 1, Size: perPage}
	if request, ok := ctx.(*web.Request); ok {
		page = request.Page(perPage)
	}

	return query.Paginate(ctx, page)
}

// Groups is the Go port of SettingsService::groups: the distinct group
// values of the settings table (select group, distinct, pluck group). The
// admin GET api/settings/groups endpoint answers it.
func Groups(ctx context.Context) ([]string, error) {
	return model.Query[Setting]().
		Distinct().
		Pluck[string](ctx, "group")
}

// Put is the Go port of SettingsService::put: it updates the setting with
// the given group and key or creates it when none exists (updateOrCreate),
// writing the value, the type and the public flag, with enumerable always
// true. The defaults type=text and public=true match the PHP signature's
// defaults; the admin theme logo endpoint calls it with type image. The
// sort column is left alone, the way the PHP updateOrCreate leaves it: a
// created row takes the column default 0 and an updated row keeps its sort.
func Put(ctx context.Context, group, key, value string, typ SettingType, public bool) (Setting, error) {
	setting, _, err := model.UpdateOrCreate[Setting](ctx,
		db.Values{"group": group, "key": key},
		db.Values{"value": value, "type": typ, "public": public, "enumerable": true},
	)

	return setting, err
}