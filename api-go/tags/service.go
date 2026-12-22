package tags

import (
	"context"
	"fmt"

	"go.laravel.com/model"

	"app/contracts"
	"app/core"
)

// courseAlias is the morph alias of Ulams\Courses\Models\Course, the tag
// owner the courses package publishes. UniqueTagsFromActiveCourses filters
// the morphable_type column by it.
const courseAlias = "course"

// The service holds the package's queries and writes, the way the PHP
// packages keep their repositories behind their services
// (api/packages/tags/src/Services/TagService.php and
// src/Repository/TagRepository.php): handlers validate and authorize, the
// service touches the database, handlers shape the response. Every
// function takes the context the caller carries, so its queries run on the
// tenant's database — the service never chooses a connection.

// TagEntry is the shape of one entry of the insert request's tags array
// (TagInsertRequest validates tags as an array; TagDto::getTags reads it).
// The handlers task's input struct reuses it.
type TagEntry struct {
	Title *string `json:"title"`
}

// InsertTags creates one tag per entry with a non-empty title and returns
// the created tags, the way TagService::insert does: no duplicate check,
// morphable_id from the caller, morphable_type from the tag model map. The
// map value goes through core.Canonical, the Go counterpart of the PHP
// MorphType cast: a class name is stored as its alias, an alias or an
// unmapped value stays as it is. When the map holds no entry for modelType
// the function answers an error before the insert: PHP stores null in the
// not-null morphable_type column and the row is rejected there.
func InsertTags(ctx context.Context, modelType string, modelID int64, entries []TagEntry) ([]Tag, error) {
	value, ok := tagModelMap()[modelType]
	if !ok {
		return nil, fmt.Errorf("tags: the tag model map holds no entry for model_type %q: set %s", modelType, tagModelMapEnv)
	}

	morphType := core.Canonical(value)

	created := make([]Tag, 0, len(entries))
	for _, entry := range entries {
		if entry.Title == nil || *entry.Title == "" {
			continue
		}

		tag := Tag{Title: entry.Title, MorphableType: morphType, MorphableID: modelID}
		if err := model.Create(ctx, &tag); err != nil {
			return nil, err
		}

		created = append(created, tag)
	}

	return created, nil
}

// RemoveTags deletes the tags with the given ids and returns the number of
// deleted rows, the way TagService::removeTags calls
// TagRepository::deleteWhereIn('id', $tags). PHP coerces the row count to
// ?bool and the controller answers 404 when it is falsy; the handler
// answers the same 404 on a zero count.
func RemoveTags(ctx context.Context, ids []int64) (int64, error) {
	return model.Query[Tag]().WhereIn("id", ids).Delete(ctx)
}

// UniqueTitles returns the distinct titles of the tenant's tags, the way
// TagRepository::unique does (select title, distinct). Tags with a null
// title carry no title to answer and are left out.
func UniqueTitles(ctx context.Context) ([]string, error) {
	return distinctTitles(ctx, model.Query[Tag]())
}

// UniqueTagsFromActiveCourses returns the distinct titles of the tags
// attached to published courses, the way
// TagRepository::uniqueTagsFromActiveCourses does (whereHasMorph on the
// Course model with status published). The published course ids come from
// the courses package through the contracts.Courses interface; a missing
// provider answers the *contracts.MissingError.
func UniqueTagsFromActiveCourses(ctx context.Context) ([]string, error) {
	courses, err := contracts.Use[contracts.Courses](ctx)
	if err != nil {
		return nil, err
	}

	ids, err := courses.PublishedIDs(ctx)
	if err != nil {
		return nil, err
	}

	if len(ids) == 0 {
		return []string{}, nil
	}

	return distinctTitles(ctx, model.Query[Tag]().
		WhereEq("morphable_type", courseAlias).
		WhereIn("morphable_id", ids))
}

// ListTags returns the tenant's tags for the index endpoint, the way core
// BaseRepository::all does: equality on title when set (the repository's
// only searchable field), ordered by id ascending, skip and limit applied
// as offset and limit when positive.
func ListTags(ctx context.Context, title *string, skip, limit int) ([]Tag, error) {
	query := model.Query[Tag]()
	if title != nil {
		query = query.WhereEq("title", *title)
	}
	if skip > 0 {
		query = query.Offset(skip)
	}
	if limit > 0 {
		query = query.Limit(limit)
	}

	return query.OrderBy("id").Get(ctx)
}

// distinctTitles plucks the distinct titles of a tag query, leaving out
// the null titles: the title column is nullable and a null carries no
// title to answer.
func distinctTitles(ctx context.Context, query *model.Builder[Tag]) ([]string, error) {
	titles, err := query.Distinct().Pluck[*string](ctx, "title")
	if err != nil {
		return nil, err
	}

	unique := make([]string, 0, len(titles))
	for _, title := range titles {
		if title != nil {
			unique = append(unique, *title)
		}
	}

	return unique, nil
}
