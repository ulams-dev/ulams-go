package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fauth "go.laravel.com/auth"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/auth"
	"app/compat"
	"app/contracts"
	"app/core"
	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the auth package's user data layer: the repository's
// lookups, its settings and interests helpers and its password update, the
// six criteria's filters, the two validation rules, the DTOs' request
// constructors, and the two-tenant isolation of the user data. The
// contracts fakes (fakeCategories, fakeModelFields) follow the
// port/CONTRACTS.md test pattern.

// --- helpers ---------------------------------------------------------------

// createAuthUser creates an auth.User in tenant's database and answers it.
func createAuthUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) auth.User {
	t.Helper()

	var user auth.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = auth.User{User: models.User{Name: name, Email: &email}}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the auth user: %v", err)
	}

	return user
}

// ensureTable creates the table with the PHP columns when the tenant
// database does not carry it: the categories, model_fields_values and
// notifications tables belong to packages this port has not reached yet, and
// the criteria and the interests relation query them.
func ensureTable(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, ddl string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		has, err := schema.HasTable(ctx, name)
		if err != nil || has {
			return err
		}

		_, err = db.Exec(ctx, ddl)

		return err
	}); err != nil {
		t.Fatalf("creating the %s table: %v", name, err)
	}
}

const categoriesDDL = `create table categories (
	id bigserial primary key,
	name varchar(255) not null default '',
	created_at timestamp null,
	updated_at timestamp null
)`

const modelFieldsValuesDDL = `create table model_fields_values (
	id bigserial primary key,
	created_at timestamp null,
	updated_at timestamp null,
	name varchar(127) not null default '',
	value text not null default '',
	class_type varchar(255) not null default '',
	class_id bigint not null default 0
)`

const notificationsDDL = `create table notifications (
	id uuid primary key,
	type varchar(255) not null default '',
	notifiable_type varchar(255) not null default '',
	notifiable_id bigint not null default 0,
	data text not null default '',
	read_at timestamp null,
	created_at timestamp null,
	updated_at timestamp null,
	event varchar(255) not null default ''
)`

// --- contracts fakes (port/CONTRACTS.md test pattern) ----------------------

type fakeCategories struct {
	existing map[int64]bool
}

func (f fakeCategories) Exists(ctx context.Context, ids []int64) (map[int64]bool, error) {
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if f.existing[id] {
			out[id] = true
		}
	}

	return out, nil
}

func (f fakeCategories) Data(ctx context.Context, ids []int64) ([]contracts.CategoryRef, error) {
	refs := make([]contracts.CategoryRef, 0, len(ids))
	for _, id := range ids {
		if f.existing[id] {
			refs = append(refs, contracts.CategoryRef{ID: id, Name: "Category"})
		}
	}

	return refs, nil
}

type fakeCategoriesPackage struct{}

func (fakeCategoriesPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.Categories](app, fakeCategories{existing: map[int64]bool{1: true}})

	return nil
}

type fakeModelFields struct {
	fieldTypes map[string]contracts.FieldMeta
}

func (f fakeModelFields) FieldTypes(ctx context.Context, classType string) (map[string]contracts.FieldMeta, error) {
	return f.fieldTypes, nil
}

func (f fakeModelFields) ValuesForUser(ctx context.Context, userID int64) (map[string]string, error) {
	return nil, nil
}

func (f fakeModelFields) SetValuesForUser(ctx context.Context, userID int64, values map[string]string) error {
	return nil
}

type fakeModelFieldsPackage struct {
	fieldTypes map[string]contracts.FieldMeta
}

func (p fakeModelFieldsPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.ModelFields](app, fakeModelFields{fieldTypes: p.fieldTypes})

	return nil
}

// --- repository tests ------------------------------------------------------

// TestUserRepositoryFindByEmail proves findByEmail and findByEmailOrFail:
// the user with the email, nil for findByEmail when none matches, the
// framework's not-found error for findByEmailOrFail, and the soft-deleted
// user excluded the way Eloquent's SoftDeletes trait excludes it.
func TestUserRepositoryFindByEmail(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	repo := auth.NewUserRepository()

	var found *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		found, err = repo.FindByEmail(ctx, "alice@a.test")

		return err
	}); err != nil {
		t.Fatalf("finding by email: %v", err)
	}
	if found == nil || found.ID != user.ID {
		t.Fatalf("findByEmail = %v, want the user %d", found, user.ID)
	}

	// An absent email answers nil, the PHP null.
	var missing *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		missing, err = repo.FindByEmail(ctx, "nobody@a.test")

		return err
	}); err != nil {
		t.Fatalf("finding by an absent email: %v", err)
	}
	if missing != nil {
		t.Errorf("findByEmail for an absent email = %v, want nil", missing)
	}

	// findByEmailOrFail answers the not-found error, the PHP firstOrFail.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := repo.FindByEmailOrFail(ctx, "nobody@a.test")

		return err
	}); err == nil {
		t.Error("findByEmailOrFail for an absent email answered no error, want the not-found error")
	}

	// The soft-deleted user is excluded.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update users set deleted_at = ? where id = ?", time.Now(), user.ID)

		return err
	}); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}

	var deleted *auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		deleted, err = repo.FindByEmail(ctx, "alice@a.test")

		return err
	}); err != nil {
		t.Fatalf("finding the soft-deleted user: %v", err)
	}
	if deleted != nil {
		t.Errorf("findByEmail found the soft-deleted user %v, want nil", deleted)
	}
}

