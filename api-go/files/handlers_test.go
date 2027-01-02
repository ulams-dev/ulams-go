package files_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"

	"app/files"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the files package's two read-endpoint test classes:
// FilesApiListTest (api/packages/files/tests/Api/FilesApiListTest.php, 7
// methods) and FilesApiFindByNameTest
// (api/packages/files/tests/Api/FilesApiFindByNameTest.php, 6 methods), plus
// the guest 401, the no-permission 403 and the two-tenant isolation test.
//
// The tenants run on the local fallback disk (the test client carries no
// AWS_* variables, so tenancy.Disk gives each tenant a directory beneath
// storage/app/tenants, isolated per test by the APP_BASE_PATH the harness
// sets). The built local disk has no public URL, so every entry's url
// degrades to the empty string (port/packages/files/deviations.md 10), and
// the disk's Stat rejects non-regular files, so a directory entry's
// created_at is null (deviations.md 12) — the PHP test asserts a timestamp
// for directories; the Go port answers null.

// testFileContent is the content the tests store. The local disk derives the
// mime from the file's extension, so the content only has to be non-empty.
var testFileContent = []byte("ulams files endpoint test content")

// fileQuery builds the query string for a list or find request, encoding
// every value the way PHP's http_build_query does.
func fileQuery(params map[string]string) string {
	query := url.Values{}
	for key, value := range params {
		query.Set(key, value)
	}

	return query.Encode()
}

// entryByName answers the listing entry with the given name.
func entryByName(entries []files.Entry, name string) (files.Entry, bool) {
	for _, entry := range entries {
		if entry.Name == name {
			return entry, true
		}
	}

	return files.Entry{}, false
}

// assertFileEntry asserts one file listing entry: the name, the image/png
// mime the .png extension implies, isDir false, a non-null created_at and
// the empty url the local disk degrades to.
func assertFileEntry(t *testing.T, entry files.Entry, name string) {
	t.Helper()

	if entry.Name != name {
		t.Errorf("the entry name = %q, want %q", entry.Name, name)
	}
	if entry.IsDir {
		t.Errorf("the entry %q is a directory, want a file", name)
	}
	if entry.Mime != "image/png" {
		t.Errorf("the entry %q mime = %q, want image/png", name, entry.Mime)
	}
	if entry.CreatedAt == nil {
		t.Errorf("the entry %q created_at is null, want the file's mtime", name)
	} else if _, err := time.Parse(time.RFC3339, *entry.CreatedAt); err != nil {
		t.Errorf("the entry %q created_at %q is not RFC3339: %v", name, *entry.CreatedAt, err)
	}
	if entry.URL != "" {
		t.Errorf("the entry %q url = %q, want the empty string the local disk degrades to", name, entry.URL)
	}
}

// assertDirectoryEntry asserts one directory listing entry: the name, the
// "directory" mime, isDir true and the null created_at the Go disk answers
// for a non-regular file (deviations.md 12).
func assertDirectoryEntry(t *testing.T, entry files.Entry, name string) {
	t.Helper()

	if entry.Name != name {
		t.Errorf("the entry name = %q, want %q", entry.Name, name)
	}
	if !entry.IsDir {
		t.Errorf("the entry %q is a file, want a directory", name)
	}
	if entry.Mime != "directory" {
		t.Errorf("the entry %q mime = %q, want directory", name, entry.Mime)
	}
	if entry.CreatedAt != nil {
		t.Errorf("the entry %q created_at = %v, want null the Go disk answers for directories", name, *entry.CreatedAt)
	}
}

// --- GET /api/admin/file/list ------------------------------------------------

// TestFileListMainDirectory ports FilesApiListTest::
// testDirectoryListMainDirectory: listing the main directory answers the
// two stored files under the manual pagination envelope.
func TestFileListMainDirectory(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "test.png", testFileContent)
	diskPut(t, client, a, "test.txt", testFileContent)

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostA, token, nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "file list fetched successfully")

	envelope := response.JSON[fileListEnvelope]()
	if envelope.Data.Total != 2 {
		t.Errorf("data.total = %d, want 2", envelope.Data.Total)
	}
	if envelope.Data.CurrentPage != 1 || envelope.Data.PerPage != 50 || envelope.Data.LastPage != 1 {
		t.Errorf("the envelope state = %+v, want current_page 1, per_page 50, last_page 1", envelope.Data)
	}

	first, ok := entryByName(envelope.Data.Data, "test.png")
	if !ok {
		t.Fatalf("the listing does not carry test.png: %+v", envelope.Data.Data)
	}
	assertFileEntry(t, first, "test.png")

	second, ok := entryByName(envelope.Data.Data, "test.txt")
	if !ok {
		t.Fatalf("the listing does not carry test.txt: %+v", envelope.Data.Data)
	}
	if second.IsDir {
		t.Errorf("test.txt is a directory, want a file")
	}
}

// TestFileListGivenDirectory ports FilesApiListTest::
// testDirectoryListGivenDirectory: listing a given directory answers the
// files stored under it.
func TestFileListGivenDirectory(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskMakeDirectory(t, client, a, "test")
	diskPut(t, client, a, "test/one.png", testFileContent)
	diskPut(t, client, a, "test/two.png", testFileContent)

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/test"}),
		tenancytest.HostA, token, nil))
	response.AssertOK()

	envelope := response.JSON[fileListEnvelope]()
	if envelope.Data.Total != 2 {
		t.Errorf("data.total = %d, want 2", envelope.Data.Total)
	}
	for _, name := range []string{"one.png", "two.png"} {
		entry, ok := entryByName(envelope.Data.Data, name)
		if !ok {
			t.Errorf("the listing does not carry %s: %+v", name, envelope.Data.Data)
			continue
		}
		assertFileEntry(t, entry, name)
	}
}

