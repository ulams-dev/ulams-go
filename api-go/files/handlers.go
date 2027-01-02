package files

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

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
// collection with forPage. The write methods (upload, move, delete) port in
// task 101705 and live below, each behind the single permission its
// FormRequest's authorize() checks — file_create, file_update and
// file_delete — as route middleware (routes.go), the Go counterpart of the
// AuthorizationException the PHP authorize() throws.
//
// The permission check the two read FormRequests' authorize() carries —
// file_list OR file_list_self — is route middleware (routes.go), the Go
// counterpart of the AuthorizationException the PHP authorize() throws.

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

// --- POST /api/admin/file/upload ---------------------------------------------

// mimesExtensions splits the files.mimes config value into the extension list
// the rule.Mimes check carries — the Go counterpart of the "mimes:" rule
// string FileHelper::getMimesRule builds and Laravel parses into extensions.
// An empty config answers no extensions, and the upload rules skip the mimes
// check the way FileUploadRequest's array_filter drops the null rule.
func mimesExtensions() []string {
	raw := Mimes()
	if raw == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	exts := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			exts = append(exts, trimmed)
		}
	}

	return exts
}

// FileUpload is the input the Upload handler validates into, the Go
// counterpart of Ulams\Files\Http\Requests\FileUploadRequest: the target
// directory (required) and the file uploads (required, an array, each a file
// of one of the configured mimes and at most files.max_size_kb kilobytes).
// The PHP request's authorize() checks the file_create permission; the route
// middleware carries it (routes.go).
type FileUpload struct {
	Target string        `json:"target"`
	Files  []*web.Upload `json:"file"`
}

// Rules validates the input the way FileUploadRequest::rules does: the target
// required, the file uploads required, and each upload a file of one of the
// configured mimes and at most files.max_size_kb kilobytes. The mimes rule is
// content-based in the Go framework (rule.Mimes reads the detected format),
// the counterpart of Laravel's mimes rule guessing the type from the bytes.
func (f *FileUpload) Rules() validation.Rules {
	// The PHP file.* rules: required, a file, one of the configured mimes and
	// at most files.max_size_kb kilobytes. The mimes rule is absent when the
	// config holds no mimes, the port skips it the same way.
	elements := []validation.Rule{rule.Required, rule.File}
	if mimes := mimesExtensions(); len(mimes) > 0 {
		elements = append(elements, rule.Mimes(mimes...))
	}
	elements = append(elements, rule.Max(MaxSizeKB()))

	return validation.For(f,
		rule.Field(&f.Target, rule.Required),
		rule.Field(&f.Files, rule.Required, rule.Each(elements...)),
	)
}

// Upload answers POST api/admin/file/upload, the Go port of
// FileApiController@upload: it validates the multipart upload, answers the
// 409 the PHP controller builds when files already exist at the target, and
// otherwise stores every upload and answers the result array inside the
// "files uploaded successfully" envelope.
func Upload(r *web.Request) *web.Response {
	form, err := r.Validate[FileUpload]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP controller hands the raw target to findAll and putAll and
	// Flysystem normalises it; the Go disk rejects a leading slash and a ".."
	// segment, so the port normalises the target the way the service's
	// listInfo does. A target that climbs above the disk root ("../../")
	// keeps its ".." segments and the disk rejects the path, which answers
	// the 500 the PHP test asserts.
	target := normalizeDirectory(form.Target)

	existing, err := FindAll(r, target, form.Files)
	if err != nil {
		return web.Fail(err)
	}

	// The PHP controller calls sendError(..., 409) without return, so the
	// 409 is built and discarded and the upload falls through to putAll and
	// the 200 — the PHP duplicate test asserts 200 twice. The port answers
	// the 409 the PHP sendError builds (see deviations.md).
	if len(existing) > 0 {
		return compat.Error(http.StatusConflict,
			fmt.Sprintf("Following files already exist: %s", strings.Join(existing, ", ")), nil)
	}

	results, err := PutAll(r, target, form.Files)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(results, "files uploaded successfully")
}

// --- POST /api/admin/file/move -----------------------------------------------

// FileMove is the input the Move handler validates into, the Go counterpart
// of Ulams\Files\Http\Requests\FileMoveRequest: the source and destination
// URLs, both required strings. The PHP request's authorize() checks the
// file_update permission; the route middleware carries it (routes.go).
type FileMove struct {
	SourceURL      string `json:"source_url"`
	DestinationURL string `json:"destination_url"`
}

// Rules validates the input the way FileMoveRequest::rules does: the source
// and destination URLs both required strings.
func (f *FileMove) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.SourceURL, rule.Required, rule.String),
		rule.Field(&f.DestinationURL, rule.Required, rule.String),
	)
}

// Move answers POST api/admin/file/move, the Go port of
// FileApiController@move: it validates the source and destination URLs,
// moves the file and answers the boolean result inside the "file moved
// successfully" envelope. A failed move answers the 422 the MoveException
// renders.
func Move(r *web.Request) *web.Response {
	form, err := r.Validate[FileMove]()
	if err != nil {
		return web.Fail(err)
	}

	success, err := MoveFile(r, form.SourceURL, form.DestinationURL)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(success, "file moved successfully")
}

// --- DELETE /api/admin/file/delete -------------------------------------------

// FileDelete is the input the Delete handler validates into, the Go
// counterpart of Ulams\Files\Http\Requests\FileDeleteRequest: the url of the
// file or directory to delete, a required string. The PHP request's
// authorize() checks the file_delete permission; the route middleware carries
// it (routes.go).
type FileDelete struct {
	URL string `json:"url"`
}

// Rules validates the input the way FileDeleteRequest::rules does: the url a
// required string.
func (f *FileDelete) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.URL, rule.Required, rule.String),
	)
}

// checkFileDeleteQuery validates the raw url query parameter the way
// FileDeleteRequest::rules does and answers the 422 the PHP FormRequest does.
// The framework's r.Query answers a 400 for a failed required field, so the
// port checks the raw parameter first, the way the read endpoints'
// checkFileListingQuery does.
func checkFileDeleteQuery(r *web.Request) *web.Response {
	query := r.URL.Query()
	if raw, ok := query["url"]; !ok || raw[0] == "" {
		return web.Invalid("url", "The url field is required.")
	}

	return nil
}

// Delete answers DELETE api/admin/file/delete, the Go port of
// FileApiController@delete: it validates the url query parameter, deletes the
// file or directory and answers the boolean result inside the "file deleted
// successfully" envelope. A path that holds nothing answers the 400 the
// CannotDeleteFile renders; a path that climbs above the disk root answers
// the 405 the DirectoryOutsideOfRoot renders.
func Delete(r *web.Request) *web.Response {
	if res := checkFileDeleteQuery(r); res != nil {
		return res
	}

	form, err := r.Query[FileDelete]()
	if err != nil {
		return web.Fail(err)
	}

	success, err := DeleteFile(r, form.URL)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(success, "file deleted successfully")
}