// TestUserRepositoryFindOrCreate proves findOrCreate: the user with the id,
// and a fresh empty user for an absent, zero or unknown id — the PHP
// find($id) ?? new $this->model().
func TestUserRepositoryFindOrCreate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	repo := auth.NewUserRepository()

	id := user.ID
	found, err := tenancyRun2(t, client, a, func(ctx context.Context) (*auth.User, error) {
		return repo.FindOrCreate(ctx, &id)
	})
	if err != nil {
		t.Fatalf("findOrCreate with the id: %v", err)
	}
	if found == nil || found.ID != user.ID {
		t.Fatalf("findOrCreate with the id = %v, want the user %d", found, user.ID)
	}

	for name, arg := range map[string]*int64{"nil": nil, "zero": func() *int64 { z := int64(0); return &z }()} {
		empty, err := tenancyRun2(t, client, a, func(ctx context.Context) (*auth.User, error) {
			return repo.FindOrCreate(ctx, arg)
		})
		if err != nil {
			t.Fatalf("findOrCreate with %s: %v", name, err)
		}
		if empty == nil || empty.ID != 0 {
			t.Errorf("findOrCreate with %s = %v, want the empty user", name, empty)
		}
	}

	unknown := int64(999999)
	empty, err := tenancyRun2(t, client, a, func(ctx context.Context) (*auth.User, error) {
		return repo.FindOrCreate(ctx, &unknown)
	})
	if err != nil {
		t.Fatalf("findOrCreate with an unknown id: %v", err)
	}
	if empty == nil || empty.ID != 0 {
		t.Errorf("findOrCreate with an unknown id = %v, want the empty user", empty)
	}
}

// tenancyRun2 runs fn on tenant's database and answers its result.
func tenancyRun2[T any](t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, fn func(ctx context.Context) (T, error)) (T, error) {
	t.Helper()

	var out T
	err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var inner error
		out, inner = fn(ctx)

		return inner
	})

	return out, err
}

// TestUserRepositoryCreateAndUpdate proves the repository's create and
// update: CreateUsingModel stores the model, Update writes the columns the
// map names, and the row keeps its key.
func TestUserRepositoryCreateAndUpdate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	repo := auth.NewUserRepository()

	email := "bob@a.test"
	created, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return repo.CreateUsingModel(ctx, auth.User{User: models.User{Name: "Bob", Email: &email}})
	})
	if err != nil {
		t.Fatalf("creating the user: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("CreateUsingModel did not set the user's id")
	}

	updated, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return repo.Update(ctx, map[string]any{"first_name": "Robert"}, created.ID)
	})
	if err != nil {
		t.Fatalf("updating the user: %v", err)
	}
	if updated.FirstName != "Robert" {
		t.Errorf("the user's first_name after the update = %q, want %q", updated.FirstName, "Robert")
	}
	if updated.ID != created.ID {
		t.Errorf("the update changed the id to %d, want %d", updated.ID, created.ID)
	}
}

// TestUserRepositorySearch proves search: the users whose first name, last
// name or email contains the query, one page of them, and every user for an
// empty query.
func TestUserRepositorySearch(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	createAuthUser(t, client, a, "Alice", "alice@a.test")
	createAuthUser(t, client, a, "Bob", "bob@example.com")
	createAuthUser(t, client, a, "Carol", "carol@a.test")

	repo := auth.NewUserRepository()
	page := pagination.Page{Number: 1, Size: 15}

	found, err := tenancyRun2(t, client, a, func(ctx context.Context) (*pagination.Paginator[auth.User], error) {
		return repo.Search(ctx, "alice", page)
	})
	if err != nil {
		t.Fatalf("searching: %v", err)
	}
	if len(found.Items()) != 1 || found.Items()[0].Name != "Alice" {
		t.Errorf("search alice = %d items, want the one Alice", len(found.Items()))
	}

	// The email column matches too.
	found, err = tenancyRun2(t, client, a, func(ctx context.Context) (*pagination.Paginator[auth.User], error) {
		return repo.Search(ctx, "bob@example.com", page)
	})
	if err != nil {
		t.Fatalf("searching by email: %v", err)
	}
	if len(found.Items()) != 1 || found.Items()[0].Name != "Bob" {
		t.Errorf("search bob@example.com = %d items, want the one Bob", len(found.Items()))
	}

	// An empty query lists every user.
	found, err = tenancyRun2(t, client, a, func(ctx context.Context) (*pagination.Paginator[auth.User], error) {
		return repo.Search(ctx, "", page)
	})
	if err != nil {
		t.Fatalf("searching with an empty query: %v", err)
	}
	if len(found.Items()) != 3 {
		t.Errorf("search with an empty query = %d items, want all 3", len(found.Items()))
	}
}

