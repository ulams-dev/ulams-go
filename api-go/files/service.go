package files

import (
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/storage"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/models"
	"app/permissions"
	"app/tenancy"
)

// This file ports Ulams\Files\Http\Services\FileService
// (api/packages/files/src/Http/Services/FileService.php), the service
// behind the five file endpoints: the only place that touches the storage
// disk and the users.access_to_directories column. The PHP class is a
// singleton bound to FileServiceContract; the Go port is a set of plain
// functions taking the context first (the house pattern — there is no
// interface layer in Go unless another package needs one). Every disk
// operation goes through tenancy.Disk(ctx), the tenant's disk, the Go
// counterpart of PHP's default disk; the access_to_directories read and
// write go through models.User with model.Update, the Go counterpart of
// UserRepositoryContract::update.

// Entry is one listing entry the service produces, the Go counterpart of
// FileService::metadataToArray's array: the JSON shape the handlers wrap
// (task 101704/101705). The mime is "directory" for a directory;
// created_at is the entry's last-modified time in RFC3339, or null when
// the disk reports none.
type Entry struct {
	Name      string  `json:"name"`
	URL       string  `json:"url"`
	CreatedAt *string `json:"created_at"`
	Mime      string  `json:"mime"`
	IsDir     bool    `json:"isDir"`
}

// UploadResult is one upload result the service produces, the Go
// counterpart of the array FileService::putAll maps its stored paths into.
// The Name is the FULL storage path, not the basename — the PHP quirk the
// port keeps.
type UploadResult struct {
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	Mime      string `json:"mime"`
	URL       string `json:"url"`
}

// FindAll is the Go port of FileService::findAll: the cleaned filename of
// every upload under directory, restricted to the paths that already exist
// on the tenant's disk. The upload handler uses it for its duplicate check.
func FindAll(ctx context.Context, directory string, uploads []*web.Upload) ([]string, error) {
	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return nil, err
	}

	found := []string{}
	for _, upload := range uploads {
		// The PHP findAll joins $directory . '/' . $name and hands the path
		// to Flysystem, which normalises it; the Go disk rejects a leading
		// slash, so the port joins the way Upload.StoreAs does — the bare
		// name at the disk root when the directory is empty. The upload
		// handler answers the normalized directory (normalizeDirectory), so
		// the empty directory is the disk root.
		p := cleanFilenameString(upload.Name)
		if directory != "" {
			p = directory + "/" + p
		}

		exists, err := disk.Exists(ctx, p)
		if err != nil {
			return nil, err
		}
		if exists {
			found = append(found, p)
		}
	}

	return found, nil
}

// PutAll is the Go port of FileService::putAll: stores every upload under
// directory with its cleaned filename and returns one result per upload.
// A failed store answers PutAllError, the PHP PutAllException.
func PutAll(ctx context.Context, directory string, uploads []*web.Upload) ([]UploadResult, error) {
	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return nil, err
	}

	results := make([]UploadResult, 0, len(uploads))
	for _, upload := range uploads {
		// The PHP putFileAs returns false on failure; the Go StoreAs
		// answers an error, which becomes the PutAllException.
		stored, err := upload.StoreAs(ctx, disk, directory, cleanFilenameString(upload.Name))
		if err != nil {
			return nil, NewPutAllError(upload.Name, directory)
		}

		mime, err := disk.MimeType(ctx, stored)
		if err != nil {
			return nil, err
		}

		url, err := diskURL(ctx, disk, stored)
		if err != nil {
			return nil, err
		}

		results = append(results, UploadResult{
			Name:      stored,
			CreatedAt: time.Now().Format(time.RFC3339),
			Mime:      mime,
			URL:       url,
		})
	}

	return results, nil
}

