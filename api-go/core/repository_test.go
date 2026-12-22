package core_test

// The BaseRepositoryTest port (task 101003): every PHPUnit test method of
// api/packages/core/tests/Features/BaseRepositoryTest.php has a Go
// counterpart here. The PHP fixture is a ten-user set — a "special" user
// with unique names and the country "Old Country" carrying the admin role,
// eight filler users and a last user — created in setUp; the Go fixture
// builds the same ten users through the tenant's database. The PHP mocks
// (tests/Mocks/BaseRepository, UpdateDto, CompareDto) become the
// UserRepository type and the updateDto/compareDto fixtures below. The
// three DTO tests (testPaginatedGetPage, testOrderDtoToArray,
// testPeriodDtoToArray) already live in dtos_test.go.

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/core"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// UserRepository is the Go port of Ulams\Core\Tests\Mocks\BaseRepository:
// the base repository over the user model with the three searchable fields
// the PHP mock names. The PHP mock resolves its model through the container
// and answers getFieldsSearchable; the Go port embeds the generic base type
// and sets the searchable fields (see port/packages/core/deviations.md).
type UserRepository struct {
	core.BaseRepository[models.User]
}

// newUserRepository builds the fixture repository.
func newUserRepository() UserRepository {
	return UserRepository{
		BaseRepository: core.BaseRepository[models.User]{
			FieldsSearchable: []string{"first_name", "last_name", "email"},
		},
	}
}

// updateDto is the Go port of Ulams\Core\Tests\Mocks\UpdateDto: a DTO
// carrying an email and an optional country. The PHP class keeps both
// values private; the Go fixture exports them.
type updateDto struct {
	email   string
	country *string
}

// ToArray is the Go port of UpdateDto::toArray.
func (d updateDto) ToArray() any {
	return map[string]any{"email": d.email, "country": d.country}
}

var _ core.DtoContract = updateDto{}

// compareDto is the Go port of Ulams\Core\Tests\Mocks\CompareDto: an
// UpdateDto that also identifies the row by its email.
type compareDto struct {
	updateDto
}

// Identifier is the Go port of CompareDto::identifier.
func (d compareDto) Identifier() map[string]any {
	return map[string]any{"email": d.email}
}

var _ core.CompareDtoContract = compareDto{}

// repositoryFixture carries the BaseRepositoryTest fixture: the repository
// under test and the special and last users the PHP setUp creates.
type repositoryFixture struct {
	repo     UserRepository
	special  models.User
	lastUser models.User
}

// setupRepositoryFixture builds the PHP setUp's ten users in the tenant:
// the special user (unique names, country "Old Country", the admin role)
// first, then eight filler users, then the last user, so the ids run
// special < fillers < last the way the PHP factory creation order does.
// The roles the PHP TestCase seeds come from core.SeedRoles.
func setupRepositoryFixture(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) repositoryFixture {
	t.Helper()

	f := repositoryFixture{repo: newUserRepository()}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		if err := core.SeedRoles(ctx); err != nil {
			return err
		}

		specialEmail := "special@core.test"
		f.special = models.User{
			Name:      "Special User",
			FirstName: "SpecialFirst",
			LastName:  "SpecialLast",
			Email:     &specialEmail,
			Country:   strPtr("Old Country"),
		}
		if err := model.Create(ctx, &f.special); err != nil {
			return err
		}
		if err := permissions.Assign(ctx, &f.special, string(core.UserRoleAdmin)); err != nil {
			return err
		}

		for i := 1; i <= 8; i++ {
			email := fmt.Sprintf("filler%d@core.test", i)
			filler := models.User{
				Name:      fmt.Sprintf("Filler User %d", i),
				FirstName: fmt.Sprintf("FillerFirst%d", i),
				LastName:  fmt.Sprintf("FillerLast%d", i),
				Email:     &email,
			}
			if err := model.Create(ctx, &filler); err != nil {
				return err
			}
		}

		lastEmail := "last@core.test"
		f.lastUser = models.User{
			Name:      "Last User",
			FirstName: "LastFirst",
			LastName:  "LastLast",
			Email:     &lastEmail,
		}

		return model.Create(ctx, &f.lastUser)
	}); err != nil {
		t.Fatalf("setting up the repository fixture: %v", err)
	}

	return f
}

// runInTenant runs fn in the tenant's context and fails the test on its
// error, the way the PHP tests run against the transaction-wrapped
// connection.
func runInTenant(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, fn func(ctx context.Context) error) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, fn); err != nil {
		t.Fatalf("repository operation: %v", err)
	}
}

// userIDs answers the ids of a row list, for the contains assertions.
func userIDs(rows []models.User) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}

	return ids
}

// ---------------------------------------------------------------------------
// BaseRepositoryTest
// ---------------------------------------------------------------------------