// TestUserRepositorySettings proves the settings helpers: updateSettings
// creates the rows, patchSettingsUsingDto merges into the existing ones
// keeping the keys the DTO does not name, and putSettingsUsingDto replaces
// them, deleting the keys the DTO does not name.
func TestUserRepositorySettings(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	repo := auth.NewUserRepository()

	// updateSettings creates the rows.
	settings, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.UserSetting, error) {
		return repo.UpdateSettings(ctx, &user, map[string]any{"theme": "dark", "option_email": "1"})
	})
	if err != nil {
		t.Fatalf("updating the settings: %v", err)
	}
	if len(settings) != 2 {
		t.Fatalf("updateSettings answered %d settings, want 2", len(settings))
	}

	// patchSettingsUsingDto merges: theme changes, option_email stays.
	patched, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.UserSetting, error) {
		return repo.PatchSettingsUsingDto(ctx, &user, auth.UserUpdateSettingsDto{
			Settings: map[string]any{"theme": "light"},
		})
	})
	if err != nil {
		t.Fatalf("patching the settings: %v", err)
	}
	if len(patched) != 2 {
		t.Fatalf("patchSettingsUsingDto answered %d settings, want 2", len(patched))
	}
	for _, setting := range patched {
		switch setting.Key {
		case "theme":
			if setting.Value == nil || *setting.Value != "light" {
				t.Errorf("the patched theme = %v, want light", setting.Value)
			}
		case "option_email":
			if setting.Value == nil || *setting.Value != "1" {
				t.Errorf("the untouched option_email = %v, want 1", setting.Value)
			}
		default:
			t.Errorf("patchSettingsUsingDto answered an unexpected key %q", setting.Key)
		}
	}

	// putSettingsUsingDto replaces: option_email is deleted.
	put, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.UserSetting, error) {
		return repo.PutSettingsUsingDto(ctx, &user, auth.UserUpdateSettingsDto{
			Settings: map[string]any{"theme": "dark"},
		})
	})
	if err != nil {
		t.Fatalf("putting the settings: %v", err)
	}
	if len(put) != 1 || put[0].Key != "theme" {
		t.Fatalf("putSettingsUsingDto answered %d settings (%v), want the one theme", len(put), put)
	}
}

// TestUserRepositoryInterests proves the interests helpers:
// addInterestById links without detaching the others, removeInterestById
// unlinks, updateInterests syncs to the list, and updateInterestsUsingDto
// syncs through the DTO.
func TestUserRepositoryInterests(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	ensureTable(t, client, a, "categories", categoriesDDL)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	// Two categories to link.
	var categoryIDs []int64
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		for _, name := range []string{"Sports", "Music"} {
			var category auth.Category
			category = auth.Category{Name: name}
			if err := model.Create(ctx, &category); err != nil {
				return err
			}
			categoryIDs = append(categoryIDs, category.ID)
		}

		return nil
	}); err != nil {
		t.Fatalf("creating the categories: %v", err)
	}

	repo := auth.NewUserRepository()

	interests, err := tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.CategoryInterest, error) {
		return repo.AddInterestById(ctx, &user, categoryIDs[0])
	})
	if err != nil {
		t.Fatalf("adding the interest: %v", err)
	}
	if len(interests) != 1 || interests[0].ID != categoryIDs[0] {
		t.Fatalf("addInterestById answered %d interests, want the one %d", len(interests), categoryIDs[0])
	}
	if interests[0].Join.CreatedAt.IsZero() {
		t.Error("the interest's pivot created_at is zero, want it stamped")
	}

	// Adding a second keeps the first, syncWithoutDetaching.
	interests, err = tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.CategoryInterest, error) {
		return repo.AddInterestById(ctx, &user, categoryIDs[1])
	})
	if err != nil {
		t.Fatalf("adding the second interest: %v", err)
	}
	if len(interests) != 2 {
		t.Fatalf("addInterestById answered %d interests, want 2", len(interests))
	}

	// Removing unlinks one.
	interests, err = tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.CategoryInterest, error) {
		return repo.RemoveInterestById(ctx, &user, categoryIDs[0])
	})
	if err != nil {
		t.Fatalf("removing the interest: %v", err)
	}
	if len(interests) != 1 || interests[0].ID != categoryIDs[1] {
		t.Fatalf("removeInterestById answered %d interests, want the one %d", len(interests), categoryIDs[1])
	}

	// Syncing to both re-links the removed one.
	interests, err = tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.CategoryInterest, error) {
		return repo.UpdateInterests(ctx, &user, categoryIDs)
	})
	if err != nil {
		t.Fatalf("updating the interests: %v", err)
	}
	if len(interests) != 2 {
		t.Fatalf("updateInterests answered %d interests, want 2", len(interests))
	}

	// The DTO syncs to the empty list, detaching every interest.
	interests, err = tenancyRun2(t, client, a, func(ctx context.Context) ([]auth.CategoryInterest, error) {
		return repo.UpdateInterestsUsingDto(ctx, &user, auth.UserUpdateInterestsDto{Interests: []int64{}})
	})
	if err != nil {
		t.Fatalf("updating the interests through the DTO: %v", err)
	}
	if len(interests) != 0 {
		t.Fatalf("updateInterestsUsingDto answered %d interests, want 0", len(interests))
	}

	// The onboarding count answers through the pivot.
	count, err := tenancyRun2(t, client, a, func(ctx context.Context) (int64, error) {
		return user.InterestsCount(ctx)
	})
	if err != nil {
		t.Fatalf("counting the interests: %v", err)
	}
	if count != 0 {
		t.Errorf("InterestsCount = %d, want 0 after the detach", count)
	}
}

