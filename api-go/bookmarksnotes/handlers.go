package bookmarksnotes

import (
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/contracts"
	"app/core"
	"app/models"
	"app/permissions"
)

// The handlers are the Go counterpart of BookmarkController
// (api/packages/bookmarks_notes/src/Http/Controllers/BookmarkController.php):
// the four learner endpoints (the admin endpoints of AdminBookmarkController
// are in the admin section below). The policy checks the PHP BookmarkPolicy
// carries ride on the routes as permissions.Require middleware (the -own
// permissions), and the owner check (isOwner) is a handler-level 403 with
// the body a denied PHP policy answers. The handlers validate their input,
// call the service and shape the response through the compat envelopes and
// the dedicated response structs below.

// bookmarkResponse is the JSON shape of a bookmark: BookmarkResource::toArray
// returns id, value, user (UserResource), bookmarkable, bookmarkable_id and
// bookmarkable_type — no timestamps.
type bookmarkResponse struct {
	ID               int64          `json:"id"`
	Value            *string        `json:"value"`
	User             userResponse   `json:"user"`
	Bookmarkable     *topicResponse `json:"bookmarkable"`
	BookmarkableID   int64          `json:"bookmarkable_id"`
	BookmarkableType string         `json:"bookmarkable_type"`
}

// userResponse is the JSON shape of a bookmark's owner: UserResource::toArray
// returns id, first_name and last_name.
type userResponse struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

// topicResponse is the JSON shape of a topic bookmark's nested object:
// TopicResource::toArray returns id, title, type, lesson_id, course_id and
// course_title.
type topicResponse struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	LessonID    *int64 `json:"lesson_id"`
	CourseID    *int64 `json:"course_id"`
	CourseTitle string `json:"course_title"`
}

// newBookmarkResponse shapes a bookmark for the API the way
// BookmarkResource::toArray does: the six resource fields, no timestamps.
// The bookmarkable_type shows the class name behind the stored morph alias
// (core.ClassOf), the way the PHP MorphType cast resolves the alias on read.
// The user is the owner the caller passes — the current user for the create
// and update answers, the eager-loaded relation for the list. The
// bookmarkable is the nested topic when the bookmark points at a topic and
// the courses contract can render it, and null otherwise.
func newBookmarkResponse(r *web.Request, bookmark Bookmark, user *models.User) bookmarkResponse {
	resp := bookmarkResponse{
		ID:               bookmark.ID,
		Value:            bookmark.Value,
		BookmarkableID:   bookmark.BookmarkableID,
		BookmarkableType: core.ClassOf(bookmark.BookmarkableType),
	}
	if user != nil {
		resp.User = userResponse{ID: user.ID, FirstName: user.FirstName, LastName: user.LastName}
	}
	if topic, ok := topicFor(r, bookmark); ok {
		resp.Bookmarkable = &topic
	}

	return resp
}

// topicFor renders the nested topic object for a topic bookmark, the way
// BookmarkResource builds the TopicResource. The PHP checks for a Resource
// class by convention (a <Basename>Resource class next to the bookmarkable);
// the Go handler switches on the morph alias instead: only a topic bookmark
// renders a nested object, and it reads the topic through the courses
// contract. A missing provider (the courses package is not ported yet) or a
// not-found error renders null, the way the PHP renders null when the
// relation or the resource class is absent.
func topicFor(r *web.Request, bookmark Bookmark) (topicResponse, bool) {
	if core.Canonical(bookmark.BookmarkableType) != "topic" {
		return topicResponse{}, false
	}

	courses, err := contracts.Use[contracts.Courses](r)
	if err != nil {
		return topicResponse{}, false
	}

	topic, err := courses.TopicData(r, bookmark.BookmarkableID)
	if err != nil {
		return topicResponse{}, false
	}

	return topicResponse{
		ID:          topic.ID,
		Title:       topic.Title,
		Type:        topic.TopicableType,
		LessonID:    topic.LessonID,
		CourseID:    topic.CourseID,
		CourseTitle: topic.CourseTitle,
	}, true
}