// ListInfo is the Go port of FileService::listInfo: the top-level contents
// of directory the user may access, directories first. A directory that
// climbs above the disk root answers DirectoryOutsideOfRootError, the PHP
// DirectoryOutsideOfRootException.
func ListInfo(ctx context.Context, directory string) ([]Entry, error) {
	if err := IsOfBounds(directory); err != nil {
		return nil, NewDirectoryOutsideOfRootError(directory)
	}

	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return nil, err
	}

	user := models.CurrentUser(ctx)
	if user == nil {
		return nil, errors.New("files: no authenticated user")
	}

	return listEntries(ctx, disk, user, directory, false)
}

// FindByNameEntries is the Go port of FileService::findByName: everything
// below directory whose name matches, directories first. The name filter is
// the PHP one: the basename contains the raw name, the slug of the name, or
// the cleaned filename string. The task 101704 handler for GET
// api/admin/file/find carries the FindByName name (the PHP controller
// method), so the service function carries the Entries suffix — Go forbids
// two package-level functions with the same name.
func FindByNameEntries(ctx context.Context, directory, name string) ([]Entry, error) {
	if err := IsOfBounds(directory); err != nil {
		return nil, NewDirectoryOutsideOfRootError(directory)
	}

	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return nil, err
	}

	user := models.CurrentUser(ctx)
	if user == nil {
		return nil, errors.New("files: no authenticated user")
	}

	entries, err := listEntries(ctx, disk, user, directory, true)
	if err != nil {
		return nil, err
	}

	matched := entries[:0]
	for _, entry := range entries {
		if matchesName(entry.Name, name) {
			matched = append(matched, entry)
		}
	}

	return matched, nil
}

// DeleteFile is the Go port of FileService::delete: strips the disk's URL
// prefix from url, bounds-checks the path, and removes the directory or
// the file. A path that climbs above the disk root answers
// DirectoryOutsideOfRootError; a path that holds nothing answers
// CannotDeleteFileError. The task 101705 handler for DELETE
// api/admin/file/delete carries the Delete name (the PHP controller
// method), so the service function carries the File suffix — Go forbids
// two package-level functions with the same name (the FindByNameEntries
// precedent, deviations.md 27).
func DeleteFile(ctx context.Context, url string) (bool, error) {
	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return false, err
	}

	p, err := urlToPath(ctx, disk, url)
	if err != nil {
		return false, err
	}

	if err := IsOfBounds(p); err != nil {
		return false, NewDirectoryOutsideOfRootError(url)
	}

	// The PHP comment carries over: not File::isDirectory(disk->path()) —
	// on S3 the path is only an object key, and a "directory" there is a
	// key prefix that exists() does not see.
	isDir, err := disk.DirectoryExists(ctx, p)
	if err != nil {
		return false, err
	}

	deleted := false
	switch {
	case isDir:
		if err := disk.DeleteDirectory(ctx, p); err != nil {
			return false, err
		}
		deleted = true
	default:
		exists, err := disk.Exists(ctx, p)
		if err != nil {
			return false, err
		}
		if exists {
			if err := disk.Delete(ctx, p); err != nil {
				return false, err
			}
			deleted = true
		}
	}

	if !deleted {
		return false, NewCannotDeleteFileError(url)
	}

	return true, nil
}

// MoveFile is the Go port of FileService::move: moves the file at sourceURL
// to destinationURL on the tenant's disk. A failed move answers MoveError,
// the PHP MoveException (the PHP method also answers it for Flysystem's
// FileNotFoundException; the Go disk answers an error for a missing source
// the same way). The task 101705 handler for POST api/admin/file/move
// carries the Move name (the PHP controller method), so the service
// function carries the File suffix — Go forbids two package-level
// functions with the same name (the FindByNameEntries precedent,
// deviations.md 27).
func MoveFile(ctx context.Context, sourceURL, destinationURL string) (bool, error) {
	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return false, err
	}

	source, err := urlToPath(ctx, disk, sourceURL)
	if err != nil {
		return false, err
	}

	destination, err := urlToPath(ctx, disk, destinationURL)
	if err != nil {
		return false, err
	}

	if err := disk.Move(ctx, source, destination); err != nil {
		return false, NewMoveError(sourceURL, destinationURL)
	}

	return true, nil
}

