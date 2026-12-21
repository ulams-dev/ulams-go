package bookmarksnotes

import (
	"context"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
)

// The service holds the package's queries and writes, the way the PHP
// packages keep their repositories behind their services: handlers validate
// and authorize, the service touches the database, handlers shape the
// response. Every function takes the context the caller carries, so its
// queries run on the tenant's database — the service never chooses a
// connection.
//
// The PHP layering (BookmarkService over BookmarkRepository over the four
// DTOs) collapses into these functions: the DTOs are parameter structs
// (BookmarkCriteria, BookmarkOrder and the framework's pagination.Page),
// the repository methods are the service functions, and the PHP service is
// a thin wrapper that adds nothing (see
// port/packages/bookmarks_notes/deviations.md).

// defaultPerPage is the per-page the PHP PageDto falls back to: it reads
// config('paginate.default.limit', 15) and the config key is unset in the
// PHP application, so the fallback 15 always applies. The Go service
// hardcodes the same default.
const defaultPerPage = 15

// BookmarkCriteria holds the filter parameters the PHP CriteriaDto builds
// from the request query parameters
// (api/packages/bookmarks_notes/src/Dtos/CriteriaDto.php). The handler
// reads the query parameters and decides what to pass; a nil pointer or an
// empty slice means the filter is absent.
type BookmarkCriteria struct {
	// HasValue is the has_value parameter: non-nil applies the
	// NotNullCriterion('value') when true and the IsNullCriterion('value')
	// when false, the way the PHP CriteriaDto does.
	HasValue *bool

	// UserID is the user_id parameter. The PHP CriteriaDto applies it only
	// when the user can(bookmark_list) and cannot(bookmark_list-own); the
	// Go handler checks the same through the permissions package and
	// passes the id here only when allowed.
	UserID *int64

	// BookmarkableType is the bookmarkable_type parameter. The comparison
	// canonicalises a class name to its alias, the way MorphMap::queryValue
	// does for a MorphType-cast column.
	BookmarkableType string

	// BookmarkableID is the bookmarkable_id parameter; it filters only
	// together with BookmarkableType, the way the PHP CriteriaDto does.
	BookmarkableID *int64

	// BookmarkableIDs is the bookmarkable_ids parameter; it filters only
	// together with BookmarkableType, the way the PHP CriteriaDto does.
	BookmarkableIDs []int64
}

// apply adds the criteria to the query, the way the PHP
// BookmarkRepository::applyCriteria does with the criteria the CriteriaDto
// built: the has_value filter, the user_id equality, and the
// bookmarkable_type equality with the bookmarkable_id and bookmarkable_ids
// filters that ride on it. The bookmarkable_type comparison goes through
// canonicalMorphType, the Go counterpart of MorphMap::queryValue, so a
// query carrying a class name matches the rows stored as its alias.
func (c BookmarkCriteria) apply(q *model.Builder[Bookmark]) *model.Builder[Bookmark] {
	if c.HasValue != nil {
		if *c.HasValue {
			q = q.WhereNotNull("value")
		} else {
			q = q.WhereNull("value")
		}
	}

	if c.UserID != nil {
		q = q.WhereEq("user_id", *c.UserID)
	}

	if c.BookmarkableType != "" {
		q = q.WhereEq("bookmarkable_type", canonicalMorphType(c.BookmarkableType))

		if len(c.BookmarkableIDs) > 0 {
			q = q.WhereIn("bookmarkable_id", c.BookmarkableIDs)
		}

		if c.BookmarkableID != nil {
			q = q.WhereEq("bookmarkable_id", *c.BookmarkableID)
		}
	}

	return q
}

// BookmarkOrder holds the ordering parameters the PHP OrderDto reads from
// the request (api/packages/bookmarks_notes/src/Dtos/OrderDto.php): Column
// names the column to order by (order_by) and Direction is "asc" or
// "desc" (order). An empty or unknown column falls back to "id" and
// anything but "asc" to "desc", the PHP defaults.
type BookmarkOrder struct {
	Column    string
	Direction string
}

// orderableColumns are the columns the Bookmark model carries. The
// framework validates an order column against the model's struct and
// panics on a name it does not know, so the service allow-lists them the
// way compat.Order does for the handlers; the PHP OrderDto passes any
// column through and an unknown one fails as a database error.
var orderableColumns = []string{"id", "value", "bookmarkable_type", "bookmarkable_id", "user_id", "created_at", "updated_at"}

// apply adds the order to the query, falling back to the PHP defaults
// (id, desc) for an empty or unknown column and for a direction that is
// not "asc".
func (o BookmarkOrder) apply(q *model.Builder[Bookmark]) *model.Builder[Bookmark] {
	column := o.Column
	if !slices.Contains(orderableColumns, column) {
		column = "id"
	}

	if strings.EqualFold(strings.TrimSpace(o.Direction), "asc") {
		return q.OrderBy(column)
	}

	return q.OrderByDesc(column)
}