// TestFileListRecursiveListInDirectory ports FilesApiListTest::
// testRecursiveListInDirectory: listing the main directory answers the
// directory and the file stored in it, directories first.
func TestFileListRecursiveListInDirectory(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskMakeDirectory(t, client, a, "directory")
	diskPut(t, client, a, "test.png", testFileContent)

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostA, token, nil))
	response.AssertOK()

	envelope := response.JSON[fileListEnvelope]()
	if envelope.Data.Total != 2 {
		t.Errorf("data.total = %d, want 2", envelope.Data.Total)
	}
	if len(envelope.Data.Data) != 2 {
		t.Fatalf("the listing holds %d entries, want 2", len(envelope.Data.Data))
	}

	// The service sorts directories first (PHP's sortByDesc('isDir')).
	assertDirectoryEntry(t, envelope.Data.Data[0], "directory")
	file, ok := entryByName(envelope.Data.Data, "test.png")
	if !ok {
		t.Fatalf("the listing does not carry test.png: %+v", envelope.Data.Data)
	}
	assertFileEntry(t, file, "test.png")
}

// TestFileListInvalidDirectory ports FilesApiListTest::
// testListInvalidDirectory: a directory that climbs above the disk root
// answers the service's 405 (DirectoryOutsideOfRoot), the status the PHP
// test asserts.
func TestFileListInvalidDirectory(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "../../"}),
		tenancytest.HostA, token, nil))
	response.AssertStatus(http.StatusMethodNotAllowed)
	response.AssertJSONPath("message", `Directory "../../" is outside of allowed root`)
}

// TestFileListInvalidPerPage ports FilesApiListTest::
// testListInvalidPerPage: a perPage of -1 fails the min:0 rule. The PHP test
// asserts the 302 the FormRequest's redirect-back answers for a non-JSON
// request; the Go API group always answers JSON, so the port answers the 422
// the PHP exception handler renders for a JSON request.
func TestFileListInvalidPerPage(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/", "perPage": "-1"}),
		tenancytest.HostA, token, nil))
	response.AssertUnprocessable()
	response.AssertJSONPathWhere("errors.perPage", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestFileListInvalidPage ports FilesApiListTest::testListInvalidPage: a
// page of -1 fails the min:1 rule (422, see TestFileListInvalidPerPage).
func TestFileListInvalidPage(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/", "page": "-1"}),
		tenancytest.HostA, token, nil))
	response.AssertUnprocessable()
	response.AssertJSONPathWhere("errors.page", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestFileListWithAccessToDirectories ports FilesApiListTest::
// testFileListWithAccessToDirectories: a file_list_self user whose
// access_to_directories holds course/1 sees the course directory, the course
// subdirectory it may access and the files under it, and not the sibling
// course subdirectory.
func TestFileListWithAccessToDirectories(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenant := setupTenant(t, client, a, "Alice", "alice@a.test")
	token := newSelfUser(t, client, tenant, "Self", "self@a.test", []string{"course/1"})

	diskMakeDirectory(t, client, a, "course/1/topic")
	diskMakeDirectory(t, client, a, "course/2/topic")
	diskPut(t, client, a, "course/1/test1.png", testFileContent)
	diskPut(t, client, a, "course/2/test2.png", testFileContent)

	// The main directory: the course directory is visible because its
	// subdirectory course/1 is in the access list.
	main := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostA, token, nil))
	main.AssertOK()
	mainEnvelope := main.JSON[fileListEnvelope]()
	course, ok := entryByName(mainEnvelope.Data.Data, "course")
	if !ok {
		t.Fatalf("the main listing does not carry course: %+v", mainEnvelope.Data.Data)
	}
	assertDirectoryEntry(t, course, "course")

	// The course directory: the accessible subdirectory 1 is visible, the
	// sibling 2 is not.
	courseResponse := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "course"}),
		tenancytest.HostA, token, nil))
	courseResponse.AssertOK()
	courseEnvelope := courseResponse.JSON[fileListEnvelope]()
	if _, ok := entryByName(courseEnvelope.Data.Data, "1"); !ok {
		t.Errorf("the course listing does not carry 1: %+v", courseEnvelope.Data.Data)
	}
	if _, ok := entryByName(courseEnvelope.Data.Data, "2"); ok {
		t.Errorf("the course listing carries 2, want it filtered out: %+v", courseEnvelope.Data.Data)
	}

	// The accessible subdirectory: its file and its topic subdirectory are
	// visible.
	oneResponse := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "course/1"}),
		tenancytest.HostA, token, nil))
	oneResponse.AssertOK()
	oneEnvelope := oneResponse.JSON[fileListEnvelope]()
	test1, ok := entryByName(oneEnvelope.Data.Data, "test1.png")
	if !ok {
		t.Fatalf("the course/1 listing does not carry test1.png: %+v", oneEnvelope.Data.Data)
	}
	assertFileEntry(t, test1, "test1.png")
	if _, ok := entryByName(oneEnvelope.Data.Data, "topic"); !ok {
		t.Errorf("the course/1 listing does not carry topic: %+v", oneEnvelope.Data.Data)
	}
}

// --- GET /api/admin/file/find ------------------------------------------------

// TestFileFindByNameEquals ports FilesApiFindByNameTest::
// testFindFilesByNameEquals: finding by a name the basenames contain answers
// every matching file below the directory, across subdirectories.
func TestFileFindByNameEquals(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "test-name-equals.png", testFileContent)
	diskPut(t, client, a, "directory2/test-name-equals.png", testFileContent)

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/find?"+fileQuery(map[string]string{"directory": "/", "name": "test"}),
		tenancytest.HostA, token, nil))
	response.AssertOK()
	response.AssertJSONPath("message", "file list fetched successfully")

	envelope := response.JSON[fileListEnvelope]()
	if envelope.Data.Total != 2 {
		t.Errorf("data.total = %d, want 2", envelope.Data.Total)
	}
	matches := 0
	for _, entry := range envelope.Data.Data {
		if entry.Name == "test-name-equals.png" {
			matches++
			assertFileEntry(t, entry, entry.Name)
		}
	}
	if matches != 2 {
		t.Errorf("the find answers %d matching files, want 2", matches)
	}
}