// AddUserAccessToDirectory is the Go port of
// FileService::addUserAccessToDirectory: append the directory to the
// user's access list and save it through the user row. The returned list
// carries the appended entry even when it duplicates an existing one —
// the PHP method returns the pre-dedupe list; the saved column is
// deduplicated (PHP's array_unique).
func AddUserAccessToDirectory(ctx context.Context, user *models.User, directoryName string) ([]string, error) {
	directories := userAccessToDirectories(user)
	directories = append(directories, directoryName)

	if err := saveUserAccessToDirectory(ctx, user, directories); err != nil {
		return nil, err
	}

	return directories, nil
}

// RemoveUserAccessToDirectory is the Go port of
// FileService::removeUserAccessToDirectory: drop every entry equal to the
// directory (PHP's array_filter with !==) and save the rest.
func RemoveUserAccessToDirectory(ctx context.Context, user *models.User, directoryName string) ([]string, error) {
	directories := userAccessToDirectories(user)

	kept := directories[:0]
	for _, directory := range directories {
		if directory != directoryName {
			kept = append(kept, directory)
		}
	}

	if err := saveUserAccessToDirectory(ctx, user, kept); err != nil {
		return nil, err
	}

	return kept, nil
}

// CheckUserAccessToFile is the Go port of
// FileService::checkUserAccessToFile: a user holding the file_list
// permission sees everything; otherwise the entry at path is visible when
// it is a directory whose subdirectories intersect the user's
// access_to_directories, or when the path contains one of the user's
// access_to_directories (PHP's Str::contains).
func CheckUserAccessToFile(ctx context.Context, disk *storage.Disk, user *models.User, p string, isDir bool) (bool, error) {
	can, err := permissions.Can(ctx, user, PermissionFileList)
	if err != nil {
		return false, err
	}
	if can {
		return true, nil
	}

	directories := userAccessToDirectories(user)

	if isDir {
		// The PHP array_intersect of the disk's allDirectories and the
		// user's access list: any subdirectory of the entry the user may
		// access makes the entry visible.
		for sub, err := range disk.AllDirectories(ctx, p) {
			if err != nil {
				return false, err
			}
			if slices.Contains(directories, sub) {
				return true, nil
			}
		}
	}

	for _, directory := range directories {
		if strings.Contains(p, directory) {
			return true, nil
		}
	}

	return false, nil
}

// IsOfBounds is the Go port of FileService::isOfBounds: collapse /./ and
// x/../ segments until none is left, and answer errOutOfBounds when a ../
// remains — the path escapes the disk root. The PHP method returns true or
// throws \LogicException, which listInfo, findByName and delete convert to
// DirectoryOutsideOfRootException; the Go port answers nil or the
// sentinel and the callers build the exception.
func IsOfBounds(p string) error {
	if strings.Contains(collapseSegments(p), "../") {
		return errOutOfBounds
	}

	return nil
}

// collapseSegments is the PHP isOfBounds collapsing, shared by IsOfBounds
// (which checks the result for a remaining ../) and normalizeDirectory (which
// hands the result to the Go disk): collapse /./ and x/../ segments until
// none is left, and answer the path with a leading slash.
func collapseSegments(p string) string {
	abs := "/" + strings.Trim(p, "/")

	for {
		next := reCollapseDot.ReplaceAllString(abs, "/")
		next = reCollapseUp.ReplaceAllStringFunc(next, func(match string) string {
			// The PHP rule carries a negative lookahead, #/(?!\.\.)[^/]+/\.\./#:
			// a segment that starts with ".." does not collapse. Go's
			// regexp has no lookahead, so the port matches the segment
			// and skips the ones starting with ".." by hand.
			segment := match[1 : len(match)-len("/../")]
			if strings.HasPrefix(segment, "..") {
				return match
			}
			return "/"
		})
		if next == abs {
			break
		}
		abs = next
	}

	return abs
}

