// Package contracts holds the interfaces and the small data structs the
// ported packages use to call each other.
//
// Go forbids import cycles, and the PHP application's 30 packages depend on
// each other in a cycle, so a ported package never imports another ported
// package: it declares what it needs here, and the providing package
// registers its implementation while the application builds.
//
// A package provides its implementation in its Register method:
//
//	func (p *Package) Register(app *laravel.Registrar) error {
//		contracts.Provide[contracts.Users](app, usersService{})
//
//		return nil
//	}
//
// A package that needs it reads it back from the context it is given:
//
//	users, err := contracts.Use[contracts.Users](ctx)
//	if err != nil {
//		return err
//	}
//
// Use never panics: when no installed package provided the interface it
// answers a *MissingError naming the interface.
//
// The rules — what may go in this package, what a ported package may import
// and how to add an interface — live in port/CONTRACTS.md; read it first.
package contracts

import "context"

// UserRef is the small user reference shared between ported packages: the
// fields one package needs from a user without importing the users package
// or its model. The PHP users table carries first_name and last_name
// (Ulams\Core\Models\User), so the fields mirror those columns.
type UserRef struct {
	ID        int64
	Email     string
	FirstName string
	LastName  string
}

// Users is the interface the users package provides and every other ported
// package calls. Interfaces here are named after their providing package and
// carry only the methods a caller really needs.
type Users interface {
	// Find returns the user with the given id. It answers an error when no
	// user carries the id; the providing package decides which error.
	Find(ctx context.Context, id int64) (UserRef, error)
}

// TopicRef is the topic data that crosses the package boundary: the fields
// the bookmarks package's TopicResource renders (id, title, type, lesson_id,
// course_id, course_title) without importing the courses package or its
// models. The PHP TopicResource reads the topic's lesson and lesson.course;
// the provider copies those fields into this struct.
type TopicRef struct {
	ID            int64
	Title         string
	TopicableType string
	LessonID      *int64
	CourseID      *int64
	CourseTitle   string
}

// Courses is the interface the courses package provides and every other
// ported package calls. The courses package is not ported yet; the courses
// task provides the implementation.
type Courses interface {
	// PublishedIDs returns the ids of the courses whose status is published
	// (the PHP CourseStatusEnum::PUBLISHED, "published"). It answers an
	// empty slice when no course is published.
	PublishedIDs(ctx context.Context) ([]int64, error)
	// TopicData returns the topic with the given id and the fields the
	// bookmark TopicResource needs. It answers a not-found error when no
	// topic carries the id.
	TopicData(ctx context.Context, id int64) (TopicRef, error)
}

// Tags is the interface the tags package provides and the courses package
// calls: the courses package's GET /api/tags/uniqueTags endpoint (task
// 102900) answers the distinct titles of the tags of the published courses.
type Tags interface {
	// UniqueTagsFromActiveCourses returns the distinct titles of the tags
	// attached to published courses.
	UniqueTagsFromActiveCourses(ctx context.Context) ([]string, error)
}

// PageRef is the page data that crosses the package boundary: the fields
// the course-builder package needs from a page without importing the pages
// package or its model. The course-builder's PublishCheck reads the landing
// page's content; its BlueprintApplier needs the created id. The fields
// mirror the pages table's columns (api/packages/pages/src/Models/Page.php).
type PageRef struct {
	ID      int64  `json:"id"`
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Content string `json:"content"`
	Active  bool   `json:"active"`
}

// PageUpdate is the pages table's fillable columns as pointers: only the
// non-nil fields are written. It is the write payload the course-builder
// package hands to Pages.UpdatePage; a nil field leaves the column alone.
type PageUpdate struct {
	Slug     *string
	Title    *string
	Content  *string
	AuthorID *int64
	Active   *bool
}

// Pages is the interface the pages package provides and the course-builder
// package calls (its plan is task 105100). Interfaces here are named after
// their providing package and carry only the methods a caller really needs.
type Pages interface {
	// InsertPage stores a new page and answers it. It answers an error when
	// the database rejects the row, for example the author_id foreign key.
	InsertPage(ctx context.Context, slug, title, content string, authorID int64, active bool) (PageRef, error)
	// UpdatePage writes the page's non-nil fillable fields and answers the
	// updated page. It answers a not-found error when no page carries the
	// id.
	UpdatePage(ctx context.Context, id int64, data PageUpdate) (PageRef, error)
	// DeletePage deletes the page and answers whether a row was deleted:
	// false when no page carries the id.
	DeletePage(ctx context.Context, id int64) (bool, error)
	// GetBySlug answers the page with the given slug. It answers a
	// not-found error when no row matches; the caller treats a missing
	// landing page as "use the blueprint fallback".
	GetBySlug(ctx context.Context, slug string) (PageRef, error)
}

// PermissionsSync is the interface the permissions package provides and the
// tenancy provisioner calls: it inserts the permissions the application's
// packages declared into the tenant database the context carries, the way the
// PHP application's PermissionsSeeder seeds them. The tenancy package cannot
// import the permissions package (the permissions package imports tenancy),
// so the permissions step reaches the sync through this contract.
type PermissionsSync interface {
	// SyncTenant inserts every declared permission that the tenant database
	// the context carries does not hold yet. Permissions that already exist
	// are left alone.
	SyncTenant(ctx context.Context) error
}

// Settings is the interface the settings package provides and the tenancy
// demo seeder (ulams:tenant:seed-demo) calls: the public settings the front
// reads, written through the PHP Ulams\Settings\Models\Setting. The settings
// package is not ported yet; its own task provides the implementation. Until
// then contracts.Use answers the missing-provider error and the tests supply a
// fake (port/CONTRACTS.md). The methods carry only what the seeder calls: an
// existence check and an upsert of a public, enumerable setting.
type Settings interface {
	// Has reports whether the tenant database holds the setting with the
	// given group and key, the PHP Setting::query()->where([...])->exists().
	Has(ctx context.Context, group, key string) (bool, error)
	// Put upserts the public, enumerable setting: it creates the setting when
	// the group and key are new and writes its value when they already exist,
	// the PHP updateOrCreate with type=text, public=true, enumerable=true and
	// sort=0.
	Put(ctx context.Context, group, key, value string) error
}

// CommerceChannelProvisioner is the interface the commerce-sylius package
// provides and the tenancy package calls: it gives one tenant its sales
// channel at the commerce provider (ADR 0131: one channel per tenant). The
// tenancy code only knows this contract; the Sylius adapter implements it,
// and without a configured provider the null implementation reports Enabled
// false and the provisioning step is skipped (and not recorded, so it runs
// on the first upgrade after commerce is switched on).
//
// The tenancy package registers the null implementation as the default; the
// commerce-sylius package's second Provide replaces it, the way the PHP
// container's last binding wins. The methods carry plain data (the tenant
// slug, the URLs) instead of the tenancy Tenant model, per the contracts
// rule: the provider copies the fields it needs.
type CommerceChannelProvisioner interface {
	// Enabled reports whether a commerce provider is configured for the
	// deployment. The null implementation answers false.
	Enabled(ctx context.Context) (bool, error)
	// Ensure creates or updates the tenant's channel, idempotently, and
	// points the provider's order events at the tenant API: webhookURL
	// signed with webhookSecret. It answers the channel code the tenant
	// sells through.
	Ensure(ctx context.Context, tenantSlug, webhookURL, webhookSecret string) (string, error)
	// Disable takes the tenant's channel off sale when the tenant is
	// deleted. Orders are kept (accounting retention).
	Disable(ctx context.Context, tenantSlug string) error
}