// TestFileFindByNameContains ports FilesApiFindByNameTest::
// testFindFilesByNameContains: the name filter is a contains match, so a
// partial name answers the files whose basenames hold it.
func TestFileFindByNameContains(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "c/directoryC1/test-name-contains.png", testFileContent)
	diskPut(t, client, a, "c/directoryC2/directory/test-name-contains.png", testFileContent)

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/find?"+fileQuery(map[string]string{"directory": "/c", "name": "tes"}),
		tenancytest.HostA, token, nil))
	response.AssertOK()

	envelope := response.JSON[fileListEnvelope]()
	if envelope.Data.Total != 2 {
		t.Errorf("data.total = %d, want 2", envelope.Data.Total)
	}
	matches := 0
	for _, entry := range envelope.Data.Data {
		if entry.Name == "test-name-contains.png" {
			matches++
		}
	}
	if matches != 2 {
		t.Errorf("the find answers %d matching files, want 2", matches)
	}
}

// TestFileFindInvalidDirectory ports FilesApiFindByNameTest::
// testListInvalidDirectory: an out-of-bounds directory answers the 405.
func TestFileFindInvalidDirectory(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/find?"+fileQuery(map[string]string{"directory": "../../", "name": "name"}),
		tenancytest.HostA, token, nil))
	response.AssertStatus(http.StatusMethodNotAllowed)
}

// TestFileFindInvalidPerPage ports FilesApiFindByNameTest::
// testListInvalidPerPage: a perPage of -1 answers the 422 (see
// TestFileListInvalidPerPage).
func TestFileFindInvalidPerPage(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/find?"+fileQuery(map[string]string{"directory": "/", "name": "name", "perPage": "-1"}),
		tenancytest.HostA, token, nil))
	response.AssertUnprocessable()
}

// TestFileFindInvalidPage ports FilesApiFindByNameTest::
// testListInvalidPage: a page of -1 answers the 422.
func TestFileFindInvalidPage(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/find?"+fileQuery(map[string]string{"directory": "/", "name": "name", "page": "-1"}),
		tenancytest.HostA, token, nil))
	response.AssertUnprocessable()
}

// TestFileFindByNameWithAccessToDirectories ports FilesApiFindByNameTest::
// testFindByNameWithAccessToDirectories: a file_list_self user finds only
// the matching file under the directory it may access.
func TestFileFindByNameWithAccessToDirectories(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenant := setupTenant(t, client, a, "Alice", "alice@a.test")
	token := newSelfUser(t, client, tenant, "Self", "self@a.test", []string{"course/1"})

	diskPut(t, client, a, "course/1/test.png", testFileContent)
	diskPut(t, client, a, "course/2/test.png", testFileContent)

	response := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/find?"+fileQuery(map[string]string{"directory": "/", "name": "test.png"}),
		tenancytest.HostA, token, nil))
	response.AssertOK()

	envelope := response.JSON[fileListEnvelope]()
	// The PHP test asserts the answer carries the course/1 file's url and
	// not the course/2 file's; the Go local disk degrades every url to the
	// empty string, so the single entry proves the course/2 file was
	// filtered out (two entries would mean it was not).
	if envelope.Data.Total != 1 {
		t.Errorf("data.total = %d, want 1 (the course/2 file filtered out): %+v", envelope.Data.Total, envelope.Data.Data)
	}
	if len(envelope.Data.Data) == 1 {
		assertFileEntry(t, envelope.Data.Data[0], "test.png")
	}
}

// --- guest, permission and isolation ----------------------------------------

// TestFileEndpointsGuestUnauthorized: a request without a token answers the
// 401 passport.Auth answers for the auth:api guard.
func TestFileEndpointsGuestUnauthorized(t *testing.T) {
	client := newFilesClient(t)
	tenancytest.TwoTenants(t, client)

	list := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostA, "", nil))
	list.AssertUnauthorized()

	find := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/find?"+fileQuery(map[string]string{"directory": "/", "name": "x"}),
		tenancytest.HostA, "", nil))
	find.AssertUnauthorized()
}

// TestFileEndpointsWithoutPermissionForbidden: a user holding neither
// file_list nor file_list_self answers the 403 the permissions.RequireAny
// middleware answers for the FormRequests' authorize().
func TestFileEndpointsWithoutPermissionForbidden(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenant := setupTenant(t, client, a, "Alice", "alice@a.test")
	token := newToken(t, client, tenant, "Bob", "bob@a.test")

	list := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostA, token, nil))
	list.AssertForbidden()
	list.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	find := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/find?"+fileQuery(map[string]string{"directory": "/", "name": "x"}),
		tenancytest.HostA, token, nil))
	find.AssertForbidden()
}

// TestFileEndpointsAreInvisibleAcrossTenants is the isolation test every new
// endpoint gets: a file stored on tenant a is invisible on tenant b — the
// list on b does not carry it. The two tenants run on separate databases and
// separate local disks the tenancytest helper provisions.
func TestFileEndpointsAreInvisibleAcrossTenants(t *testing.T) {
	client := newFilesClient(t)
	a, b := tenancytest.TwoTenants(t, client)
	_, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test")

	diskPut(t, client, a, "secret.png", testFileContent)

	listA := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listAEnvelope := listA.JSON[fileListEnvelope]()
	if _, ok := entryByName(listAEnvelope.Data.Data, "secret.png"); !ok {
		t.Errorf("tenant a's listing does not carry secret.png: %+v", listAEnvelope.Data.Data)
	}

	listB := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listBEnvelope := listB.JSON[fileListEnvelope]()
	if _, ok := entryByName(listBEnvelope.Data.Data, "secret.png"); ok {
		t.Errorf("tenant b's listing carries secret.png, want it invisible: %+v", listBEnvelope.Data.Data)
	}

	// The find endpoint is invisible across tenants too.
	findB := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/find?"+fileQuery(map[string]string{"directory": "/", "name": "secret"}),
		tenancytest.HostB, tokenB, nil))
	findB.AssertOK()
	if findB.JSON[fileListEnvelope]().Data.Total != 0 {
		t.Errorf("tenant b's find carries %d entries, want 0", findB.JSON[fileListEnvelope]().Data.Total)
	}

	// Tenant a's file is untouched by tenant b's requests.
	kept := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostA, tokenA, nil))
	kept.AssertOK()
	if _, ok := entryByName(kept.JSON[fileListEnvelope]().Data.Data, "secret.png"); !ok {
		t.Errorf("tenant a lost secret.png after tenant b's requests")
	}
}

