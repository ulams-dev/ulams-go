package auth_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"

	"app/auth"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the avatar handler tests for the four handlers (task
// 101321): ProfileAPIController@uploadAvatar and @deleteAvatar and
// Admin\UserController@uploadAvatar and @deleteAvatar. It covers the
// behaviour the PHP ProfileApiTest and UserApiTest assert for these routes —
// the upload stores the file and sets path_avatar, the deletion removes the
// file and clears path_avatar, the admin acts on another user's avatar, the
// admin accepts a path string under the avatars/<id> prefix (the
// FileOrStringRule), a non-image is refused — plus the two-tenant isolation
// test every new endpoint gets: the avatar of tenant a's user is stored in
// tenant a's disk and is invisible to tenant b. The full 1:1 port of
// tests/API/ProfileApiTest.php happens in task 101337.
//
// The tenants run on the local fallback disk (the test client carries no
// AWS_* variables, so tenancy.Disk gives each tenant a directory beneath
// storage/app/tenants): the file assertions read and list that directory,
// the way the settings package's theme logo tests do. The built local disk
// has no public URL, so the resource's avatar field degrades to no avatar
// instead of failing the request (see port/packages/auth/deviations.md).

// avatarTestPNG is the 1x1 PNG the avatar tests upload, the
// UploadedFile::fake()->image('mj.png') of the PHP tests.
const avatarTestPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

// avatarPNG decodes the 1x1 PNG test fixture.
func avatarPNG() []byte {
	data, err := base64.StdEncoding.DecodeString(avatarTestPNG)
	if err != nil {
		panic(err)
	}

	return data
}

// uploadAvatar posts the multipart avatar upload to path on host, carrying
// token as a bearer token and fileName/content as the avatar file. The Go
// counterpart of the PHP test's actingAs($user)->json('POST', path,
// ['avatar' => UploadedFile::fake()->image(fileName)]).
func uploadAvatar(t *testing.T, client *laraveltest.Client, token, host, path, fileName string, content []byte) *webtest.Response {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("avatar", fileName)
	if err != nil {
		t.Fatalf("creating the multipart file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("writing the multipart file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("closing the multipart writer: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, path, &body)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+token)

	return client.Do(request)
}

// withTenantDisk runs fn against tenant's disk inside the tenant's context.
func withTenantDisk(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, fn func(ctx context.Context, disk *storage.Disk)) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return err
		}
		fn(ctx, disk)

		return nil
	}); err != nil {
		t.Fatalf("the tenant disk operation: %v", err)
	}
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

// diskFileContents answers the contents of path on tenant's disk.
func diskFileContents(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, path string) []byte {
	t.Helper()

	var contents []byte
	withTenantDisk(t, client, tenant, func(ctx context.Context, disk *storage.Disk) {
		var err error
		contents, err = disk.Get(ctx, path)
		if err != nil {
			t.Fatalf("reading the file from the tenant disk: %v", err)
		}
	})

	return contents
}

// setupAvatarTenant prepares tenant for the avatar-handler tests: the
// Passport key pair, the personal access client and the categories table the
// interests relation's eager load reads. It runs once per tenant per test:
// a second setupTokenTenant call for the same tenant would regenerate the
// key pair and invalidate the tokens the first call's users hold, so the
// tests that need more than one user call this once and then newAvatarUser
// per user. The tenant is a pointer because setupTokenTenant writes the
// fresh key pair onto the struct the tests issue tokens with.
func setupAvatarTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	setupTokenTenant(t, client, tenant)
	ensureTable(t, client, *tenant, "categories", categoriesDDL)
}

// newAvatarUser creates user in the prepared tenant, grants the given
// permissions and answers the user with a bearer token issued for it.
// setupAvatarTenant must have run for tenant first.
func newAvatarUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email, password string, permissions ...string) (models.User, string) {
	t.Helper()

	user := createServiceUser(t, client, tenant, name, email, password, true, true)

	for _, permission := range permissions {
		grantPolicyPermission(t, client, tenant, &user.User, permission)
	}

	token := issueProfileToken(t, client, tenant, &user.User)

	return user.User, token
}

// setupAvatarUser prepares tenant for the avatar-handler tests and creates
// one user holding the given permissions with a bearer token. It answers
// the user and the token.
func setupAvatarUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email, password string, permissions ...string) (models.User, string) {
	t.Helper()

	setupAvatarTenant(t, client, &tenant)

	return newAvatarUser(t, client, tenant, name, email, password, permissions...)
}