// TestBaseRepositoryPaginate ports BaseRepositoryTest::testPaginate.
func TestBaseRepositoryPaginate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var paginator *pagination.Paginator[models.User]
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		paginator, err = f.repo.Paginate(ctx, 10)

		return err
	})

	if paginator.Total() != 10 {
		t.Errorf("total = %d, want 10", paginator.Total())
	}

	items := paginator.Items()
	if len(items) != 10 {
		t.Fatalf("the page holds %d rows, want 10", len(items))
	}

	ids := userIDs(items)
	if !slices.Contains(ids, f.special.ID) || !slices.Contains(ids, f.lastUser.ID) {
		t.Errorf("the page misses a fixture user: %v", ids)
	}
}

// TestBaseRepositoryAllQuery ports BaseRepositoryTest::testAllQuery.
func TestBaseRepositoryAllQuery(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		q := f.repo.AllQuery(map[string]any{"email": *f.special.Email}, nil, nil)

		var err error
		rows, err = q.Get(ctx)

		return err
	})

	if len(rows) != 1 {
		t.Fatalf("allQuery matched %d rows, want 1", len(rows))
	}
	if *rows[0].Email != *f.special.Email {
		t.Errorf("email = %q, want %q", *rows[0].Email, *f.special.Email)
	}
}

// TestBaseRepositoryAll ports BaseRepositoryTest::testAll.
func TestBaseRepositoryAll(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		rows, err = f.repo.All(ctx, map[string]any{}, nil, nil, []string{"*"}, "desc", "id")

		return err
	})

	if len(rows) != 10 {
		t.Fatalf("all answered %d rows, want 10", len(rows))
	}
	if *rows[0].Email != *f.lastUser.Email {
		t.Errorf("first email = %q, want the last user's %q", *rows[0].Email, *f.lastUser.Email)
	}
	if *rows[len(rows)-1].Email != *f.special.Email {
		t.Errorf("last email = %q, want the special user's %q", *rows[len(rows)-1].Email, *f.special.Email)
	}
}

// TestBaseRepositoryAllPaginated ports BaseRepositoryTest::testAllPaginated.
func TestBaseRepositoryAllPaginated(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		dto := core.PaginationDto{Skip: intPtr(0), Limit: intPtr(5)}

		var err error
		rows, err = f.repo.AllPaginated(ctx, dto, nil, nil)

		return err
	})

	if len(rows) != 5 {
		t.Fatalf("allPaginated answered %d rows, want 5", len(rows))
	}
	if *rows[0].Email != *f.special.Email {
		t.Errorf("first email = %q, want the special user's %q", *rows[0].Email, *f.special.Email)
	}
	if *rows[len(rows)-1].Email == *f.lastUser.Email {
		t.Errorf("the page reaches the last user: %q", *rows[len(rows)-1].Email)
	}

	runInTenant(t, client, a, func(ctx context.Context) error {
		dto := core.PaginationDto{Limit: intPtr(10)}

		var err error
		rows, err = f.repo.AllPaginated(ctx, dto, nil, nil)

		return err
	})

	if len(rows) != 10 {
		t.Fatalf("allPaginated without a skip answered %d rows, want 10", len(rows))
	}
}

// TestBaseRepositoryAllWithOrder ports BaseRepositoryTest::testAllWithOrder.
func TestBaseRepositoryAllWithOrder(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		rows, err = f.repo.AllWithOrder(ctx, nil, intPtr(0), intPtr(5), strPtr("id"), "desc", nil)

		return err
	})

	if len(rows) != 5 {
		t.Fatalf("allWithOrder answered %d rows, want 5", len(rows))
	}
	if *rows[0].Email != *f.lastUser.Email {
		t.Errorf("first email = %q, want the last user's %q", *rows[0].Email, *f.lastUser.Email)
	}
	if *rows[len(rows)-1].Email == *f.special.Email {
		t.Errorf("the page reaches the special user: %q", *rows[len(rows)-1].Email)
	}
}

// TestBaseRepositoryAllInUserContextQuery ports
// BaseRepositoryTest::testAllInUserContextQuery.
func TestBaseRepositoryAllInUserContextQuery(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		q := f.repo.AllInUserContextQuery(&f.special, nil, nil, nil, nil, "id")

		var err error
		rows, err = q.Get(ctx)

		return err
	})

	if len(rows) != 1 {
		t.Fatalf("allInUserContextQuery matched %d rows, want 1", len(rows))
	}
	if *rows[0].Email != *f.special.Email {
		t.Errorf("email = %q, want %q", *rows[0].Email, *f.special.Email)
	}
}

