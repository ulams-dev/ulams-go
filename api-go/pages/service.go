package pages

import (
	"context"
	"errors"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/contracts"
)

// The service holds the package's queries and writes, the way the PHP
// packages keep their repositories behind their services
// (api/packages/pages/src/Http/Services/PageService.php and
// src/Repository/PageRepository.php): handlers validate and authorize, the
// service touches the database, handlers shape the response. Every function
// takes the context the caller carries, so its queries run on the tenant's
// database — the service never chooses a connection.

// SearchPages returns every page of the tenant, ordered by id ascending and
// paginated, for the front list endpoint. The PHP front list passes
// search(['active' => true]), but core BaseRepository::allQuery drops every
// search key because PageRepository::getFieldsSearchable() returns [], so
// inactive pages come back too — the Go port keeps that behaviour (see
// port/packages/pages/deviations.md).
func SearchPages(ctx context.Context, page pagination.Page) (*pagination.Paginator[Page], error) {
	return model.Query[Page]().
		OrderBy("id").
		Paginate(ctx, page)
}

// ListPages returns one page of the tenant's pages for the admin list
// endpoint, the way PageService::list does: LIKE %value% on title and slug
// when set (the LikeCriteria of PagesFilterCriteriaDto), equal on author_id
// when set (its EqualCriterion), then an optional ORDER BY on the given
// column and direction (OrderDto; an empty order means "asc") and paginate.
// An empty orderBy means no ORDER BY at all. The LIKE is case-sensitive,
// the way PHP's LIKE is on Postgres.
func ListPages(ctx context.Context, page pagination.Page, title, slug *string, authorID *int64, orderBy, order string) (*pagination.Paginator[Page], error) {
	query := model.Query[Page]()
	if title != nil {
		query = query.WhereLike("title", "%"+*title+"%", true)
	}
	if slug != nil {
		query = query.WhereLike("slug", "%"+*slug+"%", true)
	}
	if authorID != nil {
		query = query.WhereEq("author_id", *authorID)
	}
	if orderBy != "" {
		if order == "desc" {
			query = query.OrderByDesc(orderBy)
		} else {
			query = query.OrderBy(orderBy)
		}
	}

	return query.Paginate(ctx, page)
}

// GetBySlug returns the page with the given slug, the way
// PageRepository::getBySlug does — except that a missing slug answers a
// *db.NotFoundError instead of an empty firstOrNew model: the front read
// request's firstOrFail answers the 404 first, and the course-builder's
// PublishCheck treats a missing page as "no landing page" (see
// port/packages/pages/deviations.md).
func GetBySlug(ctx context.Context, slug string) (Page, error) {
	return model.Query[Page]().
		WhereEq("slug", slug).
		First(ctx)
}

// GetByID returns the page with the given id, the way PageService::getById
// does (core BaseRepository::find). A missing id answers a
// *db.NotFoundError.
func GetByID(ctx context.Context, id int64) (Page, error) {
	return model.Query[Page]().Find(ctx, id)
}

// InsertPage stores a new page and returns it, the way PageService::insert
// does. The PHP PageAlreadyExistsException throw (!page->exists()) is
// unreachable — save() sets exists — and is dropped (see
// port/packages/pages/deviations.md).
func InsertPage(ctx context.Context, slug, title, content string, authorID int64, active bool) (Page, error) {
	page := Page{
		Slug:     slug,
		Title:    title,
		AuthorID: authorID,
		Content:  content,
		Active:   active,
	}
	if err := model.Create(ctx, &page); err != nil {
		return Page{}, err
	}

	return page, nil
}

// UpdatePage writes the page's non-nil fillable fields and returns the
// updated page, the way core BaseRepository::update does (findOrFail + fill
// + save). A missing id answers a *db.NotFoundError.
func UpdatePage(ctx context.Context, id int64, data contracts.PageUpdate) (Page, error) {
	page, err := model.Query[Page]().Find(ctx, id)
	if err != nil {
		return Page{}, err
	}

	values := db.Values{}
	if data.Slug != nil {
		values["slug"] = *data.Slug
	}
	if data.Title != nil {
		values["title"] = *data.Title
	}
	if data.Content != nil {
		values["content"] = *data.Content
	}
	if data.AuthorID != nil {
		values["author_id"] = *data.AuthorID
	}
	if data.Active != nil {
		values["active"] = *data.Active
	}

	if err := model.Update(ctx, &page, values); err != nil {
		return Page{}, err
	}

	return page, nil
}

// DeletePage deletes the page with the given id and answers whether a row
// was deleted, the way PageRepository::deletePage does: false when no row
// carries the id. The PHP try/catch around delete() becomes the Go error
// return (see port/packages/pages/deviations.md).
func DeletePage(ctx context.Context, id int64) (bool, error) {
	page, err := model.Query[Page]().Find(ctx, id)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return false, nil
		}

		return false, err
	}

	if err := model.Delete(ctx, &page); err != nil {
		return false, err
	}

	return true, nil
}