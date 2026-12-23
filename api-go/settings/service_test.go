package settings_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/contracts"
	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// createSetting stores one setting row and answers it, the helper the tests
// below build their fixtures with.
func createSetting(ctx context.Context, group, key, value string, public, enumerable bool, typ settings.SettingType, sort int) (settings.Setting, error) {
	setting := settings.Setting{
		Group:      group,
		Key:        key,
		Value:      value,
		Public:     public,
		Enumerable: enumerable,
		Type:       typ,
		Sort:       sort,
	}
	err := model.Create(ctx, &setting)

	return setting, err
}

// TestSearchRepository ports RepositoryTest::test_search_repository: the
// repository's search query filters the settings by the searchable group
// column and answers the rows it matches. The PHP test seeds the
// DatabaseSeeder and asserts the currencies group holds settings; the Go
// test seeds the same seeder and runs the same search through the
// repository's AllQuery, the Go counterpart of the PHP allQuery.
func TestSearchRepository(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := settings.SeedDatabase(ctx); err != nil {
			return err
		}

		repo := settings.NewSettingsRepository()
		found, err := repo.AllQuery(map[string]any{"group": "currencies"}, nil, nil).Get(ctx)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			t.Error("the repository search for group=currencies answered 0 rows, want more than 0")
		}

		return nil
	}); err != nil {
		t.Fatalf("porting test_search_repository: %v", err)
	}
}

// TestPublicList proves SettingsService.PublicList answers only the settings
// that are public and enumerable, ordered by the sort column: the PHP
// where([['public', true], ['enumerable', true]])->orderBy('sort')->get().
func TestPublicList(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// Two public enumerable settings out of order, plus a private one
		// and a non-enumerable one the list must not answer.
		if _, err := createSetting(ctx, "theme", "second", "b", true, true, settings.SettingTypeText, 2); err != nil {
			return err
		}
		if _, err := createSetting(ctx, "theme", "first", "a", true, true, settings.SettingTypeText, 1); err != nil {
			return err
		}
		if _, err := createSetting(ctx, "theme", "private", "c", false, true, settings.SettingTypeText, 0); err != nil {
			return err
		}
		if _, err := createSetting(ctx, "theme", "hidden", "d", true, false, settings.SettingTypeText, 0); err != nil {
			return err
		}

		list, err := settings.PublicList(ctx)
		if err != nil {
			return err
		}
		if len(list) != 2 {
			t.Fatalf("PublicList answered %d rows, want 2", len(list))
		}
		if list[0].Key != "first" || list[1].Key != "second" {
			t.Errorf("PublicList order = [%s %s], want [first second] (ordered by sort)", list[0].Key, list[1].Key)
		}

		return nil
	}); err != nil {
		t.Fatalf("testing PublicList: %v", err)
	}
}

// TestFind proves SettingsService.Find: the setting with the given group and
// key, the 404 when none matches (the PHP firstOrFail), and the public-flag
// condition the PHP $public parameter adds.
func TestFind(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if _, err := createSetting(ctx, "theme", "logo", "logo.png", true, true, settings.SettingTypeImage, 0); err != nil {
			return err
		}
		if _, err := createSetting(ctx, "theme", "private", "x", false, true, settings.SettingTypeText, 0); err != nil {
			return err
		}

		// The setting is found by group and key.
		found, err := settings.Find(ctx, "theme", "logo", nil)
		if err != nil {
			return err
		}
		if found.Value != "logo.png" {
			t.Errorf("Find answered value %q, want logo.png", found.Value)
		}

		// A missing setting answers the NotFoundError the handler renders
		// as the 404 the PHP firstOrFail throws.
		_, err = settings.Find(ctx, "theme", "missing", nil)
		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			t.Errorf("Find on a missing setting = %v, want a *db.NotFoundError", err)
		}

		// The public filter: a private setting is invisible when public
		// is true and visible when the parameter is nil.
		publicTrue := true
		_, err = settings.Find(ctx, "theme", "private", &publicTrue)
		if !errors.As(err, &notFound) {
			t.Errorf("Find on a private setting with public=true = %v, want a *db.NotFoundError", err)
		}
		found, err = settings.Find(ctx, "theme", "private", nil)
		if err != nil {
			return err
		}
		if found.Public {
			t.Error("Find on a private setting answered a public row")
		}

		return nil
	}); err != nil {
		t.Fatalf("testing Find: %v", err)
	}
}