// TestBaseRepositoryAllInUserContext ports
// BaseRepositoryTest::testAllInUserContext.
func TestBaseRepositoryAllInUserContext(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		rows, err = f.repo.AllInUserContext(ctx, &f.special, nil, nil, nil, nil, "id")

		return err
	})

	if len(rows) != 1 {
		t.Fatalf("allInUserContext matched %d rows, want 1", len(rows))
	}
	if *rows[0].Email != *f.special.Email {
		t.Errorf("email = %q, want %q", *rows[0].Email, *f.special.Email)
	}
}

// TestBaseRepositoryAllIn ports BaseRepositoryTest::testAllIn.
func TestBaseRepositoryAllIn(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		rows, err = f.repo.AllIn(ctx, "id", []int64{f.special.ID, f.lastUser.ID})

		return err
	})

	if len(rows) != 2 {
		t.Fatalf("allIn matched %d rows, want 2", len(rows))
	}

	ids := userIDs(rows)
	if !slices.Contains(ids, f.special.ID) || !slices.Contains(ids, f.lastUser.ID) {
		t.Errorf("allIn misses a fixture user: %v", ids)
	}
}

// TestBaseRepositoryCreate ports BaseRepositoryTest::testCreate.
func TestBaseRepositoryCreate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var created models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		input := map[string]any{
			"name":       "Created User",
			"first_name": "CreatedFirst",
			"last_name":  "CreatedLast",
			"email":      "created@core.test",
		}

		var err error
		created, err = f.repo.Create(ctx, input)

		return err
	})

	if created.ID == 0 {
		t.Fatal("the created user has no id, so it does not exist")
	}
	if created.Email == nil || *created.Email != "created@core.test" {
		t.Errorf("email = %v, want created@core.test", created.Email)
	}
}

// TestBaseRepositoryCreateAsUser ports BaseRepositoryTest::testCreateAsUser.
// The PHP test notes it makes zero sense for the user model; the port keeps
// it: the user key goes into the input under "id" the way the PHP sets it.
func TestBaseRepositoryCreateAsUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var created models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		// The PHP factory make() answers a user without a key; the Go zero
		// value carries the same key-less state.
		var owner models.User
		input := map[string]any{
			"name":       "Owned User",
			"first_name": "OwnedFirst",
			"last_name":  "OwnedLast",
			"email":      "owned@core.test",
		}

		var err error
		created, err = f.repo.CreateAsUser(ctx, &owner, input, "id")

		return err
	})

	if created.ID == 0 {
		t.Fatal("the created user has no id, so it does not exist")
	}
	if created.Email == nil || *created.Email != "owned@core.test" {
		t.Errorf("email = %v, want owned@core.test", created.Email)
	}
}

// TestBaseRepositoryCreateUsingModel ports
// BaseRepositoryTest::testCreateUsingModel.
func TestBaseRepositoryCreateUsingModel(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var created models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		prepared := models.User{
			Name:      "Model User",
			FirstName: "ModelFirst",
			LastName:  "ModelLast",
			Email:     strPtr("model@core.test"),
		}

		var err error
		created, err = f.repo.CreateUsingModel(ctx, prepared)

		return err
	})

	if created.ID == 0 {
		t.Fatal("the created user has no id, so it does not exist")
	}
	if created.Email == nil || *created.Email != "model@core.test" {
		t.Errorf("email = %v, want model@core.test", created.Email)
	}
}

// TestBaseRepositorySearchByCriteria ports
// BaseRepositoryTest::testSearchByCriteria.
func TestBaseRepositorySearchByCriteria(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		criteria := []core.Criterion[models.User]{
			core.NewEqualCriterion[models.User]("email", *f.special.Email),
		}

		var err error
		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)

		return err
	})

	if len(rows) != 1 {
		t.Fatalf("searchByCriteria matched %d rows, want 1", len(rows))
	}
	if *rows[0].Email != *f.special.Email {
		t.Errorf("email = %q, want %q", *rows[0].Email, *f.special.Email)
	}
}

// TestBaseRepositorySearchByNotNullCriterion ports
// BaseRepositoryTest::testSearchByNotNullCriterion.
func TestBaseRepositorySearchByNotNullCriterion(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		// Null every phone the way the PHP nulls the factory phones.
		if _, err := model.Query[models.User]().
			WhereNotNull("phone").
			Update(ctx, db.Values{"phone": nil}); err != nil {
			return err
		}

		criteria := []core.Criterion[models.User]{
			core.NewNotNullCriterion[models.User]("phone"),
		}

		var err error
		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			t.Fatalf("the not-null search matched %d rows, want 0", len(rows))
		}

		phone := "123123123"
		withPhone := models.User{
			Name:      "Phone User",
			FirstName: "PhoneFirst",
			LastName:  "PhoneLast",
			Email:     strPtr("phone@core.test"),
			Phone:     &phone,
		}
		if err := model.Create(ctx, &withPhone); err != nil {
			return err
		}

		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)

		return err
	})

	if len(rows) != 1 {
		t.Fatalf("the not-null search matched %d rows after the insert, want 1", len(rows))
	}
}