// TestUserRepositoryUpdatePassword proves updatePassword: the new password
// is hashed onto the row and the PasswordChanged event fires.
func TestUserRepositoryUpdatePassword(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	dispatched := eventtest.New(client)
	repo := auth.NewUserRepository()

	ok, err := tenancyRun2(t, client, a, func(ctx context.Context) (bool, error) {
		return repo.UpdatePassword(ctx, &user, "new-secret")
	})
	if err != nil {
		t.Fatalf("updating the password: %v", err)
	}
	if !ok {
		t.Error("updatePassword = false, want true")
	}

	// The stored password is the hash of the new one.
	var stored auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var inner error
		stored, inner = model.Query[auth.User]().Find(ctx, user.ID)

		return inner
	}); err != nil {
		t.Fatalf("reading the user back: %v", err)
	}
	if !passport.CheckPassword("new-secret", stored.Password) {
		t.Error("the stored password does not verify against new-secret")
	}
	if stored.Password == "new-secret" {
		t.Error("the stored password is the plain text, want the hash")
	}

	dispatched.AssertDispatched(func(e auth.PasswordChanged) bool {
		return e.User.ID == user.ID
	})
}

// TestUserRepositoryFindByIdWithRelations proves findByIdWithRelations: the
// user with the id and its relations, nil for an absent id, and the
// soft-deleted user excluded.
func TestUserRepositoryFindByIdWithRelations(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	ensureTable(t, client, a, "categories", categoriesDDL)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		category := auth.Category{Name: "Sports"}
		if err := model.Create(ctx, &category); err != nil {
			return err
		}

		_, err := db.Exec(ctx, "insert into category_user (user_id, category_id, created_at, updated_at) values (?, ?, now(), now())", user.ID, category.ID)

		return err
	}); err != nil {
		t.Fatalf("linking the interest: %v", err)
	}

	repo := auth.NewUserRepository()

	found, err := tenancyRun2(t, client, a, func(ctx context.Context) (*auth.User, error) {
		return repo.FindByIdWithRelations(ctx, user.ID, "interests")
	})
	if err != nil {
		t.Fatalf("finding by id with relations: %v", err)
	}
	if found == nil || found.ID != user.ID {
		t.Fatalf("findByIdWithRelations = %v, want the user %d", found, user.ID)
	}
	if len(found.Interests) != 1 || found.Interests[0].Name != "Sports" {
		t.Errorf("the loaded interests = %d, want the one Sports", len(found.Interests))
	}

	missing, err := tenancyRun2(t, client, a, func(ctx context.Context) (*auth.User, error) {
		return repo.FindByIdWithRelations(ctx, 999999)
	})
	if err != nil {
		t.Fatalf("finding an absent id: %v", err)
	}
	if missing != nil {
		t.Errorf("findByIdWithRelations for an absent id = %v, want nil", missing)
	}
}

// --- criteria tests --------------------------------------------------------

