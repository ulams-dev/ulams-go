package pages

import (
	"net/http"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/contracts"
	"app/models"
)

// The handlers are the Go counterpart of PagesAdminApiController and
// PagesApiController (api/packages/pages/src/Http/Controllers/): the five
// admin endpoints and the two public reads. The FormRequests' authorize()
// checks (PagePolicy) ride on the admin routes as permissions.Require
// middleware, which answers the 403 a denied PHP policy answers; the front
// read's active check (the readFront policy) is a handler-level 403 with
// the same body. The handlers validate their input, call the service and
// shape the response through the compat envelopes.

// pageResponse is the JSON shape of a page: PageResource::toArray returns
// exactly id, title, slug, author_id, content and active — no timestamps.
type pageResponse struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Slug     string `json:"slug"`
	AuthorID int64  `json:"author_id"`
	Content  string `json:"content"`
	Active   bool   `json:"active"`
}

// newPageResponse shapes a page for the API the way PageResource::toArray
// does: the six resource fields, no timestamps.
func newPageResponse(page Page) pageResponse {
	return pageResponse{
		ID:       page.ID,
		Title:    page.Title,
		Slug:     page.Slug,
		AuthorID: page.AuthorID,
		Content:  page.Content,
		Active:   page.Active,
	}
}

// PageList is the input PageListingRequest validates into: the admin list's
// query parameters. json tags name the query keys.
type PageList struct {
	Title    *string `json:"title"`
	Slug     *string `json:"slug"`
	AuthorID *int64  `json:"author_id"`
	OrderBy  string  `json:"order_by"`
	Order    string  `json:"order"`
}

// Rules validates the query the way PageListingRequest::rules does: title
// and slug optional strings (the service applies the LIKE), author_id an
// optional integer that exists in the users table, order_by one of the
// sortable columns and order one of ASC/DESC. A blank field skips these
// non-implicit rules, the way the PHP sometimes rule does.
func (f *PageList) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.AuthorID, rule.Exists("users", "id")),
		rule.Field(&f.OrderBy, rule.In("id", "title", "slug", "author_id", "active", "created_at")),
		rule.Field(&f.Order, rule.In("ASC", "DESC")),
	)
}

// PageCreate is the input PageCreateRequest validates into.
type PageCreate struct {
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Content string `json:"content"`
	Active  *bool  `json:"active"`
}

// Rules validates the input the way PageCreateRequest::rules does: slug a
// required string unique in the pages table, title a required string and
// content a required string. active carries no rule (parity); an absent
// active defaults to true, the database column default (see
// port/packages/pages/deviations.md).
func (f *PageCreate) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Slug, rule.Required, rule.Unique("pages", "slug")),
		rule.Field(&f.Title, rule.Required),
		rule.Field(&f.Content, rule.Required),
	)
}

// PageUpdate is the input PageUpdateRequest validates into. The PHP
// controller passes $request->all() to the repository, so any fillable
// field (slug, title, author_id, content, active) in the body is written;
// author_id and active carry no validation rule (parity).
type PageUpdate struct {
	Slug     *string `json:"slug"`
	Title    *string `json:"title"`
	Content  *string `json:"content"`
	AuthorID *int64  `json:"author_id"`
	Active   *bool   `json:"active"`
}

// Rules validates the input the way PageUpdateRequest::rules does: slug an
// optional string unique in the pages table, ignoring the page's own row
// (Rule::unique('pages')->ignore($this->route('id'))), and title and
// content optional strings.
func (f *PageUpdate) Rules(r *web.Request) (validation.Rules, error) {
	id, err := r.PathInt("id")
	if err != nil {
		return validation.Rules{}, err
	}

	return validation.For(f,
		rule.Field(&f.Slug, rule.Unique("pages", "slug").Ignore(id)),
	), nil
}

