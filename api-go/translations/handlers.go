package translations

import (
	"net/url"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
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

// CreateLanguageLine is the input Store validates into, the Go counterpart
// of the PHP CreateLanguageLineRequest: the group and key are required text,
// the key must stay unique within its group, the text is a non-empty object
// of locale-to-translation strings, and public is an optional boolean. The
// Go field types enforce the string and boolean shapes, so only the
// required, size and uniqueness rules remain.
type CreateLanguageLine struct {
	Group  string            `json:"group"`
	Key    string            `json:"key"`
	Text   map[string]string `json:"text"`
	Public bool              `json:"public"`
}

// Rules validates the input the way the PHP CreateLanguageLineRequest does:
// group required text max 255; key required text max 255 unique within the
// group (the PHP unique:language_lines,key,NULL,id,group,<group> rule, which
// model.Unique expresses as a Where on the group column); text required with
// at least one entry, each entry a string max 255 (the PHP text.* rule).
func (f *CreateLanguageLine) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Group, rule.Required, rule.Max(255)),
		rule.Field(&f.Key, rule.Required, rule.Max(255), model.Unique[LanguageLine]("key").Where("group", f.Group)),
		rule.Field(&f.Text, rule.Required, rule.Min(1), rule.Each(rule.Required, rule.Max(255))),
	)
}

// Store creates a language line and answers the 201 the PHP
// sendResponseForResource uses for a wasRecentlyCreated model, the port of
// TranslationAdminApiController::store.
func Store(r *web.Request) *web.Response {
	form, err := r.Validate[CreateLanguageLine]()
	if err != nil {
		return web.Fail(err)
	}

	line, err := Create(r, LanguageLineInput{
		Group:  form.Group,
		Key:    form.Key,
		Text:   form.Text,
		Public: form.Public,
	})
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(line, "Language line saved successfully").WithStatus(compat.StatusCreated)
}

// UpdateLanguageLine is the input Update validates into, the Go counterpart
// of the PHP UpdateLanguageLineRequest: every field is sometimes, so a field
// the request leaves out keeps the row's current value.
type UpdateLanguageLine struct {
	Group  validation.Sometimes[string]            `json:"group"`
	Key    validation.Sometimes[string]            `json:"key"`
	Text   validation.Sometimes[map[string]string] `json:"text"`
	Public validation.Sometimes[bool]              `json:"public"`
}

// Rules validates the input the way the PHP UpdateLanguageLineRequest does:
// every field is sometimes — a field the request leaves out keeps the row's
// current value — and the key must stay unique within its group, excluding
// the row being updated (the PHP unique:language_lines,key,<id>,id,group,
// <group> rule). The group the uniqueness check uses is the request's group;
// when the request carries none, the PHP rule compares against an empty
// group value, which matches no row, so the check passes the same way here.
func (f *UpdateLanguageLine) Rules(r *web.Request) (validation.Rules, error) {
	id, err := r.PathInt("id")
	if err != nil {
		return validation.Rules{}, err
	}

	return validation.For(f,
		rule.Field(&f.Group, rule.Max(255)),
		rule.Field(&f.Key, rule.Max(255), model.Unique[LanguageLine]("key").Where("group", f.Group.Value).Ignore(id)),
		rule.Field(&f.Text, rule.Min(1), rule.Each(rule.Max(255))),
	), nil
}

// Update changes a language line, the port of
// TranslationAdminApiController::update: the PHP request loads the row
// (findOrFail, a 404 when missing) and the service writes the validated
// fields. Every field is sometimes, so the handler merges the fields the
// request carries over the row's current values; the service writes only the
// columns that differ, the way the PHP repository writes the dirty
// attributes.
func Update(r *web.Request) *web.Response {
	form, err := r.Validate[UpdateLanguageLine]()
	if err != nil {
		return web.Fail(err)
	}

	line, err := model.FromRoute[LanguageLine](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	input := LanguageLineInput{
		Group:  line.Group,
		Key:    line.Key,
		Text:   line.Text.V,
		Public: line.Public,
	}
	if form.Group.Present {
		input.Group = form.Group.Value
	}
	if form.Key.Present {
		input.Key = form.Key.Value
	}
	if form.Text.Present {
		input.Text = form.Text.Value
	}
	if form.Public.Present {
		input.Public = form.Public.Value
	}

	if err := UpdateLine(r, &line, input); err != nil {
		return web.Fail(err)
	}

	return compat.OK(line, "Language line updated successfully")
}

// Destroy deletes a language line, the port of
// TranslationAdminApiController::delete: the PHP request loads the row
// (findOrFail, a 404 when missing) and the controller answers the sendError
// envelope when the service deleted nothing. The Go Delete service reports
// whether a row was deleted; the handler answers the 404 compat.Error when
// it is false.
func Destroy(r *web.Request) *web.Response {
	line, err := model.FromRoute[LanguageLine](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	deleted, err := Delete(r, &line)
	if err != nil {
		return web.Fail(err)
	}

	if !deleted {
		return compat.Error(404, "Error while deleting a language line", nil)
	}

	return compat.OK(nil, "Language line deleted successfully")
}

// RetrieveTranslation is the input the Translate handler validates into, the
// Go counterpart of the PHP RetrieveTranslationRequest: the key is required
// text, and the replace is an optional object of replacement pairs the PHP
// __($key, $replace) call feeds into str_replace.
type RetrieveTranslation struct {
	Key     string                                  `json:"key"`
	Replace validation.Sometimes[map[string]string] `json:"replace"`
}

// Rules validates the input the way the PHP RetrieveTranslationRequest does:
// the key is required text and the replace is a sometimes array. The Go field
// types enforce the string and object shapes, so only the required rule
// remains.
func (f *RetrieveTranslation) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Key, rule.Required, rule.String),
	)
}

