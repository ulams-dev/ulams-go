package example

import (
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
)

// A handler is func(r *web.Request) *web.Response. The request is also a
// context.Context: pass it to every query and service call so the tenant's
// database flows through. Read input, act, respond through compat.

// SaveNote is the input Store and Update validate into, the Go counterpart
// of the PHP FormRequest: json tags name the request fields, Rules holds the
// validation rules.
type SaveNote struct {
	Title string  `json:"title"`
	Body  *string `json:"body"`
}

// Rules validates the input: the title is required text, the body is
// optional text. A failed validation makes web.Fail answer the 422 the PHP
// exception handler renders: {"message": ..., "errors": {field: [...]}}.
func (f *SaveNote) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Required, rule.String),
		rule.Field(&f.Body, rule.String),
	)
}

// Index lists the tenant's notes. per_page of zero or less answers the whole
// collection, the way the PHP services do when they return a Collection
// instead of a paginator.
func Index(r *web.Request) *web.Response {
	perPage := compat.PerPage(r, compat.DefaultPerPage)

	if perPage <= 0 {
		notes, err := AllNotes(r)
		if err != nil {
			return web.Fail(err)
		}

		return compat.OK(notes, "Notes fetched successfully")
	}

	notes, err := ListNotes(r, r.Page(perPage))
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, notes, "Notes fetched successfully")
}

// Show answers one note. model.FromRoute loads the model from the route
// parameter and answers a 404 through web.Fail when no row matches.
func Show(r *web.Request) *web.Response {
	note, err := model.FromRoute[Note](r)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(note, "Note fetched successfully")
}

// Store creates a note of the authenticated user and answers the 201 the
// PHP sendResponseForResource uses for a created model.
func Store(r *web.Request) *web.Response {
	form, err := r.Validate[SaveNote]()
	if err != nil {
		return web.Fail(err)
	}

	note, err := CreateNote(r, models.CurrentUser(r).ID, form.Title, form.Body)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(note, "Note created successfully").WithStatus(compat.StatusCreated)
}

// Update replaces a note's title and body.
func Update(r *web.Request) *web.Response {
	form, err := r.Validate[SaveNote]()
	if err != nil {
		return web.Fail(err)
	}

	note, err := model.FromRoute[Note](r)
	if err != nil {
		return web.Fail(err)
	}

	if err := UpdateNote(r, &note, form.Title, form.Body); err != nil {
		return web.Fail(err)
	}

	return compat.OK(note, "Note updated successfully")
}

// Destroy deletes a note. compat.OK with nil data answers the PHP
// sendResponse body without a data key.
func Destroy(r *web.Request) *web.Response {
	note, err := model.FromRoute[Note](r)
	if err != nil {
		return web.Fail(err)
	}

	if err := DeleteNote(r, &note); err != nil {
		return web.Fail(err)
	}

	return compat.OK(nil, "Note deleted successfully")
}