// TestBaseRepositorySearchByWhereCriterion ports
// BaseRepositoryTest::testSearchByWhereCriterion.
func TestBaseRepositorySearchByWhereCriterion(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		if _, err := model.Query[models.User]().
			WhereNotNull("phone").
			Update(ctx, db.Values{"phone": nil}); err != nil {
			return err
		}

		criteria := []core.Criterion[models.User]{
			core.NewWhereCriterion[models.User]("phone", "123123123", "="),
		}

		var err error
		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			t.Fatalf("the where search matched %d rows, want 0", len(rows))
		}

		phone := "123123123"
		withPhone := models.User{
			Name:      "Phone User",
			FirstName: "PhoneFirst",
			LastName:  "PhoneLast",
			Email:     strPtr("phone@core.test"),
			Phone:     &phone,
		}
		if err := model.Create(ctx, &withPhone); err != nil {
			return err
		}

		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)

		return err
	})

	if len(rows) != 1 {
		t.Fatalf("the where search matched %d rows after the insert, want 1", len(rows))
	}
}

// TestBaseRepositorySearchByWhereNotInOrIsNullCriterion ports
// BaseRepositoryTest::testSearchByWhereNotInOrIsNullCriterion.
func TestBaseRepositorySearchByWhereNotInOrIsNullCriterion(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		if _, err := model.Query[models.User]().
			Update(ctx, db.Values{"phone": "123123123"}); err != nil {
			return err
		}

		criteria := []core.Criterion[models.User]{
			core.NewWhereNotInOrIsNullCriterion[models.User]("phone", []string{"123123123"}),
		}

		var err error
		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			t.Fatalf("the not-in-or-null search matched %d rows, want 0", len(rows))
		}

		nullPhone := models.User{
			Name:      "Null Phone User",
			FirstName: "NullPhoneFirst",
			LastName:  "NullPhoneLast",
			Email:     strPtr("nullphone@core.test"),
		}
		if err := model.Create(ctx, &nullPhone); err != nil {
			return err
		}

		otherPhone := models.User{
			Name:      "Other Phone User",
			FirstName: "OtherPhoneFirst",
			LastName:  "OtherPhoneLast",
			Email:     strPtr("otherphone@core.test"),
			Phone:     strPtr("333444555"),
		}
		if err := model.Create(ctx, &otherPhone); err != nil {
			return err
		}

		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)

		return err
	})

	if len(rows) != 2 {
		t.Fatalf("the not-in-or-null search matched %d rows after the inserts, want 2", len(rows))
	}
}

// TestBaseRepositorySearchByRoleCriterion ports
// BaseRepositoryTest::testSearchByRoleCriterion.
func TestBaseRepositorySearchByRoleCriterion(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		criterion, err := core.NewRoleCriterion[models.User](ctx, string(core.UserRoleStudent))
		if err != nil {
			return err
		}

		criteria := []core.Criterion[models.User]{criterion}

		var err2 error
		rows, err2 = f.repo.SearchByCriteria(ctx, criteria, nil, nil)
		if err2 != nil {
			return err2
		}
		if len(rows) != 0 {
			t.Fatalf("the student search matched %d rows, want 0", len(rows))
		}

		if err := permissions.Assign(ctx, &f.lastUser, string(core.UserRoleStudent)); err != nil {
			return err
		}

		rows, err2 = f.repo.SearchByCriteria(ctx, criteria, nil, nil)

		return err2
	})

	if len(rows) != 1 {
		t.Fatalf("the student search matched %d rows after the assignment, want 1", len(rows))
	}
	if rows[0].ID != f.lastUser.ID {
		t.Errorf("matched id = %d, want the last user's %d", rows[0].ID, f.lastUser.ID)
	}
}

// TestBaseRepositoryUserGetActive ports BaseRepositoryTest::testUserGetActive.
// The PHP test reads the Activationable trait through the test
// UserRepository; the Go port carries the trait as the core.GetActive
// helper (activationable.go).
func TestBaseRepositoryUserGetActive(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	// The fixture's ten users are the rows the test flips is_active on.
	setupRepositoryFixture(t, client, a)

	var active []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		if _, err := model.Query[models.User]().
			Update(ctx, db.Values{"is_active": false}); err != nil {
			return err
		}

		var err error
		active, err = core.GetActive[models.User](ctx)
		if err != nil {
			return err
		}
		if len(active) != 0 {
			t.Fatalf("getActive answered %d rows, want 0", len(active))
		}

		first, err := model.Query[models.User]().OrderBy("id").First(ctx)
		if err != nil {
			return err
		}
		if err := model.Update(ctx, &first, db.Values{"is_active": true}); err != nil {
			return err
		}

		active, err = core.GetActive[models.User](ctx)

		return err
	})

	if len(active) != 1 {
		t.Fatalf("getActive answered %d rows after activating one, want 1", len(active))
	}
}