// Translate resolves a translation key, the port of
// TranslationAdminApiController::translate: the PHP retrieve endpoint sits in
// the admin group behind auth:api but carries no permission check —
// RetrieveTranslationRequest::authorize() defaults to true — so the route
// requires the bearer token and nothing else. The handler validates the key,
// resolves it through the Retrieve service, which merges the converted
// language files with the tenant's database translations, and answers the
// RetrieveTranslationResource collection ({key, value} per item) under
// compat.OK.
func Translate(r *web.Request) *web.Response {
	form, err := r.Validate[RetrieveTranslation]()
	if err != nil {
		return web.Fail(err)
	}

	var replace map[string]string
	if form.Replace.Present {
		replace = form.Replace.Value
	}

	translations, err := Retrieve(r, form.Key, replace)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(translations, "Retrieve translation successfully")
}

// publicLanguageLine is the public shape of a language line, the port of the
// PHP LanguageLineResource: id, group, key and text only. The LanguageLine
// model's json tags carry public and the timestamps, so the handler drops
// them for the public list.
type publicLanguageLine struct {
	ID    int64                      `json:"id"`
	Group string                     `json:"group"`
	Key   string                     `json:"key"`
	Text  db.JSON[map[string]string] `json:"text"`
}

// toPublic drops the fields the PHP LanguageLineResource leaves out.
func (l LanguageLine) toPublic() publicLanguageLine {
	return publicLanguageLine{ID: l.ID, Group: l.Group, Key: l.Key, Text: l.Text}
}

// queryFilter collects the values of a query parameter the way PHP's
// $request->get does: the bracketed spelling (key[]=k1&key[]=k2) carries the
// values under "key[]" and the bare spelling (key=k1) under "key"; the port
// reads both, so a bare value acts as a single-element whereIn filter the way
// the PHP InCriterion carries it.
func queryFilter(values url.Values, name string) []string {
	filter := make([]string, 0, len(values[name])+len(values[name+"[]"]))
	filter = append(filter, values[name]...)
	filter = append(filter, values[name+"[]"]...)

	return filter
}

// PublicIndex lists the tenant's public language lines, the port of
// TranslationApiController::index: the route carries no middleware at all —
// PublicListLanguageLineRequest::authorize() returns true — the global
// Identify middleware still resolves the tenant from the host. The criteria
// always force public = true (the PHP EqualCriterion), so a public query
// parameter cannot widen the list; group and key become whereIn filters when
// present. A per_page of zero or less answers the whole collection under
// compat.OK, the way the PHP controller answers a Collection; a positive
// per_page answers one page under the sendResponseWithMeta envelope
// compat.Paginated builds. Each item is the LanguageLineResource shape
// {id, group, key, text}.
func PublicIndex(r *web.Request) *web.Response {
	values := r.URL.Query()

	orderBy, order := compat.Order(r, sortableColumns, DefaultSort, DefaultSortDirection)
	perPage := compat.PerPage(r, PerPage)

	query := PublicList(r, queryFilter(values, "key"), queryFilter(values, "group"), orderBy, order, perPage)

	if perPage <= 0 {
		lines, err := query.Get(r)
		if err != nil {
			return web.Fail(err)
		}

		items := make([]publicLanguageLine, 0, len(lines))
		for _, line := range lines {
			items = append(items, line.toPublic())
		}

		return compat.OK(items, "Language lines retrieved successfully")
	}

	paginator, err := query.Paginate(r, r.Page(perPage))
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, paginator.Map(LanguageLine.toPublic), "Language lines retrieved successfully")
}