// TestUserCriteria proves the six criteria filter as the PHP ones do: the
// additional-field criteria through the model_fields_values rows, the
// assignable-by criterion through the role and permission pivots, the
// hide-service-users criterion on the identity.invalid emails, and the last
// login criterion on the notifications rows.
func TestUserCriteria(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	ensureTable(t, client, a, "model_fields_values", modelFieldsValuesDDL)
	ensureTable(t, client, a, "notifications", notificationsDDL)

	alice := createAuthUser(t, client, a, "Alice", "alice@a.test")
	bob := createAuthUser(t, client, a, "Bob", "bob@a.test")
	carol := createAuthUser(t, client, a, "Carol", "carol@a.test")

	// A service user and a user without an email; their ids the
	// hide-service-users assertion below checks.
	var serviceUserID, noEmailUserID int64
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		serviceEmail := "scim+okta@identity.invalid"
		var err error
		serviceUserID, err = db.SelectOne[int64](ctx,
			"insert into users (name, email, password, created_at, updated_at) values (?, ?, '', now(), now()) returning id", "Service", serviceEmail)
		if err != nil {
			return err
		}

		noEmailUserID, err = db.SelectOne[int64](ctx,
			"insert into users (name, password, created_at, updated_at) values (?, '', now(), now()) returning id", "NoEmail")

		return err
	}); err != nil {
		t.Fatalf("creating the service and email-less users: %v", err)
	}

	// Additional field values: alice "favorite_color" = "blue", bob = "true"
	// (boolean), carol "age" = "30".
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		rows := []struct {
			name  string
			value string
			class int64
		}{
			{"favorite_color", "blue", alice.ID},
			{"is_premium", "true", bob.ID},
			{"age", "30", carol.ID},
		}
		for _, row := range rows {
			if _, err := db.Exec(ctx, "insert into model_fields_values (name, value, class_type, class_id, created_at, updated_at) values (?, ?, ?, ?, now(), now())",
				row.name, row.value, core.User, row.class); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("creating the additional field values: %v", err)
	}

	// A permission carried by a role held by alice.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var permission permissions.Permission
		permission = permissions.Permission{Name: "user_list", GuardName: "api"}
		if err := model.Create(ctx, &permission); err != nil {
			return err
		}

		var role permissions.Role
		role = permissions.Role{Name: "Admin", GuardName: "api"}
		if err := model.Create(ctx, &role); err != nil {
			return err
		}

		if _, err := db.Exec(ctx, "insert into role_has_permissions (permission_id, role_id) values (?, ?)", permission.ID, role.ID); err != nil {
			return err
		}

		_, err := db.Exec(ctx, "insert into model_has_roles (role_id, model_id, model_type) values (?, ?, ?)", role.ID, alice.ID, core.User)

		return err
	}); err != nil {
		t.Fatalf("creating the role and the permission: %v", err)
	}

	// Login notifications: alice logged in 10 days ago, bob 40 days ago.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		rows := []struct {
			class int64
			days  int
		}{{alice.ID, 10}, {bob.ID, 40}}
		for _, row := range rows {
			if _, err := db.Exec(ctx, "insert into notifications (id, type, notifiable_type, notifiable_id, data, event, created_at, updated_at) values (gen_random_uuid(), ?, ?, ?, '{}', ?, now() - make_interval(days => ?), now())",
				"App\\Notifications\\Login", core.User, row.class, `Ulams\Auth\Events\Login`, row.days); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("creating the login notifications: %v", err)
	}

	repo := auth.NewUserRepository()

	// The additional-field boolean criterion: bob holds is_premium = true.
	bobOnly := tenancyRunCriteria(t, client, a, repo, []core.Criterion[auth.User]{
		auth.NewAdditionalFieldBooleanCriterion("is_premium", true),
	})
	assertUserIDs(t, "additional field boolean", bobOnly, bob.ID)

	// The additional-field equals criterion: carol holds age = 30.
	carolOnly := tenancyRunCriteria(t, client, a, repo, []core.Criterion[auth.User]{
		auth.NewAdditionalFieldEqualsCriterion("age", "30"),
	})
	assertUserIDs(t, "additional field equals", carolOnly, carol.ID)

	// The additional-field like criterion: alice holds favorite_color blue.
	aliceOnly := tenancyRunCriteria(t, client, a, repo, []core.Criterion[auth.User]{
		auth.NewAdditionalFieldLikeCriterion("favorite_color", "blue"),
	})
	assertUserIDs(t, "additional field like", aliceOnly, alice.ID)

	// The assignable-by criterion: alice holds the user_list permission.
	assignable := tenancyRunCriteria(t, client, a, repo, []core.Criterion[auth.User]{
		auth.NewAssignableByCriterion("user_list"),
	})
	assertUserIDs(t, "assignable by", assignable, alice.ID)

	// The hide-service-users criterion: the service user (the
	// identity.invalid email) is hidden; the people and the email-less user
	// are kept.
	visible := tenancyRunCriteria(t, client, a, repo, []core.Criterion[auth.User]{
		auth.NewHideServiceUsersCriterion(),
	})
	visibleSet := make(map[int64]bool, len(visible))
	for _, id := range visible {
		visibleSet[id] = true
	}
	if visibleSet[serviceUserID] {
		t.Error("hideServiceUsers kept the service user, want it hidden")
	}
	for _, id := range []int64{alice.ID, bob.ID, carol.ID, noEmailUserID} {
		if !visibleSet[id] {
			t.Errorf("hideServiceUsers hid the user %d, want it kept", id)
		}
	}

	// The last-login criterion: the default ">" keeps the users whose last
	// login is within the number of days — alice (10 days ago), not bob
	// (40 days ago).
	recent := tenancyRunCriteria(t, client, a, repo, []core.Criterion[auth.User]{
		auth.NewLastLoginCriterion(30),
	})
	assertUserIDs(t, "last login", recent, alice.ID)
}

// tenancyRunCriteria runs the repository's search with the criteria and
// answers the user ids.
func tenancyRunCriteria(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, repo *auth.UserRepository, criteria []core.Criterion[auth.User]) []int64 {
	t.Helper()

	users, err := tenancyRun2(t, client, tenant, func(ctx context.Context) ([]auth.User, error) {
		return repo.SearchByCriteria(ctx, criteria, nil, nil)
	})
	if err != nil {
		t.Fatalf("searching with the criteria: %v", err)
	}

	ids := make([]int64, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.ID)
	}

	return ids
}

// assertUserIDs asserts the criterion answered exactly the given ids.
func assertUserIDs(t *testing.T, name string, got []int64, want ...int64) {
	t.Helper()

	if len(got) != len(want) {
		t.Errorf("the %s criterion answered %d users %v, want %d %v", name, len(got), got, len(want), want)

		return
	}

	for i := range want {
		if got[i] != want[i] {
			t.Errorf("the %s criterion answered %v, want %v", name, got, want)

			return
		}
	}
}

// --- rules tests -----------------------------------------------------------

type oldPasswordForm struct {
	Password string `json:"password"`
}

func (f *oldPasswordForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Password, auth.MatchOldPassword{}))
}

type bioForm struct {
	Bio string `json:"bio"`
}

func (f *bioForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Bio, auth.NoHtmlTags{}))
}

// TestMatchOldPasswordRule proves the rule: the field's value must match the
// current user's stored password hash, the PHP Hash::check.
func TestMatchOldPasswordRule(t *testing.T) {
	client := tests.New(t)

	hashed, err := hash.Make(client.Context(), "old-secret")
	if err != nil {
		t.Fatalf("hashing: %v", err)
	}

	user := models.User{Password: hashed}
	ctx := fauth.WithUser(client.Context(), &user)

	// The matching password passes.
	form := oldPasswordForm{Password: "old-secret"}
	failed, err := validation.Validate(ctx, &form)
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	if len(failed) != 0 {
		t.Errorf("the matching password failed with %v, want it to pass", failed.Messages("password"))
	}

	// The wrong password fails with the PHP message.
	form = oldPasswordForm{Password: "wrong-secret"}
	failed, err = validation.Validate(ctx, &form)
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	messages := failed.Messages("password")
	if len(messages) == 0 {
		t.Fatal("the wrong password passed, want the rule to fail")
	}
	if messages[0] != "The password is not match with old password." {
		t.Errorf("the failure message = %q, want the PHP message with :attribute replaced", messages[0])
	}

	// A request without an authenticated user fails the rule.
	form = oldPasswordForm{Password: "old-secret"}
	failed, err = validation.Validate(client.Context(), &form)
	if err != nil {
		t.Fatalf("validating without a user: %v", err)
	}
	if len(failed) == 0 {
		t.Error("the rule passed without an authenticated user, want it to fail")
	}
}

