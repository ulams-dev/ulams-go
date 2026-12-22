package tags

import (
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/core"
)

// The handlers are the Go counterpart of TagsAPIController
// (api/packages/tags/src/Http/Controllers/TagsAPIController.php): the two
// public reads and the four admin endpoints. The FormRequests' authorize()
// checks (TagPolicy) ride on the routes as permissions.Require middleware,
// which runs before the handler's validation the way PHP runs authorize()
// before rules(). The handlers validate their input, call the service and
// shape the response through the compat envelopes.

// tagResponse is the JSON shape of a tag: the PHP model casts
// morphable_type on serialization — the database holds the morph alias, the
// API shows the class name — and the framework has no model casts, so the
// handlers answer this struct built from a Tag with
// MorphableType: core.ClassOf(tag.MorphableType).
type tagResponse struct {
	ID            int64     `json:"id"`
	Title         *string   `json:"title"`
	MorphableType string    `json:"morphable_type"`
	MorphableID   int64     `json:"morphable_id"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// newTagResponse shapes a tag for the API: the morph alias in the column
// becomes the class name the PHP MorphType cast shows.
func newTagResponse(tag Tag) tagResponse {
	return tagResponse{
		ID:            tag.ID,
		Title:         tag.Title,
		MorphableType: core.ClassOf(tag.MorphableType),
		MorphableID:   tag.MorphableID,
		CreatedAt:     tag.CreatedAt,
		UpdatedAt:     tag.UpdatedAt,
	}
}

// titleResponse is the shape the unique endpoints answer: an item carrying
// only the title field, the way PHP's TagRepository::unique returns Tag
// models with only title populated.
type titleResponse struct {
	Title string `json:"title"`
}

// TagInsert is the input TagInsertRequest validates into: the Go
// counterpart of the PHP FormRequest. json tags name the request fields,
// Rules holds the validation.
type TagInsert struct {
	ModelType string     `json:"model_type"`
	ModelID   int64      `json:"model_id"`
	Tags      []TagEntry `json:"tags"`
}

// Rules validates the input the way TagInsertRequest::rules does:
// model_type required string, model_id required integer, tags required
// array. A failed validation makes web.Fail answer the 422 the PHP
// exception handler renders: {"message": ..., "errors": {field: [...]}}.
func (f *TagInsert) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.ModelType, rule.Required, rule.String),
		rule.Field(&f.ModelID, rule.Required, rule.Integer),
		rule.Field(&f.Tags, rule.Required),
	)
}

// TagRemove is the input TagRemoveRequest validates into.
type TagRemove struct {
	Tags []int64 `json:"tags"`
}

// Rules validates the input the way TagRemoveRequest::rules does: tags
// required array.
func (f *TagRemove) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Tags, rule.Required),
	)
}

// Index lists the tenant's tags, the public GET /api/tags. The title query
// parameter is the equality filter (the repository's only searchable
// field); skip and limit are offset and limit, and non-numeric values are
// ignored the way the service's positive-value guard drops them. Ordered by
// id ascending.
func Index(r *web.Request) *web.Response {
	query := r.URL.Query()

	var title *string
	if values := query["title"]; len(values) > 0 {
		title = &values[0]
	}

	skip, _ := strconv.Atoi(query.Get("skip"))
	limit, _ := strconv.Atoi(query.Get("limit"))

	tags, err := ListTags(r, title, skip, limit)
	if err != nil {
		return web.Fail(err)
	}

	answers := make([]tagResponse, 0, len(tags))
	for _, tag := range tags {
		answers = append(answers, newTagResponse(tag))
	}

	return compat.OK(answers, "Tags fetched successfully")
}

// Unique answers the distinct titles of the tenant's tags, the public
// GET /api/tags/unique. PHP's 404 branch for an empty result is
// unreachable (an empty Eloquent collection is truthy), so the endpoint
// always answers 200.
func Unique(r *web.Request) *web.Response {
	titles, err := UniqueTitles(r)
	if err != nil {
		return web.Fail(err)
	}

	answers := make([]titleResponse, 0, len(titles))
	for _, title := range titles {
		answers = append(answers, titleResponse{Title: title})
	}

	return compat.OK(answers, "Tags unique fetched successfully")
}

// UniqueAdmin is the admin GET /api/admin/tags/unique: like Unique, the
// tags_list permission check rides on the route as middleware.
func UniqueAdmin(r *web.Request) *web.Response {
	return Unique(r)
}

// Create stores the tags of the insert request, the admin
// POST /api/admin/tags. It answers 200, not 201 — the PHP controller uses
// sendResponse, not sendResponseForResource. A service error answers the
// 404 sendError the PHP controller's catch-all produces.
func Create(r *web.Request) *web.Response {
	form, err := r.Validate[TagInsert]()
	if err != nil {
		return web.Fail(err)
	}

	created, err := InsertTags(r, form.ModelType, form.ModelID, form.Tags)
	if err != nil {
		return compat.Error(http.StatusNotFound, err.Error(), nil)
	}

	answers := make([]tagResponse, 0, len(created))
	for _, tag := range created {
		answers = append(answers, newTagResponse(tag))
	}

	return compat.OK(answers, "Tag created successfully")
}

// Destroy deletes the tags of the request, the admin DELETE
// /api/admin/tags. When at least one row was deleted the answer carries an
// empty data array, the way PHP answers sendResponse([]); otherwise the
// 404 sendError('Tag not found') the PHP controller answers for a falsy
// delete result.
func Destroy(r *web.Request) *web.Response {
	form, err := r.Validate[TagRemove]()
	if err != nil {
		return web.Fail(err)
	}

	deleted, err := RemoveTags(r, form.Tags)
	if err != nil {
		return web.Fail(err)
	}

	if deleted == 0 {
		return compat.Error(http.StatusNotFound, "Tag not found", nil)
	}

	return compat.OK([]tagResponse{}, "Tags deleted successfully")
}

// Show answers one tag, the admin GET /api/admin/tags/{tag}.
// model.FromRoute answers the 404 when the row is missing — the PHP route
// binding throws first, so the controller's empty($tag) branch is
// unreachable there too.
func Show(r *web.Request) *web.Response {
	tag, err := model.FromRoute[Tag](r, "tag")
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newTagResponse(tag), "Tag fetched successfully")
}