// TestGroups proves SettingsService.Groups answers the distinct group values
// of the settings table, the PHP select('group')->distinct()->pluck('group').
func TestGroups(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if _, err := createSetting(ctx, "alpha", "one", "1", true, true, settings.SettingTypeText, 0); err != nil {
			return err
		}
		if _, err := createSetting(ctx, "beta", "two", "2", true, true, settings.SettingTypeText, 0); err != nil {
			return err
		}
		if _, err := createSetting(ctx, "alpha", "three", "3", true, true, settings.SettingTypeText, 0); err != nil {
			return err
		}

		groups, err := settings.Groups(ctx)
		if err != nil {
			return err
		}
		slices.Sort(groups)
		if !slices.Equal(groups, []string{"alpha", "beta"}) {
			t.Errorf("Groups = %v, want [alpha beta] (distinct)", groups)
		}

		return nil
	}); err != nil {
		t.Fatalf("testing Groups: %v", err)
	}
}

// TestPut proves SettingsService.Put: it creates the setting when the group
// and key are new and updates it when they already exist (the PHP
// updateOrCreate), writing the value, the type and the public flag with
// enumerable always true. A created row takes the sort column default 0; an
// updated row keeps its sort, the way the PHP updateOrCreate leaves the
// columns outside its values array alone.
func TestPut(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		// A new group and key: Put creates the row with the PHP defaults.
		created, err := settings.Put(ctx, "theme", "logo", "new.png", settings.SettingTypeText, true)
		if err != nil {
			return err
		}
		if created.ID == 0 {
			t.Fatal("Put on a new setting answered no id, want the created row")
		}
		if created.Value != "new.png" || created.Type != settings.SettingTypeText || !created.Public || !created.Enumerable {
			t.Errorf("the created setting = %+v, want value new.png, type text, public and enumerable true", created)
		}
		if created.Sort != 0 {
			t.Errorf("the created setting's sort = %d, want the column default 0", created.Sort)
		}

		// The same group and key: Put updates the row and keeps its sort.
		if err := model.Update(ctx, &created, db.Values{"sort": 5}); err != nil {
			return err
		}
		updated, err := settings.Put(ctx, "theme", "logo", "changed.png", settings.SettingTypeImage, false)
		if err != nil {
			return err
		}
		if updated.ID != created.ID {
			t.Errorf("Put on an existing setting answered id %d, want the existing row's id %d", updated.ID, created.ID)
		}
		if updated.Value != "changed.png" || updated.Type != settings.SettingTypeImage || updated.Public {
			t.Errorf("the updated setting = %+v, want value changed.png, type image, public false", updated)
		}
		if updated.Sort != 5 {
			t.Errorf("the updated setting's sort = %d, want 5 (updateOrCreate leaves it alone)", updated.Sort)
		}

		// The row count stays one: updateOrCreate never duplicates.
		count, err := model.Query[settings.Setting]().WhereEq("group", "theme").WhereEq("key", "logo").Count(ctx)
		if err != nil {
			return err
		}
		if count != 1 {
			t.Errorf("the settings table holds %d theme/logo rows, want 1", count)
		}

		return nil
	}); err != nil {
		t.Fatalf("testing Put: %v", err)
	}
}

// TestTheSettingsContractWorksThroughTheInterface proves the package's
// contracts.Settings provider: the tenancy demo seeder reads it back with
// contracts.Use exactly like this test does. Has reports whether the setting
// exists; Put upserts it with the PHP defaults (type text, public true,
// enumerable true).
func TestTheSettingsContractWorksThroughTheInterface(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		provider, err := contracts.Use[contracts.Settings](ctx)
		if err != nil {
			return err
		}

		// Has reports false before the setting exists.
		has, err := provider.Has(ctx, "theme", "logo")
		if err != nil {
			return err
		}
		if has {
			t.Error("Has on a missing setting = true, want false")
		}

		// Put creates the setting with the defaults.
		if err := provider.Put(ctx, "theme", "logo", "logo.png"); err != nil {
			return err
		}
		setting, err := settings.Find(ctx, "theme", "logo", nil)
		if err != nil {
			return err
		}
		if setting.Value != "logo.png" || setting.Type != settings.SettingTypeText || !setting.Public || !setting.Enumerable {
			t.Errorf("the contract's Put created %+v, want value logo.png, type text, public and enumerable true", setting)
		}

		// Has reports true afterwards, and Put updates the value.
		has, err = provider.Has(ctx, "theme", "logo")
		if err != nil {
			return err
		}
		if !has {
			t.Error("Has on an existing setting = false, want true")
		}
		if err := provider.Put(ctx, "theme", "logo", "other.png"); err != nil {
			return err
		}
		setting, err = settings.Find(ctx, "theme", "logo", nil)
		if err != nil {
			return err
		}
		if setting.Value != "other.png" {
			t.Errorf("the contract's Put updated the value to %q, want other.png", setting.Value)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("testing the contracts.Settings provider: %v", err)
	}
}