package bookmarksnotes

import (
	"time"

	"go.laravel.com/model"

	"app/models"
)

// Bookmark is a row of the tenant database's bookmarks table: a bookmark
// pointing at any morphable entity, or — by the package's convention — a
// note, the same row carrying free text in value. The columns follow the
// PHP schema's naming exactly; the nullable value is a pointer.
//
// bookmarkable_type holds the morph alias (registered with the core
// registry, see package.go). The PHP model's MorphType cast canonicalises
// class names to aliases on write and resolves aliases to class names on
// read; core.Canonical and core.ClassOf do the same for the code that
// writes and reads the column.
//
// The PHP model's user() belongsTo is ported as the User relation so the
// service can eager-load it the way the PHP repository does
// (with(['user'])); the bookmarkable() morphTo is not: the handlers shape
// the response through a dedicated response struct (task 100303).
type Bookmark struct {
	model.Model

	ID               int64     `json:"id"`
	Value            *string   `json:"value"`
	BookmarkableType string    `json:"bookmarkable_type"`
	BookmarkableID   int64     `json:"bookmarkable_id"`
	UserID           int64     `json:"user_id"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`

	// User is the bookmark's owner, the PHP model's user() belongsTo
	// (Ulams\Bookmarks\Models\User, an empty subclass of the core user,
	// served here by the shared app/models.User). The service eager-loads
	// it with .With("user"); the handlers shape the response.
	User *models.User `json:"user,omitzero" model:"belongs_to"`
}

// TableName is the table name; the convention would infer "bookmarks"
// anyway, and the explicit name keeps the pair with the migration obvious.
func (Bookmark) TableName() string { return "bookmarks" }