// normalizeDirectory answers the path the Go disk accepts for p: the
// segments the PHP isOfBounds rules collapse, collapsed, and the leading and
// trailing slashes trimmed. The Go disk rejects a leading slash and a ".."
// segment (clean: "storage paths are relative"), while the PHP Flysystem
// disk normalises both away; IsOfBounds has already checked the bounds, so
// the collapsed path stays in bounds. The PHP service hands the raw
// directory to Flysystem, which normalises it; the Go port normalises it here.
func normalizeDirectory(p string) string {
	return strings.Trim(collapseSegments(p), "/")
}

var (
	// reCollapseDot is the PHP isOfBounds rule #(/\.?/)#: a slash, an
	// optional dot and a slash collapse to a single slash.
	reCollapseDot = regexp.MustCompile(`/\.?/`)
	// reCollapseUp is the PHP isOfBounds rule #/(?!\.\.)[^/]+/\.\./#:
	// /segment/../ collapses to / (the port skips the ".." segments by
	// hand, see IsOfBounds).
	reCollapseUp = regexp.MustCompile(`/([^/]+)/\.\./`)
)

// errOutOfBounds is the sentinel IsOfBounds answers when the path climbs
// above the disk root, the Go counterpart of the \LogicException the PHP
// isOfBounds throws.
var errOutOfBounds = errors.New("files: the path climbs above the disk root")

// listEntries is the PHP listInfo/findByName pipeline: list the contents
// of directory on disk — the top level when recursive is false, everything
// below it when true — filter them by the user's access, build one Entry
// per surviving path and sort directories first (PHP's sortByDesc('isDir')).
func listEntries(ctx context.Context, disk *storage.Disk, user *models.User, directory string, recursive bool) ([]Entry, error) {
	entries := []Entry{}

	// The Go disk rejects a leading slash and a ".." segment while the PHP
	// Flysystem disk normalises them away; IsOfBounds has already checked
	// the bounds, so the collapsed path stays in bounds.
	directory = normalizeDirectory(directory)

	files := disk.Files(ctx, directory)
	if recursive {
		files = disk.AllFiles(ctx, directory)
	}
	for p, err := range files {
		if err != nil {
			return nil, err
		}

		seen, err := CheckUserAccessToFile(ctx, disk, user, p, false)
		if err != nil {
			return nil, err
		}
		if !seen {
			continue
		}

		entry, err := metadataToArray(ctx, disk, p, false)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}

	dirs := disk.Directories(ctx, directory)
	if recursive {
		dirs = disk.AllDirectories(ctx, directory)
	}
	for p, err := range dirs {
		if err != nil {
			return nil, err
		}

		seen, err := CheckUserAccessToFile(ctx, disk, user, p, true)
		if err != nil {
			return nil, err
		}
		if !seen {
			continue
		}

		entry, err := metadataToArray(ctx, disk, p, true)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}

	sortDirectoriesFirst(entries)

	return entries, nil
}

// sortDirectoriesFirst is the Go port of the PHP sortByDesc('isDir'):
// directories come first, the relative order inside each group stable.
func sortDirectoriesFirst(entries []Entry) {
	slices.SortStableFunc(entries, func(a, b Entry) int {
		switch {
		case a.IsDir && !b.IsDir:
			return -1
		case !a.IsDir && b.IsDir:
			return 1
		default:
			return 0
		}
	})
}

// metadataToArray is the Go port of FileService::metadataToArray: one
// listing entry for the path on disk. The mime is "directory" for a
// directory; created_at is the entry's last-modified time in RFC3339, or
// null when the disk reports none (PHP's timestamp/last_modified/null
// chain).
func metadataToArray(ctx context.Context, disk *storage.Disk, p string, isDir bool) (Entry, error) {
	entry := Entry{
		Name:  path.Base(p),
		IsDir: isDir,
	}

	url, err := diskURL(ctx, disk, p)
	if err != nil {
		return Entry{}, err
	}
	entry.URL = url

	if isDir {
		entry.Mime = "directory"
	} else {
		mime, err := disk.MimeType(ctx, p)
		if err != nil {
			return Entry{}, err
		}
		entry.Mime = mime
	}

	if meta, err := disk.Stat(ctx, p); err == nil && !meta.LastModified.IsZero() {
		created := meta.LastModified.Format(time.RFC3339)
		entry.CreatedAt = &created
	}

	return entry, nil
}