// StoreBookmark stores a bookmark of the user with the given id and returns
// it, the way BookmarkService::create does with the CreateBookmarkDto: the
// value is nullable (a plain bookmark, not a note), the bookmarkable_type
// goes through canonicalMorphType the way the PHP model's MorphType cast
// canonicalises a class name to its alias on write, and the user_id is the
// owner the caller passes — the PHP DTO defaults it to auth()->id() when the
// request carries none, a decision the handler makes.
//
// The function is named StoreBookmark, not CreateBookmark, because the HTTP
// layer's input struct carries that name (task 100303); see
// port/packages/bookmarks_notes/deviations.md.
func StoreBookmark(ctx context.Context, userID int64, value *string, bookmarkableType string, bookmarkableID int64) (Bookmark, error) {
	bookmark := Bookmark{
		UserID:           userID,
		Value:            value,
		BookmarkableType: canonicalMorphType(bookmarkableType),
		BookmarkableID:   bookmarkableID,
	}
	if err := model.Create(ctx, &bookmark); err != nil {
		return Bookmark{}, err
	}

	return bookmark, nil
}

// ModifyBookmark writes the bookmark's value, owner and bookmarkable pair
// and returns it, the way BookmarkService::update does with the
// UpdateBookmarkDto: the repository finds the row (a missing id answers
// *db.NotFoundError, the 404 the PHP findOrFail raises), fills it with the
// input and saves it. The user_id is always written from the parameter:
// the learner path resets it to the current user (the PHP DTO defaults it
// to auth()->id() and the request does not validate user_id), the admin
// path sets it from the request (required). The bookmarkable_type goes
// through canonicalMorphType, the way the PHP model's MorphType cast
// does. model.Update writes only the columns whose values differ and
// stamps updated_at, the way Eloquent's fill-and-save does.
//
// The function is named ModifyBookmark, not UpdateBookmark, because the
// HTTP layer's input struct carries that name (task 100303); see
// port/packages/bookmarks_notes/deviations.md.
func ModifyBookmark(ctx context.Context, id int64, userID int64, value *string, bookmarkableType string, bookmarkableID int64) (Bookmark, error) {
	bookmark, err := model.Find[Bookmark](ctx, id)
	if err != nil {
		return Bookmark{}, err
	}

	if err := model.Update(ctx, &bookmark, db.Values{
		"value":             value,
		"user_id":           userID,
		"bookmarkable_type": canonicalMorphType(bookmarkableType),
		"bookmarkable_id":   bookmarkableID,
	}); err != nil {
		return Bookmark{}, err
	}

	return bookmark, nil
}

// RemoveBookmark removes the bookmark, the way BookmarkService::delete
// does: a missing id answers *db.NotFoundError, the 404 the PHP findOrFail
// raises.
//
// The function is named RemoveBookmark, not DeleteBookmark, because the
// HTTP layer's input struct carries that name (task 100303); see
// port/packages/bookmarks_notes/deviations.md.
func RemoveBookmark(ctx context.Context, id int64) error {
	bookmark, err := model.Find[Bookmark](ctx, id)
	if err != nil {
		return err
	}

	return model.Delete(ctx, &bookmark)
}

// ListAllBookmarks returns one page of the tenant's bookmarks with the
// criteria applied, the ordering and the user relation loaded, the way
// BookmarkService::findAll does with the BookmarkRepository::findAll: the
// repository eager-loads user (with(['user'])), applies the criteria,
// orders and paginates. The handler shapes the response.
//
// The function is named ListAllBookmarks, not ListBookmarks, because the
// HTTP layer's input struct carries that name (task 100303); see
// port/packages/bookmarks_notes/deviations.md.
func ListAllBookmarks(ctx context.Context, criteria BookmarkCriteria, page pagination.Page, order BookmarkOrder) (*pagination.Paginator[Bookmark], error) {
	query := model.Query[Bookmark]().With("user")
	query = criteria.apply(query)
	query = order.apply(query)

	return query.Paginate(ctx, pageOrDefault(page))
}

// ListUserBookmarks returns one page of the bookmarks of the user with the
// given id, the way BookmarkService::findAllUser does with the
// BookmarkRepository::findAllUser: the same query as ListAllBookmarks with
// a where user_id = ? on top of the criteria. The PHP service passes
// auth()->id(); the Go handler passes the current user's id.
func ListUserBookmarks(ctx context.Context, userID int64, criteria BookmarkCriteria, page pagination.Page, order BookmarkOrder) (*pagination.Paginator[Bookmark], error) {
	query := model.Query[Bookmark]().With("user").WhereEq("user_id", userID)
	query = criteria.apply(query)
	query = order.apply(query)

	return query.Paginate(ctx, pageOrDefault(page))
}

// pageOrDefault applies the PHP PageDto's default per-page: the
// config('paginate.default.limit', 15) read falls back to 15 because the
// config key is unset, so a page without a size reads 15 rows. The
// framework resolves a page number below 1 to page 1 on its own.
func pageOrDefault(page pagination.Page) pagination.Page {
	if page.Size < 1 {
		page.Size = defaultPerPage
	}

	return page
}