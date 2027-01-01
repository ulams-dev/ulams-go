package files

import (
	"math"
	"strconv"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
)

// This file ports the two read endpoints of the files package's
// FileApiController (api/packages/files/src/Http/Controllers/
// FileApiController.php): list (l.48-63) and findByName (l.79-97). Both
// answer the manual pagination envelope the PHP controller builds by hand —
// current_page, per_page, last_page, total and the nested data — through
// UlamsBaseController::sendResponse; this is NOT the framework paginator
// envelope (compat.Paginated's data/meta shape), because the PHP endpoints
// never paginated with Eloquent — they listed the disk and sliced the
// collection with forPage. The write methods (upload, move, delete) belong
// to task 101705.
//
// The permission check the two FormRequests' authorize() carries — file_list
// OR file_list_self — is route middleware (routes.go), the Go counterpart of
// the AuthorizationException the PHP authorize() throws.

// FileListing is the input the List handler validates into, the Go
// counterpart of Ulams\Files\Http\Requests\FileListingRequest: the
// directory query parameter (required) and the page and perPage parameters
// (nullable integers). The PHP request's getPage()/getPerPage() default the
// page to 1 and the perPage to 50; the port applies the same defaults.
type FileListing struct {
	Directory string `json:"directory"`
	Page      *int   `json:"page"`
	PerPage   *int   `json:"perPage"`
}

// Rules validates the input the way FileListingRequest::rules does: the
// directory required, the page a nullable integer of at least 1 and the
// perPage a nullable integer of at least 0.
func (f *FileListing) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Directory, rule.Required),
		rule.Field(&f.Page, rule.Integer, rule.Min(1)),
		rule.Field(&f.PerPage, rule.Integer, rule.Min(0)),
	)
}

// FileFindByName is the input the FindByName handler validates into, the Go
// counterpart of Ulams\Files\Http\Requests\FileFindByNameRequest: the
// directory and name query parameters (both required) and the page and
// perPage parameters (nullable integers).
type FileFindByName struct {
	Directory string `json:"directory"`
	Name      string `json:"name"`
	Page      *int   `json:"page"`
	PerPage   *int   `json:"perPage"`
}

// Rules validates the input the way FileFindByNameRequest::rules does: the
// directory and the name required, the page a nullable integer of at least
// 1 and the perPage a nullable integer of at least 0.
func (f *FileFindByName) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Directory, rule.Required),
		rule.Field(&f.Name, rule.Required),
		rule.Field(&f.Page, rule.Integer, rule.Min(1)),
		rule.Field(&f.PerPage, rule.Integer, rule.Min(0)),
	)
}

// checkFileListingQuery validates the raw query parameters the way the two
// FormRequests' rules do and answers the 422 the PHP FormRequest does, with
// the Laravel messages. The framework's r.Query is lenient for optional
// fields — it drops a parameter that fails a rule instead of answering the
// 422 — so the port checks the raw parameters first, the way the auth
// package's checkAdminListQuery does. An empty value reads as null, the way
// the PHP ConvertEmptyStringsToNull middleware turns it.
func checkFileListingQuery(r *web.Request, withName bool) *web.Response {
	query := r.URL.Query()

	// directory: required.
	if raw, ok := query["directory"]; !ok || raw[0] == "" {
		return web.Invalid("directory", "The directory field is required.")
	}

	// name: required, the find endpoint only.
	if withName {
		if raw, ok := query["name"]; !ok || raw[0] == "" {
			return web.Invalid("name", "The name field is required.")
		}
	}

	// page: nullable, integer, min:1.
	if raw, ok := query["page"]; ok && raw[0] != "" {
		value, err := strconv.Atoi(raw[0])
		if err != nil {
			return web.Invalid("page", "The page must be an integer.")
		}
		if value < 1 {
			return web.Invalid("page", "The page must be at least 1.")
		}
	}

	// perPage: nullable, integer, min:0.
	if raw, ok := query["perPage"]; ok && raw[0] != "" {
		value, err := strconv.Atoi(raw[0])
		if err != nil {
			return web.Invalid("perPage", "The perPage must be an integer.")
		}
		if value < 0 {
			return web.Invalid("perPage", "The perPage must be at least 0.")
		}
	}

	return nil
}

// List answers GET api/admin/file/list, the Go port of
// FileApiController@list: the top-level contents of the directory the user
// may access, inside the manual pagination envelope the PHP controller
// builds by hand and answers through sendResponse with the "file list
// fetched successfully" message.
func List(r *web.Request) *web.Response {
	if res := checkFileListingQuery(r, false); res != nil {
		return res
	}

	form, err := r.Query[FileListing]()
	if err != nil {
		return web.Fail(err)
	}

	entries, err := ListInfo(r, form.Directory)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newFileListPage(entries, form.Page, form.PerPage), "file list fetched successfully")
}

// FindByName answers GET api/admin/file/find, the Go port of
// FileApiController@findByName: everything below the directory whose name
// matches, inside the same manual pagination envelope and the same message.
func FindByName(r *web.Request) *web.Response {
	if res := checkFileListingQuery(r, true); res != nil {
		return res
	}

	form, err := r.Query[FileFindByName]()
	if err != nil {
		return web.Fail(err)
	}

	entries, err := FindByNameEntries(r, form.Directory, form.Name)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(newFileListPage(entries, form.Page, form.PerPage), "file list fetched successfully")
}

// fileListPage is the manual pagination envelope the two endpoints answer
// inside data: the PHP controller's hand-built array, the keys in the order
// the PHP array carries them (current_page, per_page, last_page, total,
// data). The framework paginator envelope (compat.Paginated) has a different
// shape — the items under data, the state under meta — and the PHP endpoints
// never used it.
type fileListPage struct {
	CurrentPage int     `json:"current_page"`
	PerPage     int     `json:"per_page"`
	LastPage    int     `json:"last_page"`
	Total       int     `json:"total"`
	Data        []Entry `json:"data"`
}

// newFileListPage builds the manual pagination envelope: the page and
// perPage defaults the PHP request's getPage()/getPerPage() carry (1 and 50),
// the last_page the PHP ceil($list->count() / $perPage), and the data the
// collection sliced forPage($page, $perPage)->values() — the entries of one
// page, an empty array when the page is out of bounds or the perPage is 0.
func newFileListPage(entries []Entry, page, perPage *int) fileListPage {
	currentPage := 1
	if page != nil {
		currentPage = *page
	}

	size := 50
	if perPage != nil {
		size = *perPage
	}

	total := len(entries)

	// The PHP ceil($list->count() / $perPage). A perPage of 0 divides by
	// zero in PHP 8 (a 500); the port answers 0 — see deviations.md.
	lastPage := 0
	if size > 0 {
		lastPage = int(math.Ceil(float64(total) / float64(size)))
	}

	// The PHP Collection::forPage: offset (page-1)*perPage, take perPage.
	data := []Entry{}
	if size > 0 {
		start := (currentPage - 1) * size
		if start < total {
			end := start + size
			if end > total {
				end = total
			}

			data = entries[start:end]
		}
	}

	return fileListPage{
		CurrentPage: currentPage,
		PerPage:     size,
		LastPage:    lastPage,
		Total:       total,
		Data:        data,
	}
}