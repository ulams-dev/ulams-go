package translations

import (
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/compat"
)

// A handler is func(r *web.Request) *web.Response. The request is also a
// context.Context: pass it to every query and service call so the tenant's
// database flows through. Read input, act, respond through compat.

// sortableColumns lists the columns the admin list accepts in order_by. The
// PHP ListLanguageLineRequest carries no validation rules, so OrderDto passes
// order_by through unvalidated and the repository orders by whatever column
// it names; the table's columns are the whitelist compat.Order checks against,
// which accepts every column the PHP endpoint would order by.
var sortableColumns = []string{"id", "group", "key", "text", "public", "created_at", "updated_at"}

// Index lists the tenant's language lines, the port of
// TranslationAdminApiController::index: the search filters the PHP
// $request->except(...) search carries (the repository's $fieldSearchable —
// group, key, public, exact matches), the order criterion the OrderDto
// carries, and the paginate-or-drain switch per_page carries (ConstantEnum's
// default when the request names none). A per_page of zero or less answers
// the whole collection under compat.OK, the way the PHP controller answers a
// Collection; a positive per_page answers one page under the
// sendResponseWithMeta envelope compat.Paginated builds.
func Index(r *web.Request) *web.Response {
	// The PHP search is every query parameter except limit, skip, order and
	// order_by; the repository only ever searches group, key and public with
	// exact matches, so the handler collects those three and leaves the rest
	// to the service.
	values := r.URL.Query()
	search := map[string]string{}
	for _, field := range []string{"group", "key", "public"} {
		if raw, ok := values[field]; ok {
			search[field] = raw[0]
		}
	}

	orderBy, order := compat.Order(r, sortableColumns, DefaultSort, DefaultSortDirection)
	perPage := compat.PerPage(r, PerPage)

	query := List(r, search, orderBy, order)

	if perPage <= 0 {
		lines, err := query.Get(r)
		if err != nil {
			return web.Fail(err)
		}

		return compat.OK(lines, "Language lines retrieved successfully")
	}

	paginator, err := query.Paginate(r, r.Page(perPage))
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, paginator, "Language lines retrieved successfully")
}

// Show answers one language line, the port of
// TranslationAdminApiController::show: the PHP ReadLanguageLineRequest loads
// the row (findOrFail, a 404 when missing) and the controller answers the
// resource without a message. The route binds {id}, so model.FromRoute takes
// the parameter name explicitly; it answers the 404 a missing id raises.
func Show(r *web.Request) *web.Response {
	line, err := model.FromRoute[LanguageLine](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(line, "")
}