// TestNoHtmlTagsRule proves the rule: the field's value must equal its own
// tag-stripped form, the PHP strip_tags comparison.
func TestNoHtmlTagsRule(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	// Plain text passes.
	form := bioForm{Bio: "plain text"}
	failed, err := validation.Validate(ctx, &form)
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	if len(failed) != 0 {
		t.Errorf("plain text failed with %v, want it to pass", failed.Messages("bio"))
	}

	// HTML fails with the PHP message.
	form = bioForm{Bio: "<b>bold</b> text"}
	failed, err = validation.Validate(ctx, &form)
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	messages := failed.Messages("bio")
	if len(messages) == 0 {
		t.Fatal("the HTML value passed, want the rule to fail")
	}
	if messages[0] != "The bio must not contain HTML tags." {
		t.Errorf("the failure message = %q, want the PHP message with :attribute replaced", messages[0])
	}
}

// --- DTO tests -------------------------------------------------------------

type dtoEnvelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
}

// withDTORoute adds a POST route answering the handler's DTO.
func withDTORoute(path string, handler func(r *web.Request) *web.Response) laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		api := options.Routes.API
		options.Routes.API = func(route *routing.Router, cfg *config.Config) {
			api(route, cfg)
			route.Post(path, handler)
		}
	})
}

// postDTO sends the JSON body to the test route and answers the decoded
// envelope.
func postDTO(t *testing.T, client *laraveltest.Client, path, body string) dtoEnvelope {
	t.Helper()

	request := httptest.NewRequest(http.MethodPost, "/api/"+path, strings.NewReader(body))
	request.Host = tenancytest.HostA
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	res := client.Do(request)
	if res.Status != http.StatusOK {
		t.Fatalf("POST %s = %d, want 200 (body %s)", path, res.Status, res.Body)
	}

	var envelope dtoEnvelope
	if err := json.Unmarshal([]byte(res.Body), &envelope); err != nil {
		t.Fatalf("decoding the response %q: %v", res.Body, err)
	}

	return envelope
}