// TestBaseRepositorySearchByUserCriteria ports
// BaseRepositoryTest::testSearchByUserCriteria.
func TestBaseRepositorySearchByUserCriteria(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		// UserCriterion on the id column.
		criteria := []core.Criterion[models.User]{
			core.NewUserCriterion[models.User]("id", &f.special),
		}
		var err error
		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].ID != f.special.ID {
			t.Fatalf("the user criterion matched %v, want the special user", userIDs(rows))
		}

		// UserSearchCriterion on the first name.
		criteria = []core.Criterion[models.User]{
			core.NewUserSearchCriterion[models.User](f.special.FirstName),
		}
		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].FirstName != f.special.FirstName {
			t.Fatalf("the first-name search matched %v, want the special user", userIDs(rows))
		}

		// UserSearchCriterion on the last name.
		criteria = []core.Criterion[models.User]{
			core.NewUserSearchCriterion[models.User](f.special.LastName),
		}
		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].LastName != f.special.LastName {
			t.Fatalf("the last-name search matched %v, want the special user", userIDs(rows))
		}

		// UserSearchCriterion on the email.
		criteria = []core.Criterion[models.User]{
			core.NewUserSearchCriterion[models.User](*f.special.Email),
		}
		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].Email == nil || *rows[0].Email != *f.special.Email {
			t.Fatalf("the email search matched %v, want the special user", userIDs(rows))
		}

		// ModelCriterion on the id column.
		criteria = []core.Criterion[models.User]{
			core.NewModelCriterion[models.User]("id", f.special.ID),
		}
		rows, err = f.repo.SearchByCriteria(ctx, criteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].ID != f.special.ID {
			t.Fatalf("the model criterion matched %v, want the special user", userIDs(rows))
		}

		return nil
	})
}

// TestBaseRepositorySearchByRoles ports
// BaseRepositoryTest::testSearchByRoles.
func TestBaseRepositorySearchByRoles(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		// Users holding the admin role: the special user only.
		adminCriteria := []core.Criterion[models.User]{
			core.NewHasCriterion[models.User, models.Role]("roles", func(q *model.Builder[models.Role]) *model.Builder[models.Role] {
				return q.WhereEq("name", string(core.UserRoleAdmin))
			}),
		}
		var err error
		rows, err = f.repo.SearchByCriteria(ctx, adminCriteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].ID != f.special.ID {
			t.Fatalf("the admin has-search matched %v, want the special user", userIDs(rows))
		}

		// Users holding the student role: none yet.
		studentCriteria := []core.Criterion[models.User]{
			core.NewHasCriterion[models.User, models.Role]("roles", func(q *model.Builder[models.Role]) *model.Builder[models.Role] {
				return q.WhereEq("name", string(core.UserRoleStudent))
			}),
		}
		rows, err = f.repo.SearchByCriteria(ctx, studentCriteria, nil, nil)
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			t.Fatalf("the student has-search matched %d rows, want 0", len(rows))
		}

		// After the last user takes the student role, the users without it
		// are the other nine.
		if err := permissions.Assign(ctx, &f.lastUser, string(core.UserRoleStudent)); err != nil {
			return err
		}

		doesntCriteria := []core.Criterion[models.User]{
			core.NewDoesntHasCriterion[models.User, models.Role]("roles", func(q *model.Builder[models.Role]) *model.Builder[models.Role] {
				return q.WhereEq("name", string(core.UserRoleStudent))
			}),
		}
		rows, err = f.repo.SearchByCriteria(ctx, doesntCriteria, nil, nil)

		return err
	})

	if len(rows) != 9 {
		t.Fatalf("the student doesnt-has search matched %d rows, want 9", len(rows))
	}
}

// TestBaseRepositoryQueryWithAppliedCriteria ports
// BaseRepositoryTest::testQueryWithAppliedCriteria.
func TestBaseRepositoryQueryWithAppliedCriteria(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var rows []models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		criteria := []core.Criterion[models.User]{
			core.NewEqualCriterion[models.User]("email", *f.special.Email),
		}

		q := f.repo.QueryWithAppliedCriteria(criteria)

		var err error
		rows, err = q.Get(ctx)

		return err
	})

	if len(rows) != 1 {
		t.Fatalf("the applied-criteria query matched %d rows, want 1", len(rows))
	}
	if *rows[0].Email != *f.special.Email {
		t.Errorf("email = %q, want %q", *rows[0].Email, *f.special.Email)
	}
}