// avatarPath answers the path an avatar of user with the given file name is
// stored at: avatars/<user id>/<slugified name>.
func avatarPath(userID int64, fileName string) string {
	return "avatars/" + strconv.FormatInt(userID, 10) + "/" + fileName
}

// TestProfileUploadAvatarStoresTheFile ports ProfileAPIController@uploadAvatar:
// the signed-in user's avatar upload stores the file on the tenant's disk
// under avatars/<user id> with the slugified name, sets path_avatar and
// answers the UserFullResource's shape behind the success envelope with the
// "Avatar uploaded" message. The resource's avatar field degrades to no
// avatar on the test's local fallback disk, which carries no public URL.
func TestProfileUploadAvatarStoresTheFile(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupAvatarUser(t, client, a, "Alice", "alice@a.test", "secret",
		string(auth.PermissionUserUpdateSelf))

	res := uploadAvatar(t, client, token, tenancytest.HostA, "/api/profile/upload-avatar", "My Photo.png", avatarPNG())
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Avatar uploaded")

	// The path_avatar is the slugified file name under avatars/<user id>.
	expected := avatarPath(user.ID, "my-photo.png")
	res.AssertJSONPath("data.path_avatar", expected)

	// The file is stored on the tenant's disk with the uploaded content.
	if !diskFileExists(t, client, a, expected) {
		t.Fatalf("the avatar %s is not on the %s tenant's disk", expected, a.Slug)
	}
	if contents := diskFileContents(t, client, a, expected); !bytes.Equal(contents, avatarPNG()) {
		t.Error("the stored avatar does not hold the uploaded content")
	}

	// The user's row carries the path.
	stored := findProfileUser(t, client, a, user.ID)
	if stored.PathAvatar == nil || *stored.PathAvatar != expected {
		t.Errorf("path_avatar = %v, want %s", stored.PathAvatar, expected)
	}
}

