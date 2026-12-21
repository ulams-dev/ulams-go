package pages

import (
	"time"

	"go.laravel.com/model"
)

// Page is a row of the tenant database's pages table: a static content page
// with a slug, a title, an author, markdown content and an active flag. The
// columns follow the PHP schema's naming exactly (the PHP model is
// api/packages/pages/src/Models/Page.php). The timestamps are nullable
// pointers because the 2023 migration's timestamps() creates nullable
// columns; PHP's $timestamps = false writes nothing, while the framework
// stamps them on create and update (see
// port/packages/pages/deviations.md).
type Page struct {
	model.Model

	ID        int64      `json:"id"`
	Slug      string     `json:"slug"`
	Title     string     `json:"title"`
	AuthorID  int64      `json:"author_id"`
	Content   string     `json:"content"`
	Active    bool       `json:"active"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// TableName is the table name; the convention would infer "pages" anyway,
// and the explicit name keeps the pair with the migration obvious.
func (Page) TableName() string { return "pages" }