// AdminList answers GET /api/admin/pages, the way
// PagesAdminApiController::list does: the title and slug query parameters
// filter with LIKE %value%, author_id filters equal, order_by and order
// pick the ORDER BY (an absent order_by means no ORDER BY at all), and the
// answer paginates with the default per-page — PHP's paginate(null)
// ignores per_page, and the page parameter selects the page. The items
// carry the six PageResource fields, no timestamps.
func AdminList(r *web.Request) *web.Response {
	filters, err := r.Query[PageList]()
	if err != nil {
		return web.Fail(err)
	}

	pages, err := ListPages(r, pagination.Page{Number: compat.Page(r), Size: compat.DefaultPerPage},
		filters.Title, filters.Slug, filters.AuthorID, filters.OrderBy, strings.ToLower(filters.Order))
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, pages.Map(newPageResponse), "pages list retrieved successfully")
}

// AdminRead answers GET /api/admin/pages/{id}, the way
// PagesAdminApiController::read does. model.FromRoute answers the 404 when
// the id is missing — the PHP request's authorize() runs findOrFail first.
func AdminRead(r *web.Request) *web.Response {
	page, err := model.FromRoute[Page](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newPageResponse(page), "page fetched successfully")
}

// Create answers POST /api/admin/pages, the way
// PagesAdminApiController::create does: the authenticated user is the
// author, an absent active defaults to true (the database column default;
// PHP passes null to a bool parameter, see deviations), and the answer
// carries the 201 the PHP sendResponseForResource uses for a created
// resource.
func Create(r *web.Request) *web.Response {
	form, err := r.Validate[PageCreate]()
	if err != nil {
		return web.Fail(err)
	}

	active := true
	if form.Active != nil {
		active = *form.Active
	}

	page, err := InsertPage(r, form.Slug, form.Title, form.Content, models.CurrentUser(r).ID, active)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newPageResponse(page), "page created successfully").WithStatus(compat.StatusCreated)
}

// Update answers PATCH /api/admin/pages/{id}, the way
// PagesAdminApiController::update does. The PHP request's authorize() runs
// Page::findOrFail before the Gate and the rules, so a missing id answers
// 404 before a failed validation answers 422; the handler keeps that
// order. Every fillable field in the body is written; the nil pointers of
// fields the request did not send leave their columns alone.
func Update(r *web.Request) *web.Response {
	page, err := model.FromRoute[Page](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[PageUpdate]()
	if err != nil {
		return web.Fail(err)
	}

	updated, err := UpdatePage(r, page.ID, contracts.PageUpdate{
		Slug:     form.Slug,
		Title:    form.Title,
		Content:  form.Content,
		AuthorID: form.AuthorID,
		Active:   form.Active,
	})
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newPageResponse(updated), "page updated successfully")
}

// Destroy answers DELETE /api/admin/pages/{id}, the way
// PagesAdminApiController::delete does. The PHP request's authorize() runs
// findOrFail first, so a missing id answers 404; the service's deletePage
// answers false for a missing row, which the 404 hides. The success
// message "page updated successfully" is the copy-paste bug the PHP
// controller carries, reported as-is (parity), and data is the boolean
// true.
func Destroy(r *web.Request) *web.Response {
	page, err := model.FromRoute[Page](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	deleted, err := DeletePage(r, page.ID)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(deleted, "page updated successfully")
}

// FrontList answers GET /api/pages, the way PagesApiController::list does:
// public, no query rules, every page (the active filter is dropped by the
// service), ordered by id ascending and paginated with the default
// per-page.
func FrontList(r *web.Request) *web.Response {
	pages, err := SearchPages(r, pagination.Page{Number: compat.Page(r), Size: compat.DefaultPerPage})
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, pages.Map(newPageResponse), "pages list retrieved successfully")
}

// FrontRead answers GET /api/pages/{slug}, the way
// PagesApiController::read does. model.FromRoute binds the route's {page:slug}
// parameter by the slug column and answers the 404 when the slug is
// missing — the PHP request's authorize() runs firstOrFail first. The
// readFront policy then requires the page to be active: an inactive page
// answers the 403 a denied PHP policy answers.
func FrontRead(r *web.Request) *web.Response {
	page, err := model.FromRoute[Page](r)
	if err != nil {
		return web.Fail(err)
	}

	if !page.Active {
		return web.JSON(map[string]string{"error": "This action is unauthorized."}).WithStatus(http.StatusForbidden)
	}

	return compat.OK(newPageResponse(page), "page fetched successfully")
}