// --- POST /api/admin/file/upload, POST /api/admin/file/move, DELETE /api/admin/file/delete ---
//
// The write endpoints port the four write test classes: FilesApiUploadTest
// (9 methods), FilesApiMoveTest (6), FilesApiDeleteTest (5) and
// FilesApiDeleteS3Test (3), plus the guest 401, the no-permission 403 and the
// two-tenant isolation test for the write endpoints.

// The upload tests store real magic-byte content. The Go rule.Mimes detects
// the format from the bytes (mimetype.DetectFile), not from the filename, so
// each extension's content carries that format's magic bytes. The zipEntries
// and oleClsid helpers build the OOXML formats (docx/xlsx/pptx are ZIPs with
// a word/, xl/ or ppt/ directory entry the msoxml matcher looks for) and the
// OLE formats (doc/ppt carry the Word/PowerPoint root-storage CLSID). See
// port/packages/files/deviations.md.

// zipEntries builds a real ZIP holding the given entry names. A name ending
// in "/" becomes a directory entry, the way the msoxml matcher looks for the
// word/, xl/ or ppt/ directory of an OOXML file.
func zipEntries(entries ...string) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range entries {
		fw, err := w.Create(name)
		if err != nil {
			panic(err)
		}
		if !strings.HasSuffix(name, "/") {
			_, _ = fw.Write([]byte("<x/>"))
		}
	}
	if err := w.Close(); err != nil {
		panic(err)
	}

	return buf.Bytes()
}

// oleClsid builds a minimal OLE compound file (version 3, 512-byte sectors)
// whose root-storage CLSID sits at the offset the cdfOrClsid matcher reads
// (sectorLength*(1+firstSecID)+80 with firstSecID=0, i.e. 592).
func oleClsid(clsid []byte) []byte {
	buf := make([]byte, 1024)
	copy(buf, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	buf[24] = 0x3E
	buf[26] = 0x03
	buf[28] = 0xFE
	buf[29] = 0xFF
	buf[30] = 0x09
	buf[32] = 0x06
	copy(buf[592:], clsid)

	return buf
}

func repeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}

	return out
}

func concat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}

	return out
}

var (
	wordClsid = []byte{0x06, 0x09, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00, 0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}
	pptClsid  = []byte{0x10, 0x8d, 0x81, 0x64, 0x9b, 0x4f, 0xcf, 0x11, 0x86, 0xea, 0x00, 0xaa, 0x00, 0xb9, 0x29, 0xe8}
)

// uploadContent answers the magic-byte content for one of the allowed
// extensions. Every entry detects as the named extension except wmv, whose
// ASF content detects as .asf (the x-ms-wmv alias is MIME-only, not an
// extension), so a wmv upload answers the 422 the mimes rule answers — see
// port/packages/files/deviations.md.
func uploadContent(ext string) []byte {
	switch ext {
	case "pdf":
		return []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")
	case "png":
		return concat(
			[]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A},
			[]byte{0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52},
			[]byte{0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01},
			[]byte{0x08, 0x02, 0x00, 0x00, 0x00},
			[]byte{0x90, 0x77, 0x53, 0xDE},
			[]byte{0x00, 0x00, 0x00, 0x0A, 0x49, 0x45, 0x4E, 0x44},
			[]byte{0xAE, 0x40, 0x82, 0x60},
		)
	case "jpg", "jpeg":
		return concat(
			[]byte{0xFF, 0xD8, 0xFF, 0xE0},
			[]byte{0x00, 0x10, 0x4A, 0x46, 0x49, 0x46, 0x00},
			[]byte{0x01, 0x01, 0x00},
			[]byte{0x00, 0x01, 0x00, 0x01, 0x00, 0x00},
			[]byte{0xFF, 0xDB, 0x00, 0x43, 0x00},
			repeat(0x08, 64),
			[]byte{0xFF, 0xD9},
		)
	case "gif":
		return concat(
			[]byte("GIF89a"),
			[]byte{0x01, 0x00, 0x01, 0x00},
			[]byte{0x00, 0x00, 0x00},
			[]byte{0x3B},
		)
	case "webp":
		return concat(
			[]byte("RIFF"),
			[]byte{0x1A, 0x00, 0x00, 0x00},
			[]byte("WEBP"),
			[]byte("VP8 "),
			[]byte{0x0E, 0x00, 0x00, 0x00},
			repeat(0, 14),
		)
	case "svg":
		return []byte(`<?xml version="1.0" encoding="UTF-8"?><svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"></svg>`)
	case "zip":
		return zipEntries("hello.txt")
	case "mp3":
		return concat(
			[]byte("ID3"),
			[]byte{0x03, 0x00, 0x00},
			[]byte{0x00, 0x00, 0x00, 0x0A},
			repeat(0, 10),
			[]byte{0xFF, 0xFB, 0x90, 0x00},
		)
	case "mp4":
		return concat(
			[]byte{0x00, 0x00, 0x00, 0x18},
			[]byte("ftyp"),
			[]byte("isom"),
			[]byte{0x00, 0x00, 0x02, 0x00},
			[]byte("isom"),
			[]byte("iso2"),
			[]byte("mp41"),
		)
	case "mov":
		return concat(
			[]byte{0x00, 0x00, 0x00, 0x18},
			[]byte("ftyp"),
			[]byte("qt  "),
			[]byte{0x00, 0x00, 0x00, 0x00},
		)
	case "avi":
		return concat(
			[]byte("RIFF"),
			[]byte{0x24, 0x00, 0x00, 0x00},
			[]byte("AVI LIST"),
			repeat(0, 20),
		)
	case "docx":
		return zipEntries("word/", "word/document.xml")
	case "xlsx":
		return zipEntries("xl/", "xl/workbook.xml")
	case "pptx":
		return zipEntries("ppt/", "ppt/presentation.xml")
	case "doc":
		return oleClsid(wordClsid)
	case "ppt":
		return oleClsid(pptClsid)
	case "wmv":
		return concat(
			[]byte{0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0, 0xAA, 0, 0x62, 0xCE, 0x6C},
			repeat(0, 16),
		)
	}

	return nil
}