// TestBaseRepositoryRemove ports BaseRepositoryTest::testRemove.
func TestBaseRepositoryRemove(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	runInTenant(t, client, a, func(ctx context.Context) error {
		found, err := f.repo.Find(ctx, f.special.ID)
		if err != nil {
			return err
		}
		if found == nil {
			t.Fatal("the special user is missing before the remove")
		}

		if err := f.repo.Remove(ctx, f.special); err != nil {
			return err
		}

		found, err = f.repo.Find(ctx, f.special.ID)
		if err != nil {
			return err
		}
		if found != nil {
			t.Errorf("the special user survives the remove: %+v", *found)
		}

		return nil
	})
}

// TestBaseRepositoryGetEmptyColumns ports
// BaseRepositoryTest::testGetEmptyColumns.
func TestBaseRepositoryGetEmptyColumns(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var columns map[string]any
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		columns, err = f.repo.GetEmptyColumns(ctx)

		return err
	})

	for _, column := range []string{"email", "first_name", "last_name"} {
		value, ok := columns[column]
		if !ok {
			t.Errorf("the empty-columns map misses %q", column)

			continue
		}
		if text, ok := value.(string); !ok || text != "" {
			t.Errorf("the empty-columns map holds %v for %q, want an empty string", value, column)
		}
	}
}

// TestBaseRepositoryFind ports BaseRepositoryTest::testFind.
func TestBaseRepositoryFind(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var found *models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		found, err = f.repo.Find(ctx, f.special.ID)

		return err
	})

	if found == nil {
		t.Fatal("find answered nil for the special user")
	}
	if found.ID != f.special.ID {
		t.Errorf("id = %d, want %d", found.ID, f.special.ID)
	}
	if found.Email == nil || *found.Email != *f.special.Email {
		t.Errorf("email = %v, want %v", found.Email, f.special.Email)
	}
}

// TestBaseRepositoryUpdate ports BaseRepositoryTest::testUpdate.
func TestBaseRepositoryUpdate(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	newEmail := "new-email@test.test"
	if newEmail == *f.special.Email {
		t.Fatalf("the new email equals the old one")
	}

	var updated models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		updated, err = f.repo.Update(ctx, map[string]any{"email": newEmail}, f.special.ID)

		return err
	})

	if updated.ID != f.special.ID {
		t.Errorf("id = %d, want %d", updated.ID, f.special.ID)
	}
	if updated.Email == nil || *updated.Email != newEmail {
		t.Fatalf("email = %v, want %q", updated.Email, newEmail)
	}

	// The row reads the new email back, the way the PHP refresh does.
	var reloaded *models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		reloaded, err = f.repo.Find(ctx, f.special.ID)

		return err
	})
	if reloaded == nil || reloaded.Email == nil || *reloaded.Email != newEmail {
		t.Errorf("the reloaded email = %v, want %q", reloaded.Email, newEmail)
	}
}

// TestBaseRepositoryUpdateUsingDto ports
// BaseRepositoryTest::testUpdateUsingDto. The DTO's empty country is
// filtered out, so the special user keeps "Old Country".
func TestBaseRepositoryUpdateUsingDto(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	newEmail := "new-email@test.test"
	oldCountry := f.special.Country

	var updated models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		dto := updateDto{email: newEmail}

		var err error
		updated, err = f.repo.UpdateUsingDto(ctx, dto, f.special, false)

		return err
	})

	if updated.ID != f.special.ID {
		t.Errorf("id = %d, want %d", updated.ID, f.special.ID)
	}
	if updated.Email == nil || *updated.Email != newEmail {
		t.Fatalf("email = %v, want %q", updated.Email, newEmail)
	}

	var reloaded *models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		reloaded, err = f.repo.Find(ctx, f.special.ID)

		return err
	})
	if reloaded == nil {
		t.Fatal("the special user is missing after the update")
	}
	if reloaded.Country == nil || oldCountry == nil || *reloaded.Country != *oldCountry {
		t.Errorf("country = %v, want the old %v", reloaded.Country, oldCountry)
	}
}

// TestBaseRepositoryUpdateUsingDtoIgnoreEmpty ports
// BaseRepositoryTest::testUpdateUsingDtoIgnoreEmpty. The DTO's empty
// country is written, so the special user's country becomes NULL.
func TestBaseRepositoryUpdateUsingDtoIgnoreEmpty(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	newEmail := "new-email@test.test"
	oldCountry := f.special.Country

	var updated models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		dto := updateDto{email: newEmail}

		var err error
		updated, err = f.repo.UpdateUsingDto(ctx, dto, f.special, true)

		return err
	})

	if updated.ID != f.special.ID {
		t.Errorf("id = %d, want %d", updated.ID, f.special.ID)
	}
	if updated.Email == nil || *updated.Email != newEmail {
		t.Fatalf("email = %v, want %q", updated.Email, newEmail)
	}

	var reloaded *models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		reloaded, err = f.repo.Find(ctx, f.special.ID)

		return err
	})
	if reloaded == nil {
		t.Fatal("the special user is missing after the update")
	}
	if oldCountry != nil && reloaded.Country != nil && *reloaded.Country == *oldCountry {
		t.Errorf("country = %q, want it changed from %q", *reloaded.Country, *oldCountry)
	}
	if reloaded.Country != nil {
		t.Errorf("country = %v, want NULL", *reloaded.Country)
	}
}

