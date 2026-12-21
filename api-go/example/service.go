package example

import (
	"context"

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

// AllNotes returns every note of the tenant, newest first, for the endpoints
// that answer the whole collection when per_page asks for it.
func AllNotes(ctx context.Context) ([]Note, error) {
	return model.Query[Note]().
		OrderBy("created_at").
		OrderByDesc("id").
		Get(ctx)
}

// ListNotes returns one page of the tenant's notes, newest first.
func ListNotes(ctx context.Context, page pagination.Page) (*pagination.Paginator[Note], error) {
	return model.Query[Note]().
		OrderBy("created_at").
		OrderByDesc("id").
		Paginate(ctx, page)
}

// CreateNote stores a note of the user with the given id and returns it.
func CreateNote(ctx context.Context, userID int64, title string, body *string) (Note, error) {
	note := Note{UserID: userID, Title: title, Body: body}
	if err := model.Create(ctx, &note); err != nil {
		return Note{}, err
	}

	return note, nil
}

// UpdateNote writes the note's title and body. model.Update writes only the
// columns whose values differ from the model's fields, and stamps
// updated_at.
func UpdateNote(ctx context.Context, note *Note, title string, body *string) error {
	return model.Update(ctx, note, db.Values{"title": title, "body": body})
}

// DeleteNote removes the note.
func DeleteNote(ctx context.Context, note *Note) error {
	return model.Delete(ctx, note)
}