// uploadFile is one file part of a multipart upload: the client filename and
// its content.
type uploadFile struct {
	name    string
	content []byte
}

// uploadFiles posts the multipart file upload to the upload endpoint on host,
// carrying token as a bearer token. Each file becomes a file[] part and the
// target a target field; an empty target omits the field (the missing-target
// test) and an empty files slice omits the file parts (the missing-file
// test). The Go counterpart of the PHP test's post with
// ['file' => [...], 'target' => ...].
func uploadFiles(t *testing.T, client *laraveltest.Client, token, host, target string, files []uploadFile) *webtest.Response {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, file := range files {
		part, err := writer.CreateFormFile("file[]", file.name)
		if err != nil {
			t.Fatalf("creating the multipart file part: %v", err)
		}
		if _, err := part.Write(file.content); err != nil {
			t.Fatalf("writing the multipart file part: %v", err)
		}
	}
	if target != "" {
		if err := writer.WriteField("target", target); err != nil {
			t.Fatalf("writing the target field: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("closing the multipart writer: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/admin/file/upload", &body)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return client.Do(request)
}

// diskFileExists reports whether path is on tenant's disk.
func diskFileExists(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, path string) bool {
	t.Helper()

	var exists bool
	withTenantDisk(t, client, tenant, func(ctx context.Context, disk *storage.Disk) {
		var err error
		exists, err = disk.Exists(ctx, path)
		if err != nil {
			t.Fatalf("checking the file on the tenant disk: %v", err)
		}
	})

	return exists
}

// messageBody decodes the compat envelope's success and message fields.
type messageBody struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// validationErrorBody decodes the 422 validation envelope: the message and
// the per-field error messages.
type validationErrorBody struct {
	Message string              `json:"message"`
	Errors  map[string][]string `json:"errors"`
}

// TestFileUploadSingleFile ports FilesApiUploadTest::testSingleFileUpload: a
// single JPEG upload to the root answers 200 and the file is stored under its
// slugified name.
func TestFileUploadSingleFile(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := uploadFiles(t, client, token, tenancytest.HostA, "/", []uploadFile{
		{name: "file.jpg", content: uploadContent("jpg")},
	})
	response.AssertOK()

	if !diskFileExists(t, client, a, "file.jpg") {
		t.Errorf("file.jpg is not on the tenant disk after the upload")
	}
}

// TestFileUploadOverSizeLimit ports FilesApiUploadTest::
// testFileOverTheSizeLimitIsRejected: a file over files.max_size_kb answers
// the 422 with the validation error on the file field and is not stored. The
// Go config carries the limit in megabytes (FILES_MAX_SIZE_MB), so the test
// sets a 1 MB limit and uploads a file over it.
func TestFileUploadOverSizeLimit(t *testing.T) {
	t.Setenv(files.MaxSizeMBEnv, "1")

	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	big := concat(uploadContent("pdf"), repeat(0, 1500*1024))
	response := uploadFiles(t, client, token, tenancytest.HostA, "/", []uploadFile{
		{name: "big.pdf", content: big},
	})
	response.AssertUnprocessable()

	body := response.JSON[validationErrorBody]()
	found := false
	for key := range body.Errors {
		if strings.HasPrefix(key, "file") {
			found = true
		}
	}
	if !found {
		t.Errorf("the 422 validation errors do not carry a file field: %+v", body.Errors)
	}

	if diskFileExists(t, client, a, "big.pdf") {
		t.Errorf("big.pdf is on the tenant disk, want it rejected over the size limit")
	}
}

// TestFileUploadInvalidContentType ports FilesApiUploadTest::
// testSingleFileUploadInvalidContentType: a multipart body sent with an
// application/json Content-Type never binds the file uploads. The PHP test
// asserts the 302 redirect-back (Laravel parses the empty input and the
// validation fails); the Go framework parses the body as JSON — the
// Content-Type says so — the multipart body is not valid JSON, and the
// framework answers the 400 it answers for an unparseable JSON body
// (deviations.md).
func TestFileUploadInvalidContentType(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file[]", "file.jpg")
	if err != nil {
		t.Fatalf("creating the multipart file part: %v", err)
	}
	if _, err := part.Write(uploadContent("jpg")); err != nil {
		t.Fatalf("writing the multipart file part: %v", err)
	}
	if err := writer.WriteField("target", "/"); err != nil {
		t.Fatalf("writing the target field: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("closing the multipart writer: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/admin/file/upload", &body)
	request.Host = tenancytest.HostA
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)

	response := client.Do(request)
	response.AssertBadRequest()

	if diskFileExists(t, client, a, "file.jpg") {
		t.Errorf("file.jpg is on the tenant disk, want it not stored")
	}
}

// TestFileUploadMissingTarget ports FilesApiUploadTest::
// testSingleFileUploadMissingTarget: a multipart upload with a file but no
// target answers the 422 the FormRequest answers (the PHP 302 redirect-back
// has no counterpart on the sessionless API — deviations.md 25).
func TestFileUploadMissingTarget(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := uploadFiles(t, client, token, tenancytest.HostA, "", []uploadFile{
		{name: "file.jpg", content: uploadContent("jpg")},
	})
	response.AssertUnprocessable()
}

// TestFileUploadMissingFile ports FilesApiUploadTest::
// testSingleFileUploadMissingFile: a multipart upload with a target but no
// file answers the 422 the FormRequest answers.
func TestFileUploadMissingFile(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := uploadFiles(t, client, token, tenancytest.HostA, "/", []uploadFile{})
	response.AssertUnprocessable()
}

// TestFileUploadDuplicate ports FilesApiUploadTest::
// testSingleDuplicateFileUpload: uploading the same file twice. The PHP
// controller calls sendError(409) without return, so the 409 is discarded and
// the second upload falls through to putAll and the 200; the Go port answers
// the 409 the sendError builds (deviations.md).
func TestFileUploadDuplicate(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	first := uploadFiles(t, client, token, tenancytest.HostA, "/", []uploadFile{
		{name: "duplicate.jpg", content: uploadContent("jpg")},
	})
	first.AssertOK()
	if !diskFileExists(t, client, a, "duplicate.jpg") {
		t.Fatalf("duplicate.jpg is not on the tenant disk after the first upload")
	}

	second := uploadFiles(t, client, token, tenancytest.HostA, "/", []uploadFile{
		{name: "duplicate.jpg", content: uploadContent("jpg")},
	})
	second.AssertConflict()

	body := second.JSON[messageBody]()
	if want := "Following files already exist: duplicate.jpg"; body.Message != want {
		t.Errorf("the 409 message = %q, want %q", body.Message, want)
	}
}

// TestFileUploadDirectoryTraversal ports FilesApiUploadTest::
// testSingleFileDirectoryTraversalUpload: a target of "../../" climbs above
// the disk root. The Go disk rejects the path, which answers the 500 the PHP
// test asserts.
func TestFileUploadDirectoryTraversal(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := uploadFiles(t, client, token, tenancytest.HostA, "../../", []uploadFile{
		{name: "file.jpg", content: uploadContent("jpg")},
	})
	response.AssertInternalServerError()

	if diskFileExists(t, client, a, "file.jpg") {
		t.Errorf("file.jpg is on the tenant disk, want it not stored")
	}
}

// TestFileUploadAllowedExtensions ports FilesApiUploadTest::
// testAllowedFileExtensions: every allowed extension from files.mimes
// answers 200. The wmv entry is the exception: its ASF content detects as
// .asf, which is not in the mimes list, so it answers the 422 (deviations.md).
func TestFileUploadAllowedExtensions(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	for _, ext := range strings.Split(defaultMimesForTest, ",") {
		t.Run(ext, func(t *testing.T) {
			response := uploadFiles(t, client, token, tenancytest.HostA, "/", []uploadFile{
				{name: "file." + ext, content: uploadContent(ext)},
			})

			if ext == "wmv" {
				// The ASF content detects as .asf, not .wmv, so the mimes
				// rule rejects it (deviations.md).
				response.AssertUnprocessable()
				return
			}

			response.AssertOK()
		})
	}
}

// TestFileUploadExcludedExtensions ports FilesApiUploadTest::
// testExcludedFileExtensions: the excluded extensions answer the validation
// failure. The PHP test asserts the 302 redirect-back; the sessionless Go API
// answers the 422 (deviations.md 25).
func TestFileUploadExcludedExtensions(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	excluded := []struct {
		ext     string
		content []byte
	}{
		{"html", []byte("<!DOCTYPE html>\n<html><body>hi</body></html>\n")},
		{"php", []byte("<?php\necho 'hi';\n")},
		{"css", []byte("body { color: red; }\n")},
		{"java", []byte("public class Foo {\n}\n")},
		{"h5p", []byte("h5p package content\n")},
		{"m3u8", []byte("#EXTM3U\n#EXTINF:100,test\nsegment.ts\n")},
		{"heic", concat(
			[]byte{0x00, 0x00, 0x00, 0x18},
			[]byte("ftyp"),
			[]byte("heic"),
			[]byte{0x00, 0x00, 0x00, 0x00},
			[]byte("mif1"),
			[]byte("heic"),
		)},
	}

	for _, entry := range excluded {
		t.Run(entry.ext, func(t *testing.T) {
			response := uploadFiles(t, client, token, tenancytest.HostA, "/", []uploadFile{
				{name: "file." + entry.ext, content: entry.content},
			})
			response.AssertUnprocessable()
		})
	}
}

// --- POST /api/admin/file/move -------------------------------------------------

// moveRequest posts the move endpoint with the source and destination URLs.
func moveRequest(client *laraveltest.Client, token, host string, body map[string]string) *webtest.Response {
	return client.Do(apiRequest(http.MethodPost, "/api/admin/file/move", host, token, body))
}

// TestFileMoveExistingFileInRoot ports FilesApiMoveTest::
// testMoveExistingFileInRoot: moving a file within the root answers 200.
func TestFileMoveExistingFileInRoot(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "test.png", testFileContent)

	response := moveRequest(client, token, tenancytest.HostA, map[string]string{
		"source_url":      "test.png",
		"destination_url": "/storage/test2.png",
	})
	response.AssertOK()
}

// TestFileMoveExistingFileFromRoot ports FilesApiMoveTest::
// testMoveExistingFileFromRoot: moving a file from the root into a
// subdirectory answers 200.
func TestFileMoveExistingFileFromRoot(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "test.png", testFileContent)

	response := moveRequest(client, token, tenancytest.HostA, map[string]string{
		"source_url":      "test.png",
		"destination_url": "/storage/subdirectory/test2.png",
	})
	response.AssertOK()
}

// TestFileMoveExistingFileToRoot ports FilesApiMoveTest::
// testMoveExistingFileToRoot: moving a file from a subdirectory to the root
// answers 200.
func TestFileMoveExistingFileToRoot(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "subdirectory/test.png", testFileContent)

	response := moveRequest(client, token, tenancytest.HostA, map[string]string{
		"source_url":      "subdirectory/test.png",
		"destination_url": "/test2.png",
	})
	response.AssertOK()
}

// TestFileMoveMissingFile ports FilesApiMoveTest::testMoveMissingFile: moving
// a file that does not exist answers the 422 the MoveException renders.
func TestFileMoveMissingFile(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := moveRequest(client, token, tenancytest.HostA, map[string]string{
		"source_url":      "/test1.png",
		"destination_url": "/test2.png",
	})
	response.AssertUnprocessable()
}

// TestFileMoveFileWithMissingSource ports FilesApiMoveTest::
// testMoveFileWithMissingSource: a move with only a destination answers the
// 422 (source_url required).
func TestFileMoveFileWithMissingSource(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := moveRequest(client, token, tenancytest.HostA, map[string]string{
		"destination_url": "/test2.jpg",
	})
	response.AssertUnprocessable()
}

// TestFileMoveFileWithMissingDestination ports FilesApiMoveTest::
// testMoveFileWithMissingDestination: a move with only a source answers the
// 422 (destination_url required).
func TestFileMoveFileWithMissingDestination(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "test.png", testFileContent)

	response := moveRequest(client, token, tenancytest.HostA, map[string]string{
		"source_url": "/storage/test.png",
	})
	response.AssertUnprocessable()
}