// TestProfileDeleteAvatarRemovesTheFile ports ProfileAPIController@deleteAvatar:
// the signed-in user's avatar deletion removes the file from the tenant's
// disk, clears path_avatar and answers the success envelope with the
// "Avatar deleted" message.
func TestProfileDeleteAvatarRemovesTheFile(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupAvatarUser(t, client, a, "Alice", "alice@a.test", "secret",
		string(auth.PermissionUserUpdateSelf))

	upload := uploadAvatar(t, client, token, tenancytest.HostA, "/api/profile/upload-avatar", "mj.png", avatarPNG())
	upload.AssertOK()
	stored := avatarPath(user.ID, "mj.png")

	res := client.Do(apiRequest(http.MethodDelete, "/api/profile/delete-avatar", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Avatar deleted")

	// The file is removed from the tenant's disk.
	if diskFileExists(t, client, a, stored) {
		t.Errorf("the avatar %s is still on the %s tenant's disk", stored, a.Slug)
	}

	// The user's row no longer carries the path.
	unchanged := findProfileUser(t, client, a, user.ID)
	if unchanged.PathAvatar != nil {
		t.Errorf("path_avatar = %v, want nil", *unchanged.PathAvatar)
	}
}

// TestProfileDeleteAvatarWithoutAnAvatar ports the deleteAvatar 422 branch:
// a user without an avatar answers the "Avatar not deleted" 422 the PHP
// sendError carries.
func TestProfileDeleteAvatarWithoutAnAvatar(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, token := setupAvatarUser(t, client, a, "Alice", "alice@a.test", "secret",
		string(auth.PermissionUserUpdateSelf))

	res := client.Do(apiRequest(http.MethodDelete, "/api/profile/delete-avatar", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertUnprocessable()
	res.AssertJSONPath("success", false)
	res.AssertJSONPath("message", "Avatar not deleted")
}

// TestProfileUploadAvatarRejectsANonImage ports the UploadAvatarRequest
// validation: an upload whose content is not one of the avatar mimes
// answers the 422 the PHP exception handler renders, and no file is stored.
func TestProfileUploadAvatarRejectsANonImage(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupAvatarUser(t, client, a, "Alice", "alice@a.test", "secret",
		string(auth.PermissionUserUpdateSelf))

	res := uploadAvatar(t, client, token, tenancytest.HostA, "/api/profile/upload-avatar", "notes.txt", []byte("just text, not an image"))
	res.AssertUnprocessable()
	res.AssertJSONPathWhere("errors.avatar", func(messages []string) bool {
		return len(messages) > 0
	})

	// The user's row is left alone.
	unchanged := findProfileUser(t, client, a, user.ID)
	if unchanged.PathAvatar != nil {
		t.Errorf("path_avatar = %v, want nil", *unchanged.PathAvatar)
	}
}

// TestAdminUploadsAndDeletesAnotherUserAvatar ports
// Admin\UserController@uploadAvatar and @deleteAvatar: an admin holding the
// user_update permission uploads and deletes another user's avatar. The
// upload stores the file on the tenant's disk and sets the target's
// path_avatar; the deletion removes the file and clears the path.
func TestAdminUploadsAndDeletesAnotherUserAvatar(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupAvatarTenant(t, client, &a)
	admin, adminToken := newAvatarUser(t, client, a, "Audrey", "admin@a.test", "secret",
		string(auth.PermissionUserUpdate))
	target, _ := newAvatarUser(t, client, a, "Tom", "tom@a.test", "secret")

	upload := uploadAvatar(t, client, adminToken, tenancytest.HostA, "/api/admin/users/"+strconv.FormatInt(target.ID, 10)+"/avatar", "mj.png", avatarPNG())
	upload.AssertOK()
	upload.AssertJSONPath("success", true)
	upload.AssertJSONPath("message", "Avatar uploaded")

	expected := avatarPath(target.ID, "mj.png")
	upload.AssertJSONPath("data.id", target.ID)
	upload.AssertJSONPath("data.path_avatar", expected)

	if !diskFileExists(t, client, a, expected) {
		t.Fatalf("the avatar %s is not on the %s tenant's disk", expected, a.Slug)
	}

	stored := findProfileUser(t, client, a, target.ID)
	if stored.PathAvatar == nil || *stored.PathAvatar != expected {
		t.Errorf("path_avatar = %v, want %s", stored.PathAvatar, expected)
	}

	// The admin's own row is left alone.
	own := findProfileUser(t, client, a, admin.ID)
	if own.PathAvatar != nil {
		t.Errorf("the admin's path_avatar = %v, want nil", *own.PathAvatar)
	}

	res := client.Do(apiRequest(http.MethodDelete, "/api/admin/users/"+strconv.FormatInt(target.ID, 10)+"/avatar", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Avatar deleted")

	if diskFileExists(t, client, a, expected) {
		t.Errorf("the avatar %s is still on the %s tenant's disk", expected, a.Slug)
	}

	unchanged := findProfileUser(t, client, a, target.ID)
	if unchanged.PathAvatar != nil {
		t.Errorf("path_avatar = %v, want nil", *unchanged.PathAvatar)
	}
}

// TestAdminAvatarStringPath ports the UserAvatarUploadRequest's
// FileOrStringRule string branch: the admin points a user's avatar at a
// file already on the tenant's disk under the avatars/<id> prefix, and a
// path outside the prefix or a missing file answers the 422 the PHP rule
// carries.
func TestAdminAvatarStringPath(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupAvatarTenant(t, client, &a)
	admin, adminToken := newAvatarUser(t, client, a, "Audrey", "admin@a.test", "secret",
		string(auth.PermissionUserUpdate))
	target, _ := newAvatarUser(t, client, a, "Tom", "tom@a.test", "secret")

	// A file on the tenant's disk under the target's prefix, the
	// Storage::makeDirectory + copy of the PHP test.
	inside := avatarPath(target.ID, "avatar.jpg")
	withTenantDisk(t, client, a, func(ctx context.Context, disk *storage.Disk) {
		if err := disk.Put(ctx, inside, avatarPNG()); err != nil {
			t.Fatalf("storing the avatar fixture: %v", err)
		}
	})

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users/"+strconv.FormatInt(target.ID, 10)+"/avatar", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"avatar": inside,
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Avatar uploaded")
	res.AssertJSONPath("data.path_avatar", inside)

	stored := findProfileUser(t, client, a, target.ID)
	if stored.PathAvatar == nil || *stored.PathAvatar != inside {
		t.Errorf("path_avatar = %v, want %s", stored.PathAvatar, inside)
	}

	// A path outside the target's prefix answers the 422 the PHP rule
	// carries (the PHP testUploadAvatarFileAsWrongPath).
	outside := avatarPath(admin.ID, "avatar.jpg")
	withTenantDisk(t, client, a, func(ctx context.Context, disk *storage.Disk) {
		if err := disk.Put(ctx, outside, avatarPNG()); err != nil {
			t.Fatalf("storing the wrong-path fixture: %v", err)
		}
	})

	wrong := client.Do(apiRequest(http.MethodPost, "/api/admin/users/"+strconv.FormatInt(target.ID, 10)+"/avatar", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"avatar": outside,
	}))
	wrong.AssertUnprocessable()
	wrong.AssertJSONPathWhere("errors.avatar", func(messages []string) bool {
		return len(messages) > 0
	})

	// A missing file answers the 422 the PHP rule carries.
	missing := client.Do(apiRequest(http.MethodPost, "/api/admin/users/"+strconv.FormatInt(target.ID, 10)+"/avatar", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"avatar": avatarPath(target.ID, "gone.jpg"),
	}))
	missing.AssertUnprocessable()
	missing.AssertJSONPathWhere("errors.avatar", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestAdminAvatarUnknownUser ports the admin requests' parent id rules and
// the authorize() route-user lookup: an id the tenant's users table does not
// carry answers the 422 UserNotFoundException the PHP authorize() throws.
func TestAdminAvatarUnknownUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAvatarUser(t, client, a, "Audrey", "admin@a.test", "secret",
		string(auth.PermissionUserUpdate))

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users/424242/avatar", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"avatar": "avatars/424242/mj.png",
	}))
	res.AssertUnprocessable()
	res.AssertJSONPath("message", "User Not Found")

	deleted := client.Do(apiRequest(http.MethodDelete, "/api/admin/users/424242/avatar", tenancytest.HostA, "Bearer "+adminToken, nil))
	deleted.AssertUnprocessable()
	deleted.AssertJSONPath("message", "User Not Found")
}

// TestAvatarTwoTenantIsolation proves the two-tenant isolation: the avatar
// of tenant a's user is stored in tenant a's disk and is invisible to
// tenant b — tenant b's user holds no avatar, the file is not on tenant b's
// disk, and tenant b's own upload lands on tenant b's disk.
func TestAvatarTwoTenantIsolation(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)

	userA, tokenA := setupAvatarUser(t, client, a, "Alice", "alice@a.test", "secret",
		string(auth.PermissionUserReadSelf), string(auth.PermissionUserUpdateSelf))
	userB, tokenB := setupAvatarUser(t, client, b, "Bob", "bob@b.test", "secret",
		string(auth.PermissionUserReadSelf), string(auth.PermissionUserUpdateSelf))

	// Tenant a's user uploads an avatar.
	upload := uploadAvatar(t, client, tokenA, tenancytest.HostA, "/api/profile/upload-avatar", "mj.png", avatarPNG())
	upload.AssertOK()
	pathA := avatarPath(userA.ID, "mj.png")

	// The file is on tenant a's disk and not on tenant b's.
	if !diskFileExists(t, client, a, pathA) {
		t.Fatalf("the avatar %s is not on the %s tenant's disk", pathA, a.Slug)
	}
	if diskFileExists(t, client, b, pathA) {
		t.Errorf("the avatar %s leaked onto the %s tenant's disk", pathA, b.Slug)
	}

	// Tenant b's user holds no avatar: the profile answers no path.
	profile := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostB, "Bearer "+tokenB, nil))
	profile.AssertOK()
	profile.AssertJSONMissingPath("data.path_avatar")

	// Tenant b's own upload lands on tenant b's disk.
	uploadB := uploadAvatar(t, client, tokenB, tenancytest.HostB, "/api/profile/upload-avatar", "bob.png", avatarPNG())
	uploadB.AssertOK()
	pathB := avatarPath(userB.ID, "bob.png")

	if !diskFileExists(t, client, b, pathB) {
		t.Errorf("the avatar %s is not on the %s tenant's disk", pathB, b.Slug)
	}
	if diskFileExists(t, client, a, pathB) {
		t.Errorf("the avatar %s leaked onto the %s tenant's disk", pathB, a.Slug)
	}

	// Each tenant's deletion removes only its own file.
	deleted := client.Do(apiRequest(http.MethodDelete, "/api/profile/delete-avatar", tenancytest.HostB, "Bearer "+tokenB, nil))
	deleted.AssertOK()

	if diskFileExists(t, client, b, pathB) {
		t.Errorf("the avatar %s is still on the %s tenant's disk", pathB, b.Slug)
	}
	if !diskFileExists(t, client, a, pathA) {
		t.Errorf("the %s tenant's deletion removed the %s avatar", b.Slug, pathA)
	}
}