// unauthorized answers the 403 a denied PHP policy answers: the exception
// handler renders the AccessDeniedHttpException as
// {"error": "This action is unauthorized."} with a 403.
func unauthorized() *web.Response {
	return web.JSON(map[string]string{"error": "This action is unauthorized."}).
		WithStatus(http.StatusForbidden)
}

// CreateBookmark is the input CreateBookmarkRequest validates into: the
// create body. The submitted user_id is ignored — the DTO defaults it to the
// authenticated user, and the handler passes the current user's id to the
// service.
type CreateBookmark struct {
	Value            *string `json:"value"`
	BookmarkableType string  `json:"bookmarkable_type"`
	BookmarkableID   int64   `json:"bookmarkable_id"`
}

// Rules validates the input the way CreateBookmarkRequest::rules does: value
// a nullable string (no rule — the binder answers a non-string and a null
// both pass), bookmarkable_id a required integer and bookmarkable_type a
// required string. The integer and string types are the field types the
// binder enforces; the required rule catches a null or a missing value.
func (f *CreateBookmark) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.BookmarkableID, rule.Required),
		rule.Field(&f.BookmarkableType, rule.Required),
	)
}

// UpdateBookmark is the input UpdateBookmarkRequest validates into: the
// update body. It carries the same fields and rules as the create; the
// update resets user_id to the current user (the DTO defaults it to
// auth()->id() and the request does not validate user_id).
type UpdateBookmark struct {
	Value            *string `json:"value"`
	BookmarkableType string  `json:"bookmarkable_type"`
	BookmarkableID   int64   `json:"bookmarkable_id"`
}

// Rules validates the input the way UpdateBookmarkRequest::rules does: the
// same rules as the create.
func (f *UpdateBookmark) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.BookmarkableID, rule.Required),
		rule.Field(&f.BookmarkableType, rule.Required),
	)
}

// DeleteBookmark is the input DeleteBookmarkRequest validates into. The PHP
// request carries no rules (it inherits BookmarkRequest's empty rules), so
// this struct has none either; it exists so the delete handler runs the same
// validation step the PHP FormRequest does.
type DeleteBookmark struct{}

// Rules validates the input the way DeleteBookmarkRequest does: no rules.
func (f *DeleteBookmark) Rules() validation.Rules {
	return validation.For(f)
}

// ListBookmarks is the input ListBookmarkRequest validates into: the list's
// query parameters. The PHP request carries no rules (rules() returns an
// empty array), so this struct has none either; the service applies the
// defaults and the order allow-list.
type ListBookmarks struct {
	OrderBy          string  `json:"order_by"`
	Order            string  `json:"order"`
	Page             int     `json:"page"`
	PerPage          int     `json:"per_page"`
	HasValue         *bool   `json:"has_value"`
	BookmarkableID   *int64  `json:"bookmarkable_id"`
	BookmarkableType string  `json:"bookmarkable_type"`
	BookmarkableIDs  []int64 `json:"bookmarkable_ids"`
	UserID           *int64  `json:"user_id"`
	// Skip is the skip parameter the PHP PageDto computes; it is dead code
	// in this flow (the service paginates by page), so the handler does not
	// read it (deviation 9).
	Skip *int64 `json:"skip"`
}

// Rules validates the input the way ListBookmarkRequest does: no rules.
func (f *ListBookmarks) Rules() validation.Rules {
	return validation.For(f)
}

// Create answers POST /api/bookmarks, the way BookmarkController::create
// does: the authenticated user is the owner (the submitted user_id is
// ignored), and the answer carries the 201 the PHP sendResponseForResource
// uses for a created resource.
func Create(r *web.Request) *web.Response {
	form, err := r.Validate[CreateBookmark]()
	if err != nil {
		return web.Fail(err)
	}

	user := models.CurrentUser(r)

	bookmark, err := StoreBookmark(r, user.ID, form.Value, form.BookmarkableType, form.BookmarkableID)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newBookmarkResponse(r, bookmark, user), "Bookmark created successfully").
		WithStatus(compat.StatusCreated)
}