// --- DELETE /api/admin/file/delete ---------------------------------------------

// deleteRequest sends the delete endpoint with the url query parameter.
func deleteRequest(client *laraveltest.Client, token, host, url string) *webtest.Response {
	return client.Do(apiRequest(http.MethodDelete,
		"/api/admin/file/delete?"+fileQuery(map[string]string{"url": url}),
		host, token, nil))
}

// TestFileDeleteFromMainDirectory ports FilesApiDeleteTest::
// testDeleteFileFromMainDirectory: deleting a file at the root answers 200.
func TestFileDeleteFromMainDirectory(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "test.png", testFileContent)

	response := deleteRequest(client, token, tenancytest.HostA, "test.png")
	response.AssertOK()

	if diskFileExists(t, client, a, "test.png") {
		t.Errorf("test.png is still on the tenant disk after the delete")
	}
}

// TestFileDeleteFromSubdirectory ports FilesApiDeleteTest::
// testDeleteFileFromSubdirectory: deleting a file from a subdirectory
// answers 200.
func TestFileDeleteFromSubdirectory(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "directory/test.png", testFileContent)

	response := deleteRequest(client, token, tenancytest.HostA, "directory/test.png")
	response.AssertOK()
}

// TestFileDeleteDirectoryWithFiles ports FilesApiDeleteTest::
// testDeleteDirectoryWithFiles: deleting a directory answers 200.
func TestFileDeleteDirectoryWithFiles(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	diskPut(t, client, a, "directory/test.png", testFileContent)

	response := deleteRequest(client, token, tenancytest.HostA, "directory")
	response.AssertOK()
}

