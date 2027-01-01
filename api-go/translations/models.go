package translations

import (
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// LanguageLine is a row of the tenant database's language_lines table: one
// translation group and key, its text holding a JSON object that maps a locale
// code to the translation, e.g. {"en":"last name","pl":"nazwisko"}. The
// columns follow the PHP schema's naming exactly. The PHP model
// (Ulams\Translations\Models\LanguageLine) casts text to array and public to
// boolean; the Go model carries the same shapes: db.JSON holds the JSON
// object and reads and writes the text column, and the bool carries the
// boolean column. The Spatie base model's $table and $fillable are replaced
// by the explicit TableName and the struct fields.
type LanguageLine struct {
	model.Model

	ID     int64                      `json:"id"`
	Group  string                     `json:"group"`
	Key    string                     `json:"key"`
	Text   db.JSON[map[string]string] `json:"text"`
	Public bool                       `json:"public" db:",default"`
	// Public carries the PHP column default (boolean, default false) through
	// db:",default": an insert that leaves a false value out gets the
	// database default, the way PHP's ->default(false) does.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "language_lines"
// anyway, and the explicit name keeps the pair with the migration obvious.
func (LanguageLine) TableName() string { return "language_lines" }