// matchesName is the Go port of the findByName name filter: the basename
// contains the raw name, the slug of the name, or the cleaned filename
// string — PHP's Str::contains($basename, [$name, Str::slug($name),
// $this->cleanFilenameString($name)]).
func matchesName(basename, name string) bool {
	for _, needle := range []string{name, str.Slug(name), cleanFilenameString(name)} {
		if strings.Contains(basename, needle) {
			return true
		}
	}

	return false
}

// cleanFilenameString is the Go port of FileService::cleanFilenameString
// (the PHP class carries it twice — cleanFilename for an UploadedFile and
// cleanFilenameString for a string do the same thing): the slug of the
// filename without its extension, joined with the original extension. A
// filename without an extension gets the PHP trailing dot.
func cleanFilenameString(filename string) string {
	base, ext := filename, ""
	if i := strings.LastIndexByte(filename, '.'); i >= 0 {
		base, ext = filename[:i], filename[i+1:]
	}

	return str.Slug(base) + "." + ext
}

// urlToPath is the Go port of FileService::urlToPath: strip the disk's URL
// prefix from url when it carries one. The PHP method leaves the leading
// slash Flysystem normalizes away; the Go disk rejects it, so the port
// trims it.
func urlToPath(ctx context.Context, disk *storage.Disk, url string) (string, error) {
	if prefix, err := diskBaseURL(ctx, disk); err == nil && prefix != "" {
		url = strings.TrimPrefix(url, prefix)
	}

	return strings.TrimPrefix(url, "/"), nil
}

// diskBaseURL returns the URL prefix the disk serves its files under, the
// Go counterpart of PHP's trim($disk->url('/'), '/'). The Go disk has no
// root-URL call, so the port asks for the URL of a probe path and strips
// it back off. A disk without public URLs (a tenant's local directory)
// answers an unsupported error; the callers treat that as "no prefix".
func diskBaseURL(ctx context.Context, disk *storage.Disk) (string, error) {
	const probe = "ulams-files-base-probe"

	url, err := disk.URL(ctx, probe)
	if err != nil {
		return "", err
	}

	return strings.TrimSuffix(url, "/"+probe), nil
}

// diskURL returns the public URL of path on disk. A disk without public
// URLs (a tenant's local directory beneath storage/app/tenants) answers an
// unsupported error; the port degrades to the empty string the way the
// settings package degrades its image and file values. See
// port/packages/settings/deviations.md.
func diskURL(ctx context.Context, disk *storage.Disk, p string) (string, error) {
	url, err := disk.URL(ctx, p)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return "", nil
		}
		return "", err
	}

	return url, nil
}

// userAccessToDirectories is the Go port of
// FileService::getUserAccessToDirectories: the user's
// access_to_directories column decoded, or the empty list when the column
// is null.
func userAccessToDirectories(user *models.User) []string {
	if user.AccessToDirectories == nil {
		return []string{}
	}

	return user.AccessToDirectories.V
}

// saveUserAccessToDirectory is the Go port of
// FileService::saveUserAccessToDirectory: write the deduplicated list
// (PHP's array_unique) to the user's access_to_directories column through
// the user row, the Go counterpart of UserRepositoryContract::update.
func saveUserAccessToDirectory(ctx context.Context, user *models.User, directories []string) error {
	unique := uniqueStrings(directories)
	if unique == nil {
		unique = []string{}
	}

	if err := model.Update(ctx, user, db.Values{
		"access_to_directories": db.JSON[[]string]{V: unique},
	}); err != nil {
		return err
	}

	return nil
}

// uniqueStrings is the Go port of PHP's array_unique: the first occurrence
// of every value, in order.
func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			unique = append(unique, value)
		}
	}

	return unique
}