// TestFileDeleteNonExistentFile ports FilesApiDeleteTest::
// testDeleteNonExistentFile: deleting a path that holds nothing answers the
// 400 the CannotDeleteFile renders.
func TestFileDeleteNonExistentFile(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := deleteRequest(client, token, tenancytest.HostA, "/storage/missing.txt")
	response.AssertBadRequest()
}

// TestFileDeleteOutOfBounds ports FilesApiDeleteTest::testDeleteOutOfBounds: a
// url that climbs above the disk root answers the 405 the
// DirectoryOutsideOfRoot renders.
func TestFileDeleteOutOfBounds(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	response := deleteRequest(client, token, tenancytest.HostA, "../oauth-private.key")
	response.AssertMethodNotAllowed()
}

// --- DELETE /api/admin/file/delete on the S3 disk ------------------------------

// filesS3Store is an httptest server that speaks the minimal S3 REST the
// files delete path needs: PUT stores an object, HEAD reports its existence,
// DELETE removes it and a GET with list-type=2 lists the keys under a prefix
// (the ListObjectsV2 the S3 disk's directoryExists and deleteDirectory use).
// It is the Go counterpart of the PHP test's FakeS3.
type filesS3Store struct {
	server  *httptest.Server
	mu      sync.Mutex
	objects map[string][]byte
}

func newFilesS3Store(t *testing.T) *filesS3Store {
	t.Helper()

	s := &filesS3Store{objects: map[string][]byte{}}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.server.Close)

	return s
}

