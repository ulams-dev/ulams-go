package tags_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/contracts"
	"app/tags"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The service tests call the service functions directly with the test
// client's context inside tenancy.Run (the skill, section 4): the endpoints
// come with a later task, and the service is the package's surface until
// then. The fake courses package stands in for the unported courses
// package the way port/CONTRACTS.md describes.

// fakeCourses stands in for the courses package port: it answers the
// published course ids it holds. The tags service reads only PublishedIDs;
// TopicData exists because the contracts.Courses interface carries it (the
// bookmarks package's topic rendering, task 100303) and the fake holds no
// topics, so it answers the not-found error every lookup would answer.
type fakeCourses struct {
	ids []int64
}

func (f fakeCourses) PublishedIDs(ctx context.Context) ([]int64, error) {
	return f.ids, nil
}

func (f fakeCourses) TopicData(ctx context.Context, id int64) (contracts.TopicRef, error) {
	return contracts.TopicRef{}, &db.NotFoundError{Table: "topics"}
}

// fakeCoursesPackage provides the fake the way a ported package provides
// its implementation: contracts.Provide in Register.
type fakeCoursesPackage struct {
	ids []int64
}

func (p fakeCoursesPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.Courses](app, fakeCourses{ids: p.ids})

	return nil
}

// withFakeCourses installs a package that provides the fake Courses
// answering ids. Every test builds its own application, so the fake never
// leaks between tests.
func withFakeCourses(ids []int64) laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		options.Packages = append(options.Packages, fakeCoursesPackage{ids: ids})
	})
}

// createTag stores a tag in tenant and returns it; the setup helper the
// tests build their fixtures with.
func createTag(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, title, morphType string, morphID int64) tags.Tag {
	t.Helper()

	var tag tags.Tag
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		tag = tags.Tag{Title: &title, MorphableType: morphType, MorphableID: morphID}

		return model.Create(ctx, &tag)
	}); err != nil {
		t.Fatalf("creating the tag: %v", err)
	}

	return tag
}

// countTags returns the number of tags in tenant.
func countTags(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[tags.Tag]().Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the tags: %v", err)
	}

	return count
}

func TestInsertTagsStoresTheCanonicalMorphValue(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	t.Setenv("ULAMS_TAGS_TAG_MODEL_MAP", `{"course":"Ulams\\Courses\\Models\\Course"}`)

	title := "advanced go"
	var created []tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		created, err = tags.InsertTags(ctx, "course", 7, []tags.TagEntry{{Title: &title}})

		return err
	}); err != nil {
		t.Fatalf("InsertTags: %v", err)
	}

	if len(created) != 1 {
		t.Fatalf("InsertTags created %d tags, want 1", len(created))
	}

	var found tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[tags.Tag]().Find(ctx, created[0].ID)

		return err
	}); err != nil {
		t.Fatalf("reading the tag back: %v", err)
	}

	// The class name is stored as its morph alias, the way the PHP
	// MorphType cast canonicalises it on write.
	if found.MorphableType != "course" {
		t.Errorf("morphable_type = %q, want the alias %q", found.MorphableType, "course")
	}
	if found.MorphableID != 7 {
		t.Errorf("morphable_id = %d, want 7", found.MorphableID)
	}
	if found.Title == nil || *found.Title != title {
		t.Errorf("title = %v, want %q", found.Title, title)
	}
}

func TestInsertTagsStoresAnUnmappedValueAsItIs(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// The PHP package tests map model_type "test" to the value "test"; an
	// unmapped value passes through unchanged, the way PHP passes unmapped
	// values through.
	t.Setenv("ULAMS_TAGS_TAG_MODEL_MAP", `{"test":"test"}`)

	title := "a test tag"
	var created []tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		created, err = tags.InsertTags(ctx, "test", 1, []tags.TagEntry{{Title: &title}})

		return err
	}); err != nil {
		t.Fatalf("InsertTags: %v", err)
	}

	if len(created) != 1 {
		t.Fatalf("InsertTags created %d tags, want 1", len(created))
	}

	var found tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = model.Query[tags.Tag]().Find(ctx, created[0].ID)

		return err
	}); err != nil {
		t.Fatalf("reading the tag back: %v", err)
	}

	if found.MorphableType != "test" {
		t.Errorf("morphable_type = %q, want %q", found.MorphableType, "test")
	}
}

func TestInsertTagsSkipsEntriesWithoutATitle(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	t.Setenv("ULAMS_TAGS_TAG_MODEL_MAP", `{"course":"Ulams\\Courses\\Models\\Course"}`)

	empty := ""
	title := "kept"
	var created []tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		created, err = tags.InsertTags(ctx, "course", 1, []tags.TagEntry{
			{},              // no title at all
			{Title: &empty}, // an empty title
			{Title: &title}, // kept
		})

		return err
	}); err != nil {
		t.Fatalf("InsertTags: %v", err)
	}

	if len(created) != 1 {
		t.Fatalf("InsertTags created %d tags, want 1", len(created))
	}
	if countTags(t, client, a) != 1 {
		t.Errorf("the database holds %d tags, want 1", countTags(t, client, a))
	}
}