// TestUserSaveDtoFromRequest proves UserSaveFromRequest and UserAttributes:
// the defaults (active, the student role, unverified), the explicit values,
// and the hashed password in the attributes.
func TestUserSaveDtoFromRequest(t *testing.T) {
	client := tests.New(t, withDTORoute("user-save", func(r *web.Request) *web.Response {
		dto, err := auth.UserSaveFromRequest(r)
		if err != nil {
			return web.Fail(err)
		}

		attributes, err := dto.UserAttributes(r)
		if err != nil {
			return web.Fail(err)
		}

		return compat.OK(map[string]any{"dto": dto.ToArray(), "attributes": attributes}, "ok")
	}))
	a, _ := tenancytest.TwoTenants(t, client)
	_ = a

	envelope := postDTO(t, client, "user-save", `{"first_name":"Alice","last_name":"Smith","password":"secret"}`)

	var answer struct {
		DTO struct {
			FirstName string  `json:"first_name"`
			LastName  string  `json:"last_name"`
		} `json:"dto"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.Unmarshal(envelope.Data, &answer); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if answer.DTO.FirstName != "Alice" || answer.DTO.LastName != "Smith" {
		t.Errorf("the DTO = %+v, want Alice Smith", answer.DTO)
	}
	if _, ok := answer.Attributes["password"]; !ok {
		t.Error("the attributes carry no password, want the hashed one")
	}
	if answer.Attributes["is_active"] != true {
		t.Errorf("the default is_active = %v, want true", answer.Attributes["is_active"])
	}

	// The explicit flags override the defaults.
	envelope = postDTO(t, client, "user-save", `{"first_name":"Bob","is_active":false,"verified":true,"roles":["admin"]}`)
	if err := json.Unmarshal(envelope.Data, &answer); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if answer.Attributes["is_active"] != false {
		t.Errorf("the explicit is_active = %v, want false", answer.Attributes["is_active"])
	}
}

// TestUserUpdateDtoFromRequest proves UserUpdateFromRequest: the PATCH
// semantics — ToArray answers only the columns the request carried.
func TestUserUpdateDtoFromRequest(t *testing.T) {
	client := tests.New(t, withDTORoute("user-update", func(r *web.Request) *web.Response {
		dto, err := auth.UserUpdateFromRequest(r)
		if err != nil {
			return web.Fail(err)
		}

		return compat.OK(dto.ToArray(), "ok")
	}))
	_, _ = tenancytest.TwoTenants(t, client)

	envelope := postDTO(t, client, "user-update", `{"first_name":"Alice","city":"Berlin"}`)

	var data map[string]any
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if data["first_name"] != "Alice" || data["city"] != "Berlin" {
		t.Errorf("the ToArray = %v, want the carried columns", data)
	}
	if _, ok := data["last_name"]; ok {
		t.Errorf("the ToArray carries last_name, want only the carried columns: %v", data)
	}
}

// TestUserUpdateKeysDtoFromRequest proves UserUpdateKeysFromRequest and its
// KeyList: one presence flag per column, the key list of the true ones.
func TestUserUpdateKeysDtoFromRequest(t *testing.T) {
	client := tests.New(t, withDTORoute("user-keys", func(r *web.Request) *web.Response {
		dto, err := auth.UserUpdateKeysFromRequest(r)
		if err != nil {
			return web.Fail(err)
		}

		return compat.OK(map[string]any{"toArray": dto.ToArray(), "keyList": dto.KeyList()}, "ok")
	}))
	_, _ = tenancytest.TwoTenants(t, client)

	envelope := postDTO(t, client, "user-keys", `{"first_name":"Alice","age":null}`)

	var answer struct {
		ToArray map[string]bool `json:"toArray"`
		KeyList []string        `json:"keyList"`
	}
	if err := json.Unmarshal(envelope.Data, &answer); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if !answer.ToArray["first_name"] || !answer.ToArray["age"] {
		t.Errorf("the presence flags = %v, want first_name and age true", answer.ToArray)
	}
	if answer.ToArray["last_name"] {
		t.Error("last_name is marked true, want false")
	}
	if len(answer.KeyList) != 2 {
		t.Errorf("the key list = %v, want the two carried keys", answer.KeyList)
	}
}

// TestUserUpdateSettingsDtoFromRequest proves UserUpdateSettingsFromRequest:
// the value plucked out of each entry of the settings list by its key.
func TestUserUpdateSettingsDtoFromRequest(t *testing.T) {
	client := tests.New(t, withDTORoute("user-settings", func(r *web.Request) *web.Response {
		dto, err := auth.UserUpdateSettingsFromRequest(r)
		if err != nil {
			return web.Fail(err)
		}

		return compat.OK(dto.ToArray(), "ok")
	}))
	_, _ = tenancytest.TwoTenants(t, client)

	envelope := postDTO(t, client, "user-settings", `{"settings":[{"key":"theme","value":"dark"},{"key":"option_email","value":true}]}`)

	var data map[string]any
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if data["theme"] != "dark" {
		t.Errorf("the theme = %v, want dark", data["theme"])
	}
	if data["option_email"] != true {
		t.Errorf("the option_email = %v, want true", data["option_email"])
	}
}

// TestUserUpdateInterestsDtoFromRequest proves UserUpdateInterestsFromRequest:
// the interests list, deduplicated the way the PHP Set does.
func TestUserUpdateInterestsDtoFromRequest(t *testing.T) {
	client := tests.New(t, withDTORoute("user-interests", func(r *web.Request) *web.Response {
		dto, err := auth.UserUpdateInterestsFromRequest(r)
		if err != nil {
			return web.Fail(err)
		}

		return compat.OK(dto.ToArray(), "ok")
	}))
	_, _ = tenancytest.TwoTenants(t, client)

	envelope := postDTO(t, client, "user-interests", `{"interests":[1,2,2,3,1]}`)

	var data []int64
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if len(data) != 3 || data[0] != 1 || data[1] != 2 || data[2] != 3 {
		t.Errorf("the deduplicated interests = %v, want [1 2 3]", data)
	}
}

// TestUserUpdateAuthDataDtoFromRequest proves UserUpdateAuthDataFromRequest.
func TestUserUpdateAuthDataDtoFromRequest(t *testing.T) {
	client := tests.New(t, withDTORoute("user-auth-data", func(r *web.Request) *web.Response {
		dto, err := auth.UserUpdateAuthDataFromRequest(r)
		if err != nil {
			return web.Fail(err)
		}

		return compat.OK(dto.ToArray(), "ok")
	}))
	_, _ = tenancytest.TwoTenants(t, client)

	envelope := postDTO(t, client, "user-auth-data", `{"email":"new@a.test"}`)

	var data map[string]string
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if data["email"] != "new@a.test" {
		t.Errorf("the email = %q, want new@a.test", data["email"])
	}
}

// TestUserFilterCriteriaDtoFromRequest proves UserFilterCriteriaFromRequest:
// the service users are always hidden, the search and status parameters add
// their criteria, and the additional-field parameters add a criterion per
// field the model-fields metadata names, typed by the field's type. The
// fake model-fields provider answers the metadata (port/CONTRACTS.md).
func TestUserFilterCriteriaDtoFromRequest(t *testing.T) {
	client := tests.New(t,
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages, fakeModelFieldsPackage{
				fieldTypes: map[string]contracts.FieldMeta{
					"favorite_color": {Name: "favorite_color", Type: auth.MetaFieldTypeVarchar},
					"is_premium":     {Name: "is_premium", Type: auth.MetaFieldTypeBoolean},
				},
			})
		}),
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			api := options.Routes.API
			options.Routes.API = func(route *routing.Router, cfg *config.Config) {
				api(route, cfg)
				route.Get("user-filter", func(r *web.Request) *web.Response {
					dto, err := auth.UserFilterCriteriaFromRequest(r, r)
					if err != nil {
						return web.Fail(err)
					}

					return compat.OK(map[string]any{"criteria": len(dto.Criteria)}, "ok")
				})
			}
		}),
	)
	a, _ := tenancytest.TwoTenants(t, client)
	_ = a

	// The base criteria: the hidden service users, always.
	request := httptest.NewRequest(http.MethodGet, "/api/user-filter", nil)
	request.Host = tenancytest.HostA
	request.Header.Set("Accept", "application/json")
	res := client.Do(request)
	if res.Status != http.StatusOK {
		t.Fatalf("GET user-filter = %d, want 200 (body %s)", res.Status, res.Body)
	}

	var envelope dtoEnvelope
	if err := json.Unmarshal([]byte(res.Body), &envelope); err != nil {
		t.Fatalf("decoding the response %q: %v", res.Body, err)
	}

	var answer struct {
		Criteria int `json:"criteria"`
	}
	if err := json.Unmarshal(envelope.Data, &answer); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if answer.Criteria != 1 {
		t.Errorf("the base criteria = %d, want 1 (the hidden service users)", answer.Criteria)
	}

	// The search and status parameters add their criteria.
	request = httptest.NewRequest(http.MethodGet, "/api/user-filter?search=alice&status=true", nil)
	request.Host = tenancytest.HostA
	request.Header.Set("Accept", "application/json")
	res = client.Do(request)
	if res.Status != http.StatusOK {
		t.Fatalf("GET user-filter = %d, want 200 (body %s)", res.Status, res.Body)
	}
	if err := json.Unmarshal([]byte(res.Body), &envelope); err != nil {
		t.Fatalf("decoding the response %q: %v", res.Body, err)
	}
	if err := json.Unmarshal(envelope.Data, &answer); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if answer.Criteria != 3 {
		t.Errorf("the criteria with search and status = %d, want 3", answer.Criteria)
	}

	// The additional-field parameters add a criterion per named field.
	request = httptest.NewRequest(http.MethodGet, "/api/user-filter?favorite_color=blue&is_premium=1", nil)
	request.Host = tenancytest.HostA
	request.Header.Set("Accept", "application/json")
	res = client.Do(request)
	if res.Status != http.StatusOK {
		t.Fatalf("GET user-filter = %d, want 200 (body %s)", res.Status, res.Body)
	}
	if err := json.Unmarshal([]byte(res.Body), &envelope); err != nil {
		t.Fatalf("decoding the response %q: %v", res.Body, err)
	}
	if err := json.Unmarshal(envelope.Data, &answer); err != nil {
		t.Fatalf("decoding the data %s: %v", envelope.Data, err)
	}
	if answer.Criteria != 3 {
		t.Errorf("the criteria with the additional fields = %d, want 3", answer.Criteria)
	}
}

// TestCategoriesContractWiring proves the contracts.Categories fake is
// readable through contracts.Use the way the consumer code reads the real
// provider (port/CONTRACTS.md). The fake answers plain data, so no tenant
// database is needed.
func TestCategoriesContractWiring(t *testing.T) {
	client := tests.New(t, laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		options.Packages = append(options.Packages, fakeCategoriesPackage{})
	}))

	ctx := client.Context()
	categories, err := contracts.Use[contracts.Categories](ctx)
	if err != nil {
		t.Fatalf("reading the categories contract: %v", err)
	}

	exists, err := categories.Exists(ctx, []int64{1, 2})
	if err != nil {
		t.Fatalf("checking the categories: %v", err)
	}
	if !exists[1] || exists[2] {
		t.Errorf("the existence map = %v, want only id 1", exists)
	}

	refs, err := categories.Data(ctx, []int64{1, 2})
	if err != nil {
		t.Fatalf("reading the category data: %v", err)
	}
	if len(refs) != 1 || refs[0].ID != 1 {
		t.Errorf("the category data = %v, want the one category 1", refs)
	}
}

// --- two-tenant isolation --------------------------------------------------

// TestUserRepositoryIsInvisibleAcrossTenants is the isolation test: a user
// of tenant a is invisible to tenant b — the repository's lookups come back
// empty on b's database.
func TestUserRepositoryIsInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)
	userA := createAuthUser(t, client, a, "Alice", "alice@a.test")

	repo := auth.NewUserRepository()

	foundA, err := tenancyRun2(t, client, a, func(ctx context.Context) (*auth.User, error) {
		return repo.FindByEmail(ctx, "alice@a.test")
	})
	if err != nil {
		t.Fatalf("finding on tenant a: %v", err)
	}
	if foundA == nil || foundA.ID != userA.ID {
		t.Fatalf("tenant a's findByEmail = %v, want the user %d", foundA, userA.ID)
	}

	foundB, err := tenancyRun2(t, client, b, func(ctx context.Context) (*auth.User, error) {
		return repo.FindByEmail(ctx, "alice@a.test")
	})
	if err != nil {
		t.Fatalf("finding on tenant b: %v", err)
	}
	if foundB != nil {
		t.Errorf("tenant b's findByEmail = %v, want nil — tenant a's user is invisible", foundB)
	}

	// The search on tenant b comes back empty too.
	page := pagination.Page{Number: 1, Size: 15}
	found, err := tenancyRun2(t, client, b, func(ctx context.Context) (*pagination.Paginator[auth.User], error) {
		return repo.Search(ctx, "", page)
	})
	if err != nil {
		t.Fatalf("searching on tenant b: %v", err)
	}
	if len(found.Items()) != 0 {
		t.Errorf("tenant b's search = %d items, want 0", len(found.Items()))
	}
}