// Update answers PATCH /api/bookmarks/{id}, the way BookmarkController::update
// does. The PHP request's authorize() runs Bookmark::findOrFail before the
// Gate, so a missing id answers 404; the handler keeps that order — it loads
// the row first (404 when missing) and then checks the owner (403 when the
// user is not the owner). The update resets user_id to the current user.
func Update(r *web.Request) *web.Response {
	bookmark, err := model.FromRoute[Bookmark](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	user := models.CurrentUser(r)
	if bookmark.UserID != user.ID {
		return unauthorized()
	}

	form, err := r.Validate[UpdateBookmark]()
	if err != nil {
		return web.Fail(err)
	}

	updated, err := ModifyBookmark(r, bookmark.ID, user.ID, form.Value, form.BookmarkableType, form.BookmarkableID)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newBookmarkResponse(r, updated, user), "Bookmark updated successfully")
}

// Delete answers DELETE /api/bookmarks/{id}, the way
// BookmarkController::delete does. The PHP request's authorize() runs
// findOrFail before the Gate, so a missing id answers 404; the handler loads
// the row first and then checks the owner. The answer leaves the data key
// out for the null it carries.
func Delete(r *web.Request) *web.Response {
	bookmark, err := model.FromRoute[Bookmark](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	user := models.CurrentUser(r)
	if bookmark.UserID != user.ID {
		return unauthorized()
	}

	if _, err := r.Validate[DeleteBookmark](); err != nil {
		return web.Fail(err)
	}

	if err := RemoveBookmark(r, bookmark.ID); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, "Bookmark deleted successfully")
}

// List answers GET /api/bookmarks, the way BookmarkController::findAll does:
// the list is scoped to the current user (ListUserBookmarks), so the user_id
// query filter is ignored — the PHP CriteriaDto applies it only when the
// user can bookmark_list and cannot bookmark_list-own, and the route requires
// bookmark_list-own, so the condition is false for every learner. The
// criteria, the ordering and the pagination ride on the query parameters;
// the service applies the defaults and the order allow-list.
func List(r *web.Request) *web.Response {
	filters, err := r.Query[ListBookmarks]()
	if err != nil {
		return web.Fail(err)
	}

	criteria := BookmarkCriteria{
		HasValue:         filters.HasValue,
		BookmarkableType: filters.BookmarkableType,
	}
	// The PHP CriteriaDto applies a filter on truthiness: a bookmarkable_id
	// of 0 or an empty bookmarkable_ids applies no filter. The handler keeps
	// that truthiness at the boundary (deviation 12).
	if filters.BookmarkableID != nil && *filters.BookmarkableID != 0 {
		criteria.BookmarkableID = filters.BookmarkableID
	}
	if len(filters.BookmarkableIDs) > 0 {
		criteria.BookmarkableIDs = filters.BookmarkableIDs
	}

	paginator, err := ListUserBookmarks(r, models.CurrentUser(r).ID, criteria,
		pagination.Page{Number: filters.Page, Size: filters.PerPage},
		BookmarkOrder{Column: filters.OrderBy, Direction: filters.Order})
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, paginator.Map(func(b Bookmark) bookmarkResponse {
		return newBookmarkResponse(r, b, b.User)
	}), "Bookmarks fetched successfully")
}

// ---------------------------------------------------------------------------
// Admin endpoints (AdminBookmarkController, task 100304)
// ---------------------------------------------------------------------------

// The admin handlers are the Go counterpart of AdminBookmarkController
// (api/packages/bookmarks_notes/src/Http/Controllers/AdminBookmarkController.php):
// the four admin endpoints. The admin permission checks (bookmark_create,
// bookmark_update, bookmark_delete, bookmark_list) ride on the routes as
// permissions.Require middleware. The admin update and delete policies do not
// check ownership (unlike the learner policies), so the handlers carry no
// owner check. The admin sets the owner: user_id is required and names the
// student the bookmark belongs to.

