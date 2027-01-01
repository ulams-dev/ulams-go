package files_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"app/files"
	"app/tenancy/tenancytest"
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