func TestInsertTagsAnswersAnErrorForAnUnknownModelType(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	t.Setenv("ULAMS_TAGS_TAG_MODEL_MAP", `{"course":"Ulams\\Courses\\Models\\Course"}`)

	title := "advanced go"
	var err error
	if err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err = tags.InsertTags(ctx, "lesson", 1, []tags.TagEntry{{Title: &title}})

		return err
	}); err == nil {
		t.Fatal("InsertTags: want an error, got nil")
	}

	// No row was stored: the error answers before the insert.
	if countTags(t, client, a) != 0 {
		t.Errorf("the database holds %d tags, want 0", countTags(t, client, a))
	}

	// The default map is empty, the PHP default: every model_type is
	// unknown without the configuration.
	t.Setenv("ULAMS_TAGS_TAG_MODEL_MAP", "")
	if err = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err = tags.InsertTags(ctx, "course", 1, []tags.TagEntry{{Title: &title}})

		return err
	}); err == nil {
		t.Fatal("InsertTags without a configured map: want an error, got nil")
	}
}

func TestRemoveTagsDeletesTheGivenIds(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	first := createTag(t, client, a, "first", "course", 1)
	second := createTag(t, client, a, "second", "course", 1)
	third := createTag(t, client, a, "third", "course", 1)

	var deleted int64
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		deleted, err = tags.RemoveTags(ctx, []int64{first.ID, second.ID})

		return err
	}); err != nil {
		t.Fatalf("RemoveTags: %v", err)
	}
	if deleted != 2 {
		t.Errorf("RemoveTags deleted %d rows, want 2", deleted)
	}

	// Unknown ids delete nothing.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		deleted, err = tags.RemoveTags(ctx, []int64{9999})

		return err
	}); err != nil {
		t.Fatalf("RemoveTags: %v", err)
	}
	if deleted != 0 {
		t.Errorf("RemoveTags deleted %d rows for unknown ids, want 0", deleted)
	}

	// The remaining tag is the one that was not deleted.
	var remaining []tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		remaining, err = model.Query[tags.Tag]().Get(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the tags back: %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != third.ID {
		t.Errorf("the remaining tags = %v, want only the tag %d", remaining, third.ID)
	}
}

func TestUniqueTitlesReturnsEachDistinctTitleOnce(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	createTag(t, client, a, "go", "course", 1)
	createTag(t, client, a, "go", "course", 2)
	createTag(t, client, a, "rust", "course", 3)

	var titles []string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		titles, err = tags.UniqueTitles(ctx)

		return err
	}); err != nil {
		t.Fatalf("UniqueTitles: %v", err)
	}

	slices.Sort(titles)
	if !slices.Equal(titles, []string{"go", "rust"}) {
		t.Errorf("UniqueTitles = %v, want [go rust]", titles)
	}
}

func TestUniqueTagsFromActiveCoursesReadsTheCoursesContract(t *testing.T) {
	client := tests.New(t, withFakeCourses([]int64{1}))
	a, _ := tenancytest.TwoTenants(t, client)

	createTag(t, client, a, "published course tag", "course", 1)
	createTag(t, client, a, "published course tag", "course", 1) // the same title twice
	createTag(t, client, a, "draft course tag", "course", 2)     // not published
	createTag(t, client, a, "lesson tag", "lesson", 1)           // not a course

	var titles []string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		titles, err = tags.UniqueTagsFromActiveCourses(ctx)

		return err
	}); err != nil {
		t.Fatalf("UniqueTagsFromActiveCourses: %v", err)
	}

	if !slices.Equal(titles, []string{"published course tag"}) {
		t.Errorf("UniqueTagsFromActiveCourses = %v, want [published course tag]", titles)
	}
}

func TestUniqueTagsFromActiveCoursesAnswersTheMissingProviderError(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var result []string
	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		result, err = tags.UniqueTagsFromActiveCourses(ctx)

		return err
	})
	if err == nil {
		t.Fatalf("UniqueTagsFromActiveCourses: want an error, got %v", result)
	}

	var missing *contracts.MissingError
	if !errors.As(err, &missing) {
		t.Fatalf("error = %v, want *contracts.MissingError", err)
	}
}

func TestListTagsFiltersOrdersAndPaginates(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	first := createTag(t, client, a, "alpha", "course", 1)
	second := createTag(t, client, a, "beta", "course", 2)
	third := createTag(t, client, a, "alpha", "course", 3)

	// No filter: every tag, ordered by id ascending.
	var all []tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		all, err = tags.ListTags(ctx, nil, 0, 0)

		return err
	}); err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(all) != 3 || all[0].ID != first.ID || all[1].ID != second.ID || all[2].ID != third.ID {
		t.Errorf("ListTags = %v, want the tags in id order", all)
	}

	// Title equality: the only searchable field.
	alpha := "alpha"
	var matching []tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		matching, err = tags.ListTags(ctx, &alpha, 0, 0)

		return err
	}); err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(matching) != 2 || matching[0].ID != first.ID || matching[1].ID != third.ID {
		t.Errorf("ListTags with a title filter = %v, want the two alpha tags", matching)
	}

	// Skip and limit: offset and limit when positive.
	var page []tags.Tag
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		page, err = tags.ListTags(ctx, nil, 1, 1)

		return err
	}); err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(page) != 1 || page[0].ID != second.ID {
		t.Errorf("ListTags with skip 1 and limit 1 = %v, want only the second tag", page)
	}
}