// AdminCreateBookmark is the input AdminCreateBookmarkRequest validates into:
// the admin create body. Unlike the learner create (CreateBookmark), the
// admin sets the owner — user_id is required and names the student the
// bookmark belongs to.
type AdminCreateBookmark struct {
	Value            *string `json:"value"`
	BookmarkableType string  `json:"bookmarkable_type"`
	BookmarkableID   int64   `json:"bookmarkable_id"`
	UserID           int64   `json:"user_id"`
}

// Rules validates the input the way AdminCreateBookmarkRequest::rules does:
// value a nullable string (no rule — the binder answers a non-string and a
// null both pass), bookmarkable_id a required integer, bookmarkable_type a
// required string and user_id a required integer that exists in the users
// table (exists:users,id). The integer and string types are the field types
// the binder enforces; the required rule catches a null or a missing value.
func (f *AdminCreateBookmark) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.BookmarkableID, rule.Required),
		rule.Field(&f.BookmarkableType, rule.Required),
		rule.Field(&f.UserID, rule.Required, rule.Exists("users", "id")),
	)
}

// AdminUpdateBookmark is the input AdminUpdateBookmarkRequest validates into:
// the admin update body. It carries the same fields and rules as the admin
// create; the admin can reassign user_id to another student.
type AdminUpdateBookmark struct {
	Value            *string `json:"value"`
	BookmarkableType string  `json:"bookmarkable_type"`
	BookmarkableID   int64   `json:"bookmarkable_id"`
	UserID           int64   `json:"user_id"`
}

// Rules validates the input the way AdminUpdateBookmarkRequest::rules does:
// the same rules as the admin create (including user_id required).
func (f *AdminUpdateBookmark) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.BookmarkableID, rule.Required),
		rule.Field(&f.BookmarkableType, rule.Required),
		rule.Field(&f.UserID, rule.Required, rule.Exists("users", "id")),
	)
}

// AdminDeleteBookmark is the input AdminDeleteBookmarkRequest validates into.
// The PHP request carries no rules (it inherits BookmarkRequest's empty
// rules), so this struct has none either; it exists so the delete handler
// runs the same validation step the PHP FormRequest does.
type AdminDeleteBookmark struct{}

// Rules validates the input the way AdminDeleteBookmarkRequest does: no rules.
func (f *AdminDeleteBookmark) Rules() validation.Rules {
	return validation.For(f)
}

// AdminListBookmark is the input AdminListBookmarkRequest validates into: the
// admin list's query parameters. The PHP request carries no rules (rules()
// returns an empty array), so this struct has none either; the service
// applies the defaults and the order allow-list.
type AdminListBookmark struct {
	OrderBy          string  `json:"order_by"`
	Order            string  `json:"order"`
	Page             int     `json:"page"`
	PerPage          int     `json:"per_page"`
	HasValue         *bool   `json:"has_value"`
	BookmarkableID   *int64  `json:"bookmarkable_id"`
	BookmarkableType string  `json:"bookmarkable_type"`
	BookmarkableIDs  []int64 `json:"bookmarkable_ids"`
	UserID           *int64  `json:"user_id"`
	// Skip is the skip parameter the PHP PageDto computes; it is dead code in
	// this flow (the service paginates by page), so the handler does not read
	// it (deviation 9).
	Skip *int64 `json:"skip"`
}

// Rules validates the input the way AdminListBookmarkRequest does: no rules.
func (f *AdminListBookmark) Rules() validation.Rules {
	return validation.For(f)
}

// AdminCreate answers POST /api/admin/bookmarks, the way
// AdminBookmarkController::create does: the admin sets the owner (user_id is
// required and names the student), and the answer carries the 201 the PHP
// sendResponseForResource uses for a created resource. The response renders
// the owner (the student), the way BookmarkResource renders the bookmark's
// user relation.
func AdminCreate(r *web.Request) *web.Response {
	form, err := r.Validate[AdminCreateBookmark]()
	if err != nil {
		return web.Fail(err)
	}

	bookmark, err := StoreBookmark(r, form.UserID, form.Value, form.BookmarkableType, form.BookmarkableID)
	if err != nil {
		return web.Fail(err)
	}

	owner, err := model.Find[models.User](r, form.UserID)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newBookmarkResponse(r, bookmark, &owner), "Bookmark created successfully").
		WithStatus(compat.StatusCreated)
}

