package core_test

// The port of CriteriaApiTest (api/packages/core/tests/Api/CriteriaApiTest.php):
// the criteria API exercised through the mock ExampleEntity package. The PHP
// mock is a service provider that loads routes.php (GET api/core and
// GET api/core/period) over an example_entities table the test case creates;
// the Go fixture below is the same mock as test fixtures — the model, the
// migration, the repository over core.BaseRepository, the service, the
// search DTO's criteria and the two handlers — registered on the test app
// through a laraveltest option the way the PHP
// ExampleEntityServiceProvider registers them
// (port/packages/core/deviations.md).
//
// The routes are public, the way the PHP mock's routes.php carries no
// middleware, and the answers are the raw JSON the PHP controller's
// new JsonResponse($results) answers: Laravel's paginator shape for the
// index and a plain array for the period — not the compat envelopes.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/web"

	"app/core"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// ---------------------------------------------------------------------------
// The ExampleEntity mock fixtures
// ---------------------------------------------------------------------------

// ExampleEntity is the mock model the PHP tests/Mocks/ExampleEntity carries:
// a row of the example_entities table the PHP ExampleEntityMigration creates.
type ExampleEntity struct {
	model.Model

	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description *string   `json:"description"`
	Status      int       `json:"status"`
	DateTime    time.Time `json:"date_time"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName names the table, the way the PHP model's $table does.
func (ExampleEntity) TableName() string { return "example_entities" }

// createExampleEntitiesTable creates the example_entities table the PHP
// ExampleEntityMigration::run creates, dropping a pre-existing table first
// the way the PHP migration does.
func createExampleEntitiesTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "example_entities")
	if err != nil {
		return err
	}
	if exists {
		if err := schema.Drop(ctx, "example_entities"); err != nil {
			return err
		}
	}

	return schema.Create(ctx, "example_entities", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("description").Nullable()
		table.Integer("status").Default(int(core.StatusActive))
		table.DateTime("date_time")
		table.Timestamps()
	})
}

// setupExampleEntities prepares tenant for the criteria API tests: it creates
// the example_entities table, the Go counterpart of the PHP test case's
// getEnvironmentSetUp running ExampleEntityMigration::run.
func setupExampleEntities(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, createExampleEntitiesTable); err != nil {
		t.Fatalf("creating the example_entities table: %v", err)
	}
}

// createExampleEntities creates count rows in the tenant's database, each
// through apply, the Go counterpart of
// ExampleEntity::factory()->count(n)->create([...]). The defaults are the PHP
// factory's: a name, a description, the active status and a date_time of now.
func createExampleEntities(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, count int, apply func(*ExampleEntity)) []ExampleEntity {
	t.Helper()

	rows := make([]ExampleEntity, 0, count)
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		for i := range count {
			row := ExampleEntity{
				Name:        fmt.Sprintf("word-%d", i),
				Description: strPtr("a description"),
				Status:      int(core.StatusActive),
				DateTime:    date.Now(ctx),
			}
			if apply != nil {
				apply(&row)
			}
			if err := model.Create(ctx, &row); err != nil {
				return err
			}

			rows = append(rows, row)
		}

		return nil
	}); err != nil {
		t.Fatalf("creating the example entities: %v", err)
	}

	return rows
}

// ExampleEntityRepository is the Go counterpart of the PHP
// tests/Mocks/ExampleEntity/ExampleEntityRepository: a repository over
// ExampleEntity whose searchable fields are empty, the way the PHP
// getFieldsSearchable answers [].
type ExampleEntityRepository struct {
	core.BaseRepository[ExampleEntity]
}

// SearchAndPaginateByCriteria is the Go port of
// ExampleEntityRepository::searchAndPaginateByCriteria: the criteria applied
// to a fresh query, ordered by the order DTO's column and direction (id asc
// by default) and paginated at the pagination DTO's limit. The PHP paginate
// resolves the page from the request; the fixture reads the first page, the
// tests never page past it.
func (r ExampleEntityRepository) SearchAndPaginateByCriteria(ctx context.Context, criteria []core.Criterion[ExampleEntity], paginationDto core.PaginationDto, orderDto core.OrderDto) (*pagination.Paginator[ExampleEntity], error) {
	q := r.ApplyCriteria(model.Query[ExampleEntity](), criteria)

	column := "id"
	if orderDto.OrderBy != nil && *orderDto.OrderBy != "" {
		column = *orderDto.OrderBy
	}

	direction := "asc"
	if orderDto.Order != nil && *orderDto.Order != "" {
		direction = *orderDto.Order
	}

	if direction == "desc" {
		q = q.OrderByDesc(column)
	} else {
		q = q.OrderBy(column)
	}

	limit := core.DefaultLimit
	if paginationDto.Limit != nil {
		limit = *paginationDto.Limit
	}

	return q.Paginate(ctx, pagination.Page{Number: 1, Size: limit})
}

// ExampleEntityService is the Go counterpart of the PHP
// tests/Mocks/ExampleEntity/ExampleEntityService.
type ExampleEntityService struct {
	Repository ExampleEntityRepository
}

// GetExampleEntities is the Go port of
// ExampleEntityService::getExampleEntities.
func (s ExampleEntityService) GetExampleEntities(ctx context.Context, criteria []core.Criterion[ExampleEntity], paginationDto core.PaginationDto, orderDto core.OrderDto) (*pagination.Paginator[ExampleEntity], error) {
	return s.Repository.SearchAndPaginateByCriteria(ctx, criteria, paginationDto, orderDto)
}

// GetByPeriod is the Go port of ExampleEntityService::getByPeriod: the rows
// whose date_time falls inside the period, as a collection — the PHP
// searchByCriteria answers a Collection, not a paginator.
func (s ExampleEntityService) GetByPeriod(ctx context.Context, periodDto core.PeriodDto) ([]ExampleEntity, error) {
	// The PHP PeriodCriterion takes the DTO's nullable Carbon boundaries and
	// a null one would answer a TypeError; the Go criterion takes time
	// values, so a missing boundary stays the zero time and filters nothing
	// (port/packages/core/deviations.md #1).
	from := time.Time{}
	if periodDto.From != nil {
		from = *periodDto.From
	}

	to := time.Time{}
	if periodDto.To != nil {
		to = *periodDto.To
	}

	return s.Repository.SearchByCriteria(ctx, []core.Criterion[ExampleEntity]{
		core.NewPeriodCriterion[ExampleEntity](from, to, "date_time"),
	}, nil, nil)
}

// exampleEntitySearchCriteria is the Go port of
// ExampleEntitySearchDto::instantiateFromRequest: the criteria the request's
// query parameters build, in the PHP order.
func exampleEntitySearchCriteria(r *web.Request) []core.Criterion[ExampleEntity] {
	q := r.URL.Query()

	var criteria []core.Criterion[ExampleEntity]

	if v := q.Get("name"); phpTruthy(v) {
		criteria = append(criteria, core.NewLikeCriterion[ExampleEntity]("name", v))
	}

	if v := q.Get("status"); phpTruthy(v) {
		// The PHP passes the raw parameter to the EqualCriterion and lets the
		// database cast it; the port parses the integer the column carries and
		// skips a value that is not one.
		if status, err := strconv.Atoi(v); err == nil {
			criteria = append(criteria, core.NewEqualCriterion[ExampleEntity]("status", status))
		}
	}

	if v := q.Get("gt_created_at"); phpTruthy(v) {
		// The PHP mock double-reads the parameter: it looks the value up as a
		// parameter name ($request->get($request->get('gt_created_at'))), the
		// lookup answers null and Carbon(null) is now, so the criterion's
		// value is the current time whatever the parameter carries. The port
		// keeps the quirk (port/packages/core/deviations.md).
		criteria = append(criteria, core.NewDateCriterion[ExampleEntity]("created_at", date.Now(r), ">"))
	}

	if fromRaw, toRaw := q.Get("from"), q.Get("to"); phpTruthy(fromRaw) || phpTruthy(toRaw) {
		// The PHP mock builds the period from Carbon(from ?? 0) and
		// Carbon(to ?? null): a missing from is the epoch and a missing to is
		// now. PeriodFromRequest parses the boundaries the way Carbon does.
		dto := core.PeriodFromRequest(r)

		from := time.Unix(0, 0).UTC()
		if dto.From != nil {
			from = *dto.From
		}

		to := date.Now(r)
		if dto.To != nil {
			to = *dto.To
		}

		criteria = append(criteria, core.NewPeriodCriterion[ExampleEntity](from, to, "date_time"))
	}

	// The PHP reads the ids as an array ($request->get('ids') over the ids[]
	// parameters); Go's query parser keeps the brackets in the key.
	if ids := q["ids[]"]; len(ids) > 0 {
		values := make([]int64, 0, len(ids))
		for _, raw := range ids {
			if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
				values = append(values, id)
			}
		}
		if len(values) > 0 {
			criteria = append(criteria, core.NewInCriterion[ExampleEntity]("id", values))
		}
	}

	if v := q.Get("nullable"); phpTruthy(v) {
		criteria = append(criteria, core.NewIsNullCriterion[ExampleEntity]("description"))
	}

	return criteria
}

// phpTruthy reports whether a query parameter value is truthy the way PHP's
// truthiness check is: "" and "0" are falsy, everything else is truthy.
func phpTruthy(v string) bool {
	return v != "" && v != "0"
}

// exampleEntityIndexHandler answers GET /api/core, the Go port of
// ExampleEntityController::index: the order, pagination and search DTOs read
// from the request and the service's paginator answered as a raw JSON
// response — the PHP new JsonResponse($results) answers Laravel's paginator
// shape, not the compat envelope. The name avoids the Example prefix the vet
// tests analyzer reads as an example function.
func exampleEntityIndexHandler(r *web.Request) *web.Response {
	orderDto := core.OrderFromRequest(r)
	paginationDto := core.PaginationFromRequest(r)
	criteria := exampleEntitySearchCriteria(r)

	results, err := ExampleEntityService{}.GetExampleEntities(r, criteria, paginationDto, orderDto)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(results)
}

// exampleEntityPeriodHandler answers GET /api/core/period, the Go port of
// ExampleEntityController::period: the period DTO read from the request and
// the service's collection answered as a raw JSON array.
func exampleEntityPeriodHandler(r *web.Request) *web.Response {
	periodDto := core.PeriodFromRequest(r)

	results, err := ExampleEntityService{}.GetByPeriod(r, periodDto)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(results)
}

// exampleEntityPackage registers the mock package's routes on the test app,
// the Go counterpart of ExampleEntityServiceProvider::boot loading routes.php.
type exampleEntityPackage struct{}

// Register installs the mock routes on the API group.
func (p *exampleEntityPackage) Register(app *laravel.Registrar) error {
	app.API(func(route *routing.Router, cfg *config.Config) {
		route.Get("/core", exampleEntityIndexHandler)
		route.Get("/core/period", exampleEntityPeriodHandler)
	})

	return nil
}

// withExampleEntity returns the test option that registers the mock
// ExampleEntity package on the test app, the Go counterpart of the PHP test
// case's getPackageProviders listing ExampleEntityServiceProvider.
func withExampleEntity() laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		options.Packages = append(options.Packages, &exampleEntityPackage{})
	})
}

// ---------------------------------------------------------------------------
// CriteriaApiTest
// ---------------------------------------------------------------------------

// TestPagination ports CriteriaApiTest::testPagination: ten entities, the
// limit of five answers five rows under data.
func TestPagination(t *testing.T) {
	client := tests.New(t, withExampleEntity())
	a, _ := tenancytest.TwoTenants(t, client)
	setupExampleEntities(t, client, a)

	createExampleEntities(t, client, a, 10, nil)

	res := client.Do(apiRequest(http.MethodGet, "/api/core?limit=5", tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONCount("data", 5)
}

// TestDateCriterion ports CriteriaApiTest::testDateCriterion: five entities
// created five days ahead of now and five at now; the gt_created_at criterion
// answers the five ahead. The PHP mock's double-read makes the criterion's
// value the current time whatever the parameter carries (see
// exampleEntitySearchCriteria), which is what the PHP test proves too.
func TestDateCriterion(t *testing.T) {
	client := tests.New(t, withExampleEntity())
	a, _ := tenancytest.TwoTenants(t, client)
	setupExampleEntities(t, client, a)

	future := date.Now(client.Context()).AddDate(0, 0, 5)

	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.CreatedAt = future
	})
	createExampleEntities(t, client, a, 5, nil)

	res := client.Do(apiRequest(http.MethodGet, "/api/core?gt_created_at="+url.QueryEscape(future.Format("2006-01-02 15:04:05")), tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONCount("data", 5)
}

// TestLikeCriterion ports CriteriaApiTest::testLikeCriterion: the name
// criterion answers the rows whose name contains the text.
func TestLikeCriterion(t *testing.T) {
	client := tests.New(t, withExampleEntity())
	a, _ := tenancytest.TwoTenants(t, client)
	setupExampleEntities(t, client, a)

	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.Name = "simple name"
	})
	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.Name = "another word"
	})

	res := client.Do(apiRequest(http.MethodGet, "/api/core?name=simple", tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONCount("data", 5)
}

// TestInCriterion ports CriteriaApiTest::testInCriterion: the ids criterion
// answers the rows whose id is in the list.
func TestInCriterion(t *testing.T) {
	client := tests.New(t, withExampleEntity())
	a, _ := tenancytest.TwoTenants(t, client)
	setupExampleEntities(t, client, a)

	first := createExampleEntities(t, client, a, 5, nil)
	createExampleEntities(t, client, a, 5, nil)

	query := url.Values{}
	for _, row := range first {
		query.Add("ids[]", strconv.FormatInt(row.ID, 10))
	}

	res := client.Do(apiRequest(http.MethodGet, "/api/core?"+query.Encode(), tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONCount("data", 5)
}

// TestIsNullCriterion ports CriteriaApiTest::testIsNullCriterion: the
// nullable criterion answers the rows whose description is null.
func TestIsNullCriterion(t *testing.T) {
	client := tests.New(t, withExampleEntity())
	a, _ := tenancytest.TwoTenants(t, client)
	setupExampleEntities(t, client, a)

	createExampleEntities(t, client, a, 5, nil)
	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.Description = nil
	})

	res := client.Do(apiRequest(http.MethodGet, "/api/core?nullable=1", tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONCount("data", 5)
}

// TestEqualsCriterion ports CriteriaApiTest::testEqualsCriterion: the status
// criterion answers the rows carrying the status.
func TestEqualsCriterion(t *testing.T) {
	client := tests.New(t, withExampleEntity())
	a, _ := tenancytest.TwoTenants(t, client)
	setupExampleEntities(t, client, a)

	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.Status = int(core.StatusInactive)
	})
	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.Status = int(core.StatusActive)
	})

	res := client.Do(apiRequest(http.MethodGet, "/api/core?status="+strconv.Itoa(int(core.StatusActive)), tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONCount("data", 5)
}

// TestPeriodCriterion ports CriteriaApiTest::testPeriodCriterion: entities a
// year apart around the period; the from/to criterion answers the ten inside
// it.
func TestPeriodCriterion(t *testing.T) {
	client := tests.New(t, withExampleEntity())
	a, _ := tenancytest.TwoTenants(t, client)
	setupExampleEntities(t, client, a)

	now := date.Now(client.Context())
	dateFrom := now
	dateTo := now.AddDate(0, 0, 5)

	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.DateTime = now.AddDate(-1, 0, 0)
	})
	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.DateTime = dateFrom
	})
	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.DateTime = dateTo
	})
	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.DateTime = now.AddDate(1, 0, 0)
	})

	query := url.Values{}
	query.Set("from", dateFrom.Format("2006-01-02 15:04:05"))
	query.Set("to", dateTo.Format("2006-01-02 15:04:05"))

	res := client.Do(apiRequest(http.MethodGet, "/api/core?"+query.Encode(), tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONCount("data", 10)
}

// TestPeriodDto ports CriteriaApiTest::testPeriodDto: the period endpoint
// answers the ten entities inside the period as a plain JSON array, the way
// the PHP controller answers the service's Collection.
func TestPeriodDto(t *testing.T) {
	client := tests.New(t, withExampleEntity())
	a, _ := tenancytest.TwoTenants(t, client)
	setupExampleEntities(t, client, a)

	now := date.Now(client.Context())
	dateFrom := now
	dateTo := now.AddDate(0, 0, 5)

	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.DateTime = now.AddDate(-1, 0, 0)
	})
	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.DateTime = dateFrom
	})
	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.DateTime = dateTo
	})
	createExampleEntities(t, client, a, 5, func(row *ExampleEntity) {
		row.DateTime = now.AddDate(1, 0, 0)
	})

	query := url.Values{}
	query.Set("from", dateFrom.Format("2006-01-02 15:04:05"))
	query.Set("to", dateTo.Format("2006-01-02 15:04:05"))

	res := client.Do(apiRequest(http.MethodGet, "/api/core/period?"+query.Encode(), tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONCount("", 10)
}