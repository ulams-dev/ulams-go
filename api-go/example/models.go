package example

import (
	"time"

	"go.laravel.com/model"
)

// Note is a row of the tenant database's example_notes table. The columns
// follow the PHP schema's naming: snake_case, a user_id foreign key to the
// users table, and created_at/updated_at timestamps. Nullable columns are
// pointers.
type Note struct {
	model.Model

	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Title     string    `json:"title"`
	Body      *string   `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName is the table name; the convention would infer "example_notes"
// anyway, and the explicit name keeps the pair with the migration obvious.
func (Note) TableName() string { return "example_notes" }