// AdminUpdate answers PATCH /api/admin/bookmarks/{id}, the way
// AdminBookmarkController::update does. The PHP request's authorize() runs
// Bookmark::findOrFail before the Gate, so a missing id answers 404; the
// handler keeps that order — it loads the row first (404 when missing) and
// then validates. The admin update policy does not check ownership, so there
// is no owner check. The admin can reassign user_id to another student; the
// response renders the new owner.
func AdminUpdate(r *web.Request) *web.Response {
	bookmark, err := model.FromRoute[Bookmark](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[AdminUpdateBookmark]()
	if err != nil {
		return web.Fail(err)
	}

	updated, err := ModifyBookmark(r, bookmark.ID, form.UserID, form.Value, form.BookmarkableType, form.BookmarkableID)
	if err != nil {
		return web.Fail(err)
	}

	owner, err := model.Find[models.User](r, form.UserID)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newBookmarkResponse(r, updated, &owner), "Bookmark updated successfully")
}

// AdminDelete answers DELETE /api/admin/bookmarks/{id}, the way
// AdminBookmarkController::delete does. The PHP request's authorize() runs
// findOrFail before the Gate, so a missing id answers 404; the handler loads
// the row first. The admin delete policy does not check ownership, so an
// admin can delete any bookmark. The answer leaves the data key out for the
// null it carries.
func AdminDelete(r *web.Request) *web.Response {
	bookmark, err := model.FromRoute[Bookmark](r, "id")
	if err != nil {
		return web.Fail(err)
	}

	if _, err := r.Validate[AdminDeleteBookmark](); err != nil {
		return web.Fail(err)
	}

	if err := RemoveBookmark(r, bookmark.ID); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, "Bookmark deleted successfully")
}

// AdminList answers GET /api/admin/bookmarks, the way
// AdminBookmarkController::findAll does: the list carries every bookmark of
// the tenant (ListAllBookmarks), not just the current user's. The user_id
// query filter applies when the user can bookmark_list and cannot
// bookmark_list-own (the PHP CriteriaDto checks this); the handler checks the
// same through the permissions package and passes the id to the service only
// when allowed.
func AdminList(r *web.Request) *web.Response {
	filters, err := r.Query[AdminListBookmark]()
	if err != nil {
		return web.Fail(err)
	}

	user := models.CurrentUser(r)

	criteria := BookmarkCriteria{
		HasValue:         filters.HasValue,
		BookmarkableType: filters.BookmarkableType,
	}
	// The PHP CriteriaDto applies a filter on truthiness: a bookmarkable_id
	// of 0 or an empty bookmarkable_ids applies no filter. The handler keeps
	// that truthiness at the boundary (deviation 12).
	if filters.BookmarkableID != nil && *filters.BookmarkableID != 0 {
		criteria.BookmarkableID = filters.BookmarkableID
	}
	if len(filters.BookmarkableIDs) > 0 {
		criteria.BookmarkableIDs = filters.BookmarkableIDs
	}

	// The user_id filter applies when the user can bookmark_list and cannot
	// bookmark_list-own (the PHP CriteriaDto's condition). The route already
	// requires bookmark_list, so the first check is redundant in practice; it
	// is kept for parity with the PHP condition.
	canList, err := permissions.Can(r, user, PermissionList)
	if err != nil {
		return web.Fail(err)
	}
	canListOwn, err := permissions.Can(r, user, PermissionListOwn)
	if err != nil {
		return web.Fail(err)
	}
	if canList && !canListOwn && filters.UserID != nil && *filters.UserID != 0 {
		criteria.UserID = filters.UserID
	}

	paginator, err := ListAllBookmarks(r, criteria,
		pagination.Page{Number: filters.Page, Size: filters.PerPage},
		BookmarkOrder{Column: filters.OrderBy, Direction: filters.Order})
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, paginator.Map(func(b Bookmark) bookmarkResponse {
		return newBookmarkResponse(r, b, b.User)
	}), "Bookmarks fetched successfully")
}