// TestBaseRepositoryUpdateAsUser ports
// BaseRepositoryTest::testUpdateAsUser. The PHP test notes it makes zero
// sense for the user model; the port keeps it.
func TestBaseRepositoryUpdateAsUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	oldEmail := *f.special.Email
	newEmail := "updated-as-user@core.test"

	var updated models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		input := map[string]any{
			"email": newEmail,
		}

		var err error
		updated, err = f.repo.UpdateAsUser(ctx, &f.special, input, f.special.ID, "id")

		return err
	})

	if updated.Email == nil || *updated.Email == oldEmail {
		t.Fatalf("email = %v, want it changed from %q", updated.Email, oldEmail)
	}
	if updated.Email == nil || *updated.Email != newEmail {
		t.Errorf("email = %v, want %q", updated.Email, newEmail)
	}
}

// TestBaseRepositoryDelete ports BaseRepositoryTest::testDelete.
func TestBaseRepositoryDelete(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	runInTenant(t, client, a, func(ctx context.Context) error {
		found, err := f.repo.Find(ctx, f.special.ID)
		if err != nil {
			return err
		}
		if found == nil {
			t.Fatal("the special user is missing before the delete")
		}

		deleted, err := f.repo.Delete(ctx, f.special.ID)
		if err != nil {
			return err
		}
		if !deleted {
			t.Error("delete answered false, want true")
		}

		found, err = f.repo.Find(ctx, f.special.ID)
		if err != nil {
			return err
		}
		if found != nil {
			t.Errorf("the special user survives the delete: %+v", *found)
		}

		return nil
	})
}

// TestBaseRepositoryDeleteAsUser ports
// BaseRepositoryTest::testDeleteAsUser.
func TestBaseRepositoryDeleteAsUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	runInTenant(t, client, a, func(ctx context.Context) error {
		found, err := f.repo.Find(ctx, f.special.ID)
		if err != nil {
			return err
		}
		if found == nil {
			t.Fatal("the special user is missing before the delete")
		}

		deleted, err := f.repo.DeleteAsUser(ctx, f.special.ID, &f.special, "id")
		if err != nil {
			return err
		}
		if !deleted {
			t.Error("deleteAsUser answered false, want true")
		}

		found, err = f.repo.Find(ctx, f.special.ID)
		if err != nil {
			return err
		}
		if found != nil {
			t.Errorf("the special user survives the delete: %+v", *found)
		}

		return nil
	})
}

// TestBaseRepositoryPatch ports BaseRepositoryTest::testPatch: the
// updateOrCreate the DTO's identifier and data drive.
func TestBaseRepositoryPatch(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	newCountry := "New Country"
	if f.special.Country != nil && *f.special.Country == newCountry {
		t.Fatalf("the new country equals the old one")
	}

	var patched models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		dto := compareDto{updateDto{email: *f.special.Email, country: &newCountry}}

		var err error
		patched, err = f.repo.Patch(ctx, dto)

		return err
	})

	if patched.ID != f.special.ID {
		t.Errorf("id = %d, want %d", patched.ID, f.special.ID)
	}
	if patched.Email == nil || *patched.Email != *f.special.Email {
		t.Errorf("email = %v, want %v", patched.Email, f.special.Email)
	}
	if patched.Country == nil || *patched.Country != newCountry {
		t.Errorf("country = %v, want %q", patched.Country, newCountry)
	}

	var reloaded *models.User
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		reloaded, err = f.repo.Find(ctx, f.special.ID)

		return err
	})
	if reloaded == nil || reloaded.Country == nil || *reloaded.Country != newCountry {
		t.Errorf("the reloaded country = %v, want %q", reloaded.Country, newCountry)
	}
}

// TestBaseRepositoryDeleteWhere ports
// BaseRepositoryTest::testDeleteWhere.
func TestBaseRepositoryDeleteWhere(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	runInTenant(t, client, a, func(ctx context.Context) error {
		found, err := f.repo.Find(ctx, f.special.ID)
		if err != nil {
			return err
		}
		if found == nil {
			t.Fatal("the special user is missing before the deleteWhere")
		}

		deleted, err := f.repo.DeleteWhere(ctx, map[string]any{"email": *f.special.Email})
		if err != nil {
			return err
		}
		if !deleted {
			t.Error("deleteWhere answered false, want true")
		}

		found, err = f.repo.Find(ctx, f.special.ID)
		if err != nil {
			return err
		}
		if found != nil {
			t.Errorf("the special user survives the deleteWhere: %+v", *found)
		}

		return nil
	})
}

