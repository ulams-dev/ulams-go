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

import (
	"context"

	"go.laravel.com/storage"
	"go.laravel.com/web"
)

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
//
// The auth package IS the users package: the PHP Ulams\Auth package carries
// the User model and the user service. Task 101304 (the auth user service)
// provides this contract — Find by id answers a UserRef — so the auth
// service task registers the implementation, not a separate users package.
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

// AdministrableConfig is the interface the settings package provides and
// the other ported packages call: the Go counterpart of the PHP
// Ulams\Settings\Facades\AdministrableConfig facade over the
// AdministrableConfigService. The PHP packages register their
// admin-editable config keys at boot and read and write their values
// through the facade; the Go port carries the same two operations across
// the package boundary. The settings package provides the implementation
// over its AdministrableConfigService (task 101203); the auth package's
// settings provider (task 101309) registers its keys through it, and the
// auth config reads the admin-editable values through it. The interface
// carries only the operations a cross-package caller needs; the service's
// write path (SetConfig) stays inside the settings package, whose admin
// handlers call the concrete service.
type AdministrableConfig interface {
	// RegisterConfig registers one administrable config key: the key
	// (dot-separated, e.g. "ulams_auth.registration"), its validation
	// rules (Laravel rule strings, e.g. "required", "in:enabled,disabled"),
	// and the public and readonly flags. The defaults match the PHP
	// registerConfig signature (public true, readonly false).
	// Registrations are global — every tenant shares them — and
	// re-registering a key replaces its registration, so callers may run
	// this at every application build.
	RegisterConfig(key string, rules []string, public, readonly bool)
	// GetConfig answers the registered config entry for the key: the
	// registration merged with the tenant's current value under "value",
	// or an empty map when the key is not registered. The value comes
	// from the tenant's cache or config table, loaded lazily on first
	// use; the context carries the tenant.
	GetConfig(ctx context.Context, key string) (map[string]any, error)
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

// CategoryRef is the category data that crosses the package boundary: the
// fields the categories package's CategoryResource renders (id, name,
// description, slug, icon, icon_class, is_active, parent_id, order and the
// published-course count) without importing the categories package or its
// model. The fields mirror the categories table's columns
// (api/packages/categories/src/Models/Category.php); the provider copies
// them, computing name_with_breadcrumbs and the icon URL itself.
type CategoryRef struct {
	ID          int64
	Name        string
	Description string
	Slug        string
	Icon        string
	IconClass   string
	IsActive    bool
	ParentID    *int64
	Order       int
	Count       int
}

// Categories is the interface the categories package provides and the auth
// package calls: the user service validates the interests a user update
// names against the categories table, and the user resources render the
// users' interests as category data. The categories package is not ported
// yet; its own task provides the implementation. Until then contracts.Use
// answers the missing-provider error and the auth tests supply a fake
// (port/CONTRACTS.md). The methods carry only what auth really needs.
type Categories interface {
	// Exists reports which of the given category ids exist in the tenant
	// database, keyed by id: an id the map does not carry (or that maps to
	// false) does not exist. The auth user service rejects an interest the
	// map does not confirm.
	Exists(ctx context.Context, ids []int64) (map[int64]bool, error)
	// Data returns the category data for the given ids, in any order; an id
	// with no row is simply absent from the answer. The auth user resources
	// render the users' interests from it.
	Data(ctx context.Context, ids []int64) ([]CategoryRef, error)
}

// FieldMeta is the metadata of one model-fields field: the type the value is
// stored as and the metadata columns the user resources and the user-list
// filters need (api/packages/model-fields/src/Models/Metadata.php). The
// rules and extra columns are JSON in the database; the provider decodes
// them into maps.
type FieldMeta struct {
	Name       string
	Type       string
	Default    string
	Rules      map[string]any
	Extra      map[string]any
	Visibility int
}

// ModelFields is the interface the model-fields package provides and the
// auth package calls for the users' additional fields: the user resources
// render the users' additional field values, the user service writes them,
// and the user-list filters type their criteria by the fields' metadata.
// The model-fields package is not ported yet; its own task provides the
// implementation. Until then contracts.Use answers the missing-provider
// error and the auth tests supply a fake (port/CONTRACTS.md). The methods
// carry only what auth really needs.
type ModelFields interface {
	// FieldTypes returns the metadata of the additional fields of the given
	// class type (the PHP morph class name, e.g. the auth user class),
	// keyed by field name. The auth user-list filter builds one criterion
	// per query parameter the map names, typed by the field's type.
	FieldTypes(ctx context.Context, classType string) (map[string]FieldMeta, error)
	// ValuesForUser returns the user's additional field values, keyed by
	// field name. The auth user resources render them.
	ValuesForUser(ctx context.Context, userID int64) (map[string]string, error)
	// SetValuesForUser writes the user's additional field values: a field
	// the map names is created or updated, a field the user holds that the
	// map does not name is left alone (the PHP ModelFields trait's
	// updateOrCreate per entry).
	SetValuesForUser(ctx context.Context, userID int64, values map[string]string) error
}

// Files is the interface the files package provides and the unported
// packages (topic-types, courses, categories, stationary-events, webinar,
// cart, consultations) call: the Go counterpart of the upload branch of
// Ulams\Files\Helpers\FileHelper::getFilePath
// (api/packages/files/src/Helpers/FileHelper.php). No ported package calls
// it yet; the unported ones will once they are ported. The files package
// provides the implementation with contracts.Provide in its Register.
type Files interface {
	// StorePublicly stores the uploaded file on the tenant's disk under
	// dir with its slugified name and original extension, and answers the
	// stored path — the GetFilePath upload branch, the PHP
	// storePubliclyAs call. It answers an error when the disk write fails.
	StorePublicly(ctx context.Context, file *web.Upload, dir string) (string, error)
}

// Uploads is the interface the uploads package provides and the consumer
// packages (scorm, cmi5, courses-import-export, interactive, course-builder,
// liascript) call: the Go counterpart of the Ulams\Uploads\UploadGuard
// singleton and the zip inspector and extractor the other packages reach
// through the container (api/packages/uploads/src/UploadGuard.php). A
// consumer cannot import app/uploads, so it reads this contract with
// contracts.Use and calls these methods.
type Uploads interface {
	// Check validates an upload against the policy of its kind (the PHP
	// UploadGuard::check): the size limit, the allowed extensions, the MIME
	// type sniffed from the content, the virus scan and, for a .zip with a
	// zip profile, the zip inspection. The originalName is the name the
	// extension is checked against; an empty originalName answers the
	// upload's client name. It answers a *UploadRejected with the reason
	// "missing", "too_large", "wrong_type", "infected", "scan_failed" or
	// the inspector's reasons ("zip_slip", "symlink", "zip_bomb", ...) when
	// the file fails the policy, and a plain error for an unknown kind.
	Check(ctx context.Context, file *web.Upload, kind, originalName string) error
	// LimitsFor answers the zip limits of a kind's zip profile (the PHP
	// UploadGuard::limitsFor): the limits the scorm, cmi5 and
	// courses-import-export services pass to Inspect and ExtractToDisk. It
	// answers a plain error for an unknown kind.
	LimitsFor(ctx context.Context, kind string) (ZipLimits, error)
	// Inspect opens the zip at zipPath read-only and inspects it against
	// the limits (the PHP ZipInspector::inspect). It answers the entries in
	// archive order, directories included, or a *UploadRejected naming the
	// first hostile thing the archive holds.
	Inspect(ctx context.Context, zipPath string, limits ZipLimits) ([]ZipEntry, error)
	// ExtractToDisk extracts the zip entry by entry under prefix/ on the
	// disk (the PHP SafeExtractor::extractToDisk) and answers the written
	// paths, relative to the disk root. A nil limits answers the PHP
	// defaults. It answers a *UploadRejected when an entry is hostile or
	// the archive expands beyond the limits.
	ExtractToDisk(ctx context.Context, zipPath string, disk *storage.Disk, prefix string, limits *ZipLimits) ([]string, error)
	// ExtractToDirectory extracts the zip into a local directory, created
	// when missing (the PHP SafeExtractor::extractToDirectory), and answers
	// the written paths, relative to the directory. A nil limits answers
	// the PHP defaults.
	ExtractToDirectory(ctx context.Context, zipPath, directory string, limits *ZipLimits) ([]string, error)
}

// ZipLimits are the zip-hardening limits the uploads package applies to an
// archive, the Go counterpart of the PHP Ulams\Uploads\Zip\ZipLimits value
// object (api/packages/uploads/src/Zip/ZipLimits.php). The PHP defaults are
// 5000 entries, 2 GiB of total uncompressed data, 1 GiB per entry and a
// compression ratio of 200. StripLeadingSlash treats "/a/b" as "a/b" instead
// of rejecting it: only for course exports made before the exporter was
// fixed (it wrote every entry with a leading slash).
type ZipLimits struct {
	MaxEntries        int64
	MaxUncompressed   int64
	MaxEntrySize      int64
	MaxRatio          int
	StripLeadingSlash bool
}

// ZipEntry is one archive entry that passed the inspector, the Go
// counterpart of the PHP Ulams\Uploads\Zip\ZipEntry value object
// (api/packages/uploads/src/Zip/ZipEntry.php). Path is the normalised
// relative path (forward slashes, no "." segments, no trailing slash) under
// which the entry may be written.
type ZipEntry struct {
	Index          int
	Name           string
	Path           string
	IsDirectory    bool
	Size           int64
	CompressedSize int64
}

// UploadRejected is the Go counterpart of the PHP
// Ulams\Uploads\Exceptions\UploadRejected
// (api/packages/uploads/src/Exceptions/UploadRejected.php): an upload or
// archive failed the upload guard. Reason is a stable machine code (e.g.
// "zip_slip", "zip_bomb", "too_large"); Message is safe to show to the
// author. The PHP policy-lifecycle and living-course packages catch this
// error, so it lives in contracts: a ported package may not import
// app/uploads.
type UploadRejected struct {
	Reason  string
	Message string
}

// NewUploadRejected builds the rejection: reason is the stable machine code,
// message the author-safe text.
func NewUploadRejected(reason, message string) *UploadRejected {
	return &UploadRejected{Reason: reason, Message: message}
}

// Error implements the error interface; the message is the author-safe text.
// The rejection is found with errors.As:
//
//	var rejected *contracts.UploadRejected
//	errors.As(err, &rejected)
func (e *UploadRejected) Error() string { return e.Message }
