package files_test

import (
	"context"
	"os"
	"path"
	"reflect"
	"testing"
	"unsafe"

	"go.laravel.com/laraveltest"
	"go.laravel.com/web"

	"app/files"
	"app/tenancy"
	"app/tests"
)

// newUpload builds a *web.Upload from a temp file holding content, the way
// the request decoder builds one from a multipart part. The Upload's path
// field is unexported, so the test sets it with reflect and unsafe.
func newUpload(t *testing.T, name, content string) *web.Upload {
	t.Helper()

	temp, err := os.CreateTemp(t.TempDir(), "upload-*")
	if err != nil {
		t.Fatalf("creating the temp upload: %v", err)
	}
	if _, err := temp.WriteString(content); err != nil {
		t.Fatalf("writing the temp upload: %v", err)
	}
	if err := temp.Close(); err != nil {
		t.Fatalf("closing the temp upload: %v", err)
	}

	upload := &web.Upload{Name: name, Size: int64(len(content))}
	field := reflect.ValueOf(upload).Elem().FieldByName("path")
	reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().SetString(temp.Name())

	return upload
}

// TestGetFilePath ports FileHelperTest::testGetFilePath: an upload is
// stored with its slugified name and original extension and the stored path
// is answered; a string the disk holds is answered unchanged; a string the
// disk does not hold answers the empty string (the PHP null).
func TestGetFilePath(t *testing.T) {
	client := tests.New(t, laraveltest.FakeDisk())
	ctx := client.Context()

	disk, err := tenancy.Disk(ctx)
	if err != nil {
		t.Fatalf("resolving the tenant disk: %v", err)
	}

	// The upload branch: the file is stored with its slugified name and
	// original extension, and the stored path is answered.
	stored, err := files.GetFilePath(ctx, newUpload(t, "new-file.jpg", "jpeg bytes"), "/")
	if err != nil {
		t.Fatalf("storing the upload: %v", err)
	}
	if path.Base(stored) != "new-file.jpg" {
		t.Errorf("the stored path %q does not end in new-file.jpg", stored)
	}
	if exists, err := disk.Exists(ctx, stored); err != nil || !exists {
		t.Errorf("the stored file %q is not on the disk: %v", stored, err)
	}

	// A name with spaces is slugified.
	stored, err = files.GetFilePath(ctx, newUpload(t, "name with space.jpg", "jpeg bytes"), "/")
	if err != nil {
		t.Fatalf("storing the upload: %v", err)
	}
	if path.Base(stored) != "name-with-space.jpg" {
		t.Errorf("the stored path %q does not end in name-with-space.jpg", stored)
	}
	if exists, err := disk.Exists(ctx, stored); err != nil || !exists {
		t.Errorf("the stored file %q is not on the disk: %v", stored, err)
	}

	// The string branch: a path the disk holds is answered unchanged.
	if err := disk.Put(ctx, "images/test.jpg", []byte("jpeg bytes")); err != nil {
		t.Fatalf("seeding the disk: %v", err)
	}
	answered, err := files.GetFilePath(ctx, "images/test.jpg", "/")
	if err != nil {
		t.Fatalf("resolving the existing path: %v", err)
	}
	if answered != "images/test.jpg" {
		t.Errorf("GetFilePath answered %q, want images/test.jpg", answered)
	}

	// A string the disk does not hold answers the empty string.
	missing, err := files.GetFilePath(ctx, "images/nope.jpg", "/")
	if err != nil {
		t.Fatalf("resolving the missing path: %v", err)
	}
	if missing != "" {
		t.Errorf("GetFilePath answered %q for a missing path, want the empty string", missing)
	}
}

// TestGetMimesRule ports FileHelper::getMimesRule: the "mimes:" rule string
// built from the files.mimes config value, or the empty string when the
// config holds no mimes.
func TestGetMimesRule(t *testing.T) {
	// The PHP default mimes list.
	if got, want := files.GetMimesRule(context.Background()), "mimes:"+defaultMimesForTest; got != want {
		t.Errorf("GetMimesRule = %q, want %q", got, want)
	}

	// FILES_MIMES overrides the default.
	t.Setenv(files.MimesEnv, "pdf,png")
	if got, want := files.GetMimesRule(context.Background()), "mimes:pdf,png"; got != want {
		t.Errorf("GetMimesRule = %q, want %q", got, want)
	}

	// An empty FILES_MIMES falls back to the default, so the rule is never
	// empty while the config holds mimes.
	t.Setenv(files.MimesEnv, "")
	if got, want := files.GetMimesRule(context.Background()), "mimes:"+defaultMimesForTest; got != want {
		t.Errorf("GetMimesRule = %q, want %q", got, want)
	}
}

// defaultMimesForTest is the PHP config's default files.mimes value, the
// same one files.Mimes answers when FILES_MIMES is unset.
const defaultMimesForTest = "avi,mov,mp3,mp4,wmv,pdf,doc,docx,ppt,png,jpg,jpeg,gif,webp,svg,xlsx,zip"