func (s *filesS3Store) handle(w http.ResponseWriter, r *http.Request) {
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")

	s.mu.Lock()
	defer s.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2":
		s.writeList(w, bucket, r.URL.Query())
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		s.objects[bucket+"/"+key] = body
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodHead:
		if _, ok := s.objects[bucket+"/"+key]; ok {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	case r.Method == http.MethodDelete:
		delete(s.objects, bucket+"/"+key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *filesS3Store) writeList(w http.ResponseWriter, bucket string, query url.Values) {
	listPrefix := query.Get("prefix")
	maxKeys, _ := strconv.Atoi(query.Get("max-keys"))
	if maxKeys <= 0 {
		maxKeys = 1000
	}

	var keys []string
	for full := range s.objects {
		b, k, _ := strings.Cut(full, "/")
		if b == bucket && strings.HasPrefix(k, listPrefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	if len(keys) > maxKeys {
		keys = keys[:maxKeys]
	}

	var buf strings.Builder
	buf.WriteString("<ListBucketResult>")
	for _, k := range keys {
		buf.WriteString("<Contents><Key>" + k + "</Key></Contents>")
	}
	buf.WriteString("</ListBucketResult>")

	w.Header().Set("Content-Type", "application/xml")
	_, _ = io.WriteString(w, buf.String())
}

func (s *filesS3Store) has(bucket, key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, ok := s.objects[bucket+"/"+key]

	return ok
}

// filesS3Env points the platform's S3 disk at the fake store with the
// platform keys; the tenancy package reads these to build the s3 disk, and
// tenancy.Disk hands a tenant with a bucket an S3 disk for its own bucket.
func filesS3Env(endpoint string) map[string]string {
	return map[string]string{
		"AWS_BUCKET":                  "platform-bucket",
		"AWS_ENDPOINT":                endpoint,
		"AWS_USE_PATH_STYLE_ENDPOINT": "true",
		"AWS_DEFAULT_REGION":          "us-east-1",
		"AWS_ACCESS_KEY_ID":           "platform-key",
		"AWS_SECRET_ACCESS_KEY":       "platform-secret",
	}
}

// setupS3Tenant builds the S3-backed test client and prepares tenant a: the
// platform's S3 disk points at the fake store, the tenants are provisioned
// (tenant a carries the ulams-a bucket) and a user holding the file
// permissions is issued a token. It answers the client, the tenant, the token
// and the fake store.
func setupS3Tenant(t *testing.T) (*laraveltest.Client, tenancy.Tenant, string, *filesS3Store) {
	t.Helper()

	store := newFilesS3Store(t)

	env := filesS3Env(store.server.URL)
	env["APP_BASE_PATH"] = t.TempDir()

	client := tests.New(t, laraveltest.FakeDisk(), laraveltest.Env(env))
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, tenant := setupTenant(t, client, a, "Alice", "alice@a.test")

	return client, tenant, token, store
}

// TestFileDeleteS3DeletesAFile ports FilesApiDeleteS3Test::testDeleteAFile: a
// file on the S3 disk is deleted through the endpoint and is gone from the
// store.
func TestFileDeleteS3DeletesAFile(t *testing.T) {
	client, tenant, token, store := setupS3Tenant(t)

	diskPut(t, client, tenant, "directory/test.png", []byte("png"))

	response := deleteRequest(client, token, tenancytest.HostA, "directory/test.png")
	response.AssertOK()

	if store.has(tenant.Bucket, "directory/test.png") {
		t.Errorf("directory/test.png is still on the S3 store after the delete")
	}
}

// TestFileDeleteS3DeletesADirectoryWithItsFiles ports
// FilesApiDeleteS3Test::testDeleteADirectoryWithItsFiles: deleting a
// "directory" (a key prefix) removes every object under it and keeps the rest.
func TestFileDeleteS3DeletesADirectoryWithItsFiles(t *testing.T) {
	client, tenant, token, store := setupS3Tenant(t)

	diskPut(t, client, tenant, "directory/a.png", []byte("a"))
	diskPut(t, client, tenant, "directory/nested/b.png", []byte("b"))
	diskPut(t, client, tenant, "other/c.png", []byte("c"))

	response := deleteRequest(client, token, tenancytest.HostA, "directory")
	response.AssertOK()

	if store.has(tenant.Bucket, "directory/a.png") {
		t.Errorf("directory/a.png is still on the S3 store")
	}
	if store.has(tenant.Bucket, "directory/nested/b.png") {
		t.Errorf("directory/nested/b.png is still on the S3 store")
	}
	if !store.has(tenant.Bucket, "other/c.png") {
		t.Errorf("other/c.png is gone, want it kept")
	}
}

// TestFileDeleteS3NonExistentFile ports
// FilesApiDeleteS3Test::testDeleteNonExistentFile: deleting a path that holds
// nothing on the S3 disk answers the 400 the CannotDeleteFile renders.
func TestFileDeleteS3NonExistentFile(t *testing.T) {
	client, _, token, _ := setupS3Tenant(t)

	response := deleteRequest(client, token, tenancytest.HostA, "missing.txt")
	response.AssertBadRequest()
}

// --- guest, permission and isolation for the write endpoints ------------------

// TestFileWriteEndpointsGuestUnauthorized: a request without a token answers
// the 401 passport.Auth answers for the auth:api guard.
func TestFileWriteEndpointsGuestUnauthorized(t *testing.T) {
	client := newFilesClient(t)
	tenancytest.TwoTenants(t, client)

	upload := uploadFiles(t, client, "", tenancytest.HostA, "/", []uploadFile{
		{name: "file.jpg", content: uploadContent("jpg")},
	})
	upload.AssertUnauthorized()

	move := moveRequest(client, "", tenancytest.HostA, map[string]string{
		"source_url":      "test.png",
		"destination_url": "/test2.png",
	})
	move.AssertUnauthorized()

	del := deleteRequest(client, "", tenancytest.HostA, "test.png")
	del.AssertUnauthorized()
}

// TestFileWriteEndpointsWithoutPermissionForbidden: a user holding none of
// the write permissions answers the 403 the permissions.Require middleware
// answers for the FormRequests' authorize().
func TestFileWriteEndpointsWithoutPermissionForbidden(t *testing.T) {
	client := newFilesClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenant := setupTenant(t, client, a, "Alice", "alice@a.test")
	token := newToken(t, client, tenant, "Bob", "bob@a.test")

	upload := uploadFiles(t, client, token, tenancytest.HostA, "/", []uploadFile{
		{name: "file.jpg", content: uploadContent("jpg")},
	})
	upload.AssertForbidden()

	move := moveRequest(client, token, tenancytest.HostA, map[string]string{
		"source_url":      "test.png",
		"destination_url": "/test2.png",
	})
	move.AssertForbidden()

	del := deleteRequest(client, token, tenancytest.HostA, "test.png")
	del.AssertForbidden()
}

// TestFileUploadIsInvisibleAcrossTenants is the isolation test for the write
// endpoints: a file uploaded on tenant a is invisible on tenant b — the list
// on b does not carry it, deleting b's copy of the path answers 400, and
// moving b's copy of the path answers the 422 the MoveException renders.
func TestFileUploadIsInvisibleAcrossTenants(t *testing.T) {
	client := newFilesClient(t)
	a, b := tenancytest.TwoTenants(t, client)
	_, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test")

	upload := uploadFiles(t, client, tokenA, tenancytest.HostA, "/", []uploadFile{
		{name: "secret.jpg", content: uploadContent("jpg")},
	})
	upload.AssertOK()

	listB := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	if _, ok := entryByName(listB.JSON[fileListEnvelope]().Data.Data, "secret.jpg"); ok {
		t.Errorf("tenant b's listing carries secret.jpg, want it invisible")
	}

	delB := deleteRequest(client, tokenB, tenancytest.HostB, "secret.jpg")
	delB.AssertBadRequest()

	// A move of tenant a's file on tenant b fails: the source does not
	// exist on b's disk, so the move answers the 422 the MoveException
	// renders — the move endpoint is invisible across tenants too.
	moveB := moveRequest(client, tokenB, tenancytest.HostB, map[string]string{
		"source_url":      "secret.jpg",
		"destination_url": "moved.jpg",
	})
	moveB.AssertUnprocessable()

	// Tenant a's file is untouched: the failed move on b did not reach it.
	listA := client.Do(apiRequest(http.MethodGet,
		"/api/admin/file/list?"+fileQuery(map[string]string{"directory": "/"}),
		tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	if _, ok := entryByName(listA.JSON[fileListEnvelope]().Data.Data, "secret.jpg"); !ok {
		t.Errorf("tenant a lost secret.jpg after tenant b's move")
	}
}
