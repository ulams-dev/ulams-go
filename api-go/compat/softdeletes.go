// This file replaces Eloquent's SoftDeletes trait: the global scope that
// keeps deleted rows out of queries, and the delete and restore that stamp
// and clear deleted_at. The PHP reference is Illuminate's SoftDeletes trait
// as the ulams models use it (Ulams\Core\Models\User, Group, and the
// packages' models that declare SoftDeletes).
package compat

import (
	"context"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// SoftDeletedColumn is the column Eloquent's SoftDeletes trait reads and
// writes; the PHP schema adds it with $table->softDeletes().
const SoftDeletedColumn = "deleted_at"

// NotDeleted scopes a query to the rows that have not been soft-deleted,
// the global scope Eloquent's SoftDeletes trait adds to every query. Apply
// it to every query a ported package runs against a soft-delete table,
// unless it means to include the trashed rows:
//
//	users, err := model.Query[models.User]().
//		Scope(compat.NotDeleted[models.User]()).
//		Get(r)
//
// The scope names the deleted_at column, so a model without the column
// panics, the way Eloquent rejects SoftDeletes on a table without it.
func NotDeleted[T any]() func(*model.Builder[T]) *model.Builder[T] {
	return func(b *model.Builder[T]) *model.Builder[T] {
		return b.WhereNull(SoftDeletedColumn)
	}
}

// OnlyTrashed scopes a query to the soft-deleted rows, the way Eloquent's
// onlyTrashed() does.
func OnlyTrashed[T any]() func(*model.Builder[T]) *model.Builder[T] {
	return func(b *model.Builder[T]) *model.Builder[T] {
		return b.WhereNotNull(SoftDeletedColumn)
	}
}

// WithTrashed is the default query scope: trashed rows are included, the
// way Eloquent's withTrashed() does. It exists so a handler can name the
// Eloquent call it replaces.
func WithTrashed[T any]() func(*model.Builder[T]) *model.Builder[T] {
	return func(b *model.Builder[T]) *model.Builder[T] {
		return b
	}
}

// SoftDelete stamps deleted_at with the current time and writes the row,
// the way Eloquent's SoftDeletes::delete() does; updated_at moves with it,
// as Eloquent's update does. The model keeps its id and its other columns.
//
//	err := compat.SoftDelete(r, &user)
func SoftDelete[T any](ctx context.Context, m *T) error {
	return model.Update(ctx, m, db.Values{SoftDeletedColumn: date.Now(ctx)})
}

// Restore clears deleted_at and writes the row, the way Eloquent's
// SoftDeletes::restore() does; updated_at moves with it.
//
//	err := compat.Restore(r, &user)
func Restore[T any](ctx context.Context, m *T) error {
	return model.Update(ctx, m, db.Values{SoftDeletedColumn: nil})
}