// TestBaseRepositoryCount ports BaseRepositoryTest::testCount.
func TestBaseRepositoryCount(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var count int
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		count, err = f.repo.Count(ctx)

		return err
	})

	if count != 10 {
		t.Errorf("count = %d, want 10", count)
	}
}

// TestBaseRepositoryCountByCriteria ports
// BaseRepositoryTest::testCountByCriteria.
func TestBaseRepositoryCountByCriteria(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var matched, missing int
	runInTenant(t, client, a, func(ctx context.Context) error {
		criteria := []core.Criterion[models.User]{
			core.NewEqualCriterion[models.User]("email", *f.special.Email),
		}
		var err error
		matched, err = f.repo.CountByCriteria(ctx, criteria)
		if err != nil {
			return err
		}

		criteria = []core.Criterion[models.User]{
			core.NewEqualCriterion[models.User]("email", "no-such-email@test.test"),
		}
		missing, err = f.repo.CountByCriteria(ctx, criteria)

		return err
	})

	if matched != 1 {
		t.Errorf("the matching count = %d, want 1", matched)
	}
	if missing != 0 {
		t.Errorf("the missing count = %d, want 0", missing)
	}
}

// TestBaseRepositoryLikeParam ports BaseRepositoryTest::testLikeParam. The
// test database is PostgreSQL (tests.New's DATABASE_URL), so the operator
// is ILIKE the way the PHP pgsql branch answers.
func TestBaseRepositoryLikeParam(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	f := setupRepositoryFixture(t, client, a)

	var result []any
	runInTenant(t, client, a, func(ctx context.Context) error {
		result = f.repo.LikeParam(ctx, "lorem")

		return nil
	})

	if len(result) != 2 {
		t.Fatalf("likeParam answered %v, want two elements", result)
	}
	if result[0] != "ILIKE" {
		t.Errorf("operator = %v, want ILIKE", result[0])
	}
	if result[1] != "%lorem%" {
		t.Errorf("pattern = %v, want %%lorem%%", result[1])
	}
}

// ---------------------------------------------------------------------------
// Two-tenant isolation (task 101003)
// ---------------------------------------------------------------------------

// TestBaseRepositoryTwoTenantIsolation is the two-tenant check the
// BaseRepositoryTest port requires: a repository write on one tenant never
// surfaces in the other tenant's queries, because every query reads the
// tenant's own database through the context.
func TestBaseRepositoryTwoTenantIsolation(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	repoA := newUserRepository()
	repoB := newUserRepository()

	// A user created through tenant a's repository.
	runInTenant(t, client, a, func(ctx context.Context) error {
		_, err := repoA.Create(ctx, map[string]any{
			"name":       "Tenant A User",
			"first_name": "TenantAFirst",
			"last_name":  "TenantALast",
			"email":      "tenant-a@core.test",
		})

		return err
	})

	// Tenant b's repository sees no rows.
	var countB int
	runInTenant(t, client, b, func(ctx context.Context) error {
		var err error
		countB, err = repoB.Count(ctx)

		return err
	})
	if countB != 0 {
		t.Errorf("tenant b counts %d rows, want 0", countB)
	}

	var rowsB []models.User
	runInTenant(t, client, b, func(ctx context.Context) error {
		var err error
		rowsB, err = repoB.All(ctx, map[string]any{}, nil, nil, nil, "asc", "id")

		return err
	})
	if len(rowsB) != 0 {
		t.Errorf("tenant b's all answered %d rows, want 0", len(rowsB))
	}

	// A user created through tenant b's repository stays on tenant b;
	// tenant a still counts its own single row.
	runInTenant(t, client, b, func(ctx context.Context) error {
		_, err := repoB.Create(ctx, map[string]any{
			"name":       "Tenant B User",
			"first_name": "TenantBFirst",
			"last_name":  "TenantBLast",
			"email":      "tenant-b@core.test",
		})

		return err
	})

	var countA int
	runInTenant(t, client, a, func(ctx context.Context) error {
		var err error
		countA, err = repoA.Count(ctx)

		return err
	})
	if countA != 1 {
		t.Errorf("tenant a counts %d rows, want 1", countA)
	}

	var countBAfter int
	runInTenant(t, client, b, func(ctx context.Context) error {
		var err error
		countBAfter, err = repoB.Count(ctx)

		return err
	})
	if countBAfter != 1 {
		t.Errorf("tenant b counts %d rows after its own insert, want 1", countBAfter)
	}
}