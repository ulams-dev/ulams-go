package tags

import (
	"time"

	"go.laravel.com/model"
)

// Tag is a row of the tenant database's tags table: a free-text title
// attached to any morphable entity. The columns follow the PHP schema's
// naming exactly; the nullable title is a pointer.
//
// morphable_type holds the morph alias (registered with the core registry,
// see package.go). The PHP model's MorphType cast canonicalises class names
// to aliases on write and resolves aliases to class names on read;
// core.Canonical and core.ClassOf do the same for the code that writes and
// reads the column.
type Tag struct {
	model.Model

	ID            int64     `json:"id"`
	Title         *string   `json:"title"`
	MorphableType string    `json:"morphable_type"`
	MorphableID   int64     `json:"morphable_id"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// TableName is the table name; the convention would infer "tags" anyway,
// and the explicit name keeps the pair with the migration obvious.
func (Tag) TableName() string { return "tags" }
