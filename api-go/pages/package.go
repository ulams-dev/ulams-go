// Package pages is the Go port of the ULAMS pages package
// (api/packages/pages): static content pages — a slug, a title, an author,
// markdown content and an active flag — over the pages table. The data layer
// (the two migrations, the Page model), the service layer (the page queries
// and writes behind the handlers, the contracts.Pages provider), the five
// permission declarations, the HTTP layer (the two public and five admin
// endpoints of PagesApiController and PagesAdminApiController) and the
// seeders (PermissionTableSeeder as pages:permissions, DatabaseSeeder as
// pages:demo) are ported.
package pages

import (
	"context"

	laravel "go.laravel.com"

	"app/contracts"
	"app/pages/migrations"
	"app/permissions"
)

// The permission names the PHP package's PagesPermissionsEnum declares
// (api/packages/pages/src/Enums/PagesPermissionsEnum.php) and its
// PermissionTableSeeder grants to the admin role. The Go port declares them
// the same way, so permissions:sync inserts them into the tenant databases.
const (
	PermissionList   = "page_list"
	PermissionRead   = "page_read"
	PermissionCreate = "page_create"
	PermissionUpdate = "page_update"
	PermissionDelete = "page_delete"
)

// Package installs the pages package: its routes, its migrations, its
// permission declarations and its contracts.Pages provider.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// pagesService is the package's implementation of the contracts.Pages
// interface: the course-builder package calls it through the contract (its
// plan is task 105100). The methods adapt the service functions and copy
// Page to contracts.PageRef.
type pagesService struct{}

// InsertPage stores a new page and answers it.
func (pagesService) InsertPage(ctx context.Context, slug, title, content string, authorID int64, active bool) (contracts.PageRef, error) {
	page, err := InsertPage(ctx, slug, title, content, authorID, active)

	return pageRef(page), err
}

// UpdatePage writes the page's non-nil fillable fields and answers the
// updated page.
func (pagesService) UpdatePage(ctx context.Context, id int64, data contracts.PageUpdate) (contracts.PageRef, error) {
	page, err := UpdatePage(ctx, id, data)

	return pageRef(page), err
}

// DeletePage deletes the page and answers whether a row was deleted.
func (pagesService) DeletePage(ctx context.Context, id int64) (bool, error) {
	return DeletePage(ctx, id)
}

// GetBySlug answers the page with the given slug.
func (pagesService) GetBySlug(ctx context.Context, slug string) (contracts.PageRef, error) {
	page, err := GetBySlug(ctx, slug)

	return pageRef(page), err
}

// pageRef copies the page data that crosses the package boundary: the
// course-builder package reads the landing page's content and the created
// id, and nothing else.
func pageRef(page Page) contracts.PageRef {
	return contracts.PageRef{
		ID:      page.ID,
		Slug:    page.Slug,
		Title:   page.Title,
		Content: page.Content,
		Active:  page.Active,
	}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the migration list is
// fixed and both migrations guard on the absence of what they create, the
// seeder list is fixed and the permissions seeder is idempotent,
// permissions.Define deduplicates the names it is given,
// contracts.Provide writes to the same registry and the route registration
// replaces the group's routes with the same set.
func (p *Package) Register(app *laravel.Registrar) error {
	app.API(routes)
	app.Migrations(migrations.All...)
	app.Seeders(seeders...)
	permissions.Define(PermissionList, PermissionRead, PermissionCreate, PermissionUpdate, PermissionDelete)
	contracts.Provide[contracts.Pages](app, pagesService{})

	return nil
}