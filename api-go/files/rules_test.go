package files_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"

	"app/files"
	"app/tenancy"
	"app/tests"
)

// fakeFile is a validation.File for the rule's upload branch: the test
// supplies the name, the detected content type and the extension the file
// rules check. The framework's request decoder wraps a *web.Upload in its
// own unexported validation.File adapter; this fake stands in for it.
type fakeFile struct {
	name        string
	contentType string
	extension   string
	content     []byte
}

func (f fakeFile) Name() string                 { return f.name }
func (f fakeFile) Size() int64                  { return int64(len(f.content)) }
func (f fakeFile) ContentType() string          { return f.contentType }
func (f fakeFile) Extension() string            { return f.extension }
func (f fakeFile) Open() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(f.content)), nil }

// TestFileOrStringRuleFileBranch ports FileOrStringRuleTest::testFileRule:
// an upload that passes the nested rules is accepted, one that does not is
// rejected.
func TestFileOrStringRuleFileBranch(t *testing.T) {
	client := tests.New(t, laraveltest.FakeDisk())
	ctx := client.Context()

	fileRule := files.NewFileOrStringRule([]validation.Rule{rule.Image}, "")

	// A valid image upload passes.
	if err := fileRule.Validate(ctx, validation.Field{
		Path:    "image",
		Value:   fakeFile{name: "test.jpg", contentType: "image/jpeg", extension: "jpg", content: []byte("x")},
		Present: true,
	}); err != nil {
		t.Errorf("a valid image upload should pass, got %v", err)
	}

	// A non-image upload fails the nested image rule.
	if err := fileRule.Validate(ctx, validation.Field{
		Path:    "image",
		Value:   fakeFile{name: "test.mpg", contentType: "video/mpeg", extension: "mpg", content: []byte("x")},
		Present: true,
	}); err == nil {
		t.Errorf("a non-image upload should fail the image rule")
	}
}

// TestFileOrStringRulePathBranch ports FileOrStringRuleTest::testPathRule:
// a string that exists on the disk and starts with the prefix is accepted;
// a string the disk does not hold fails with "File not exist"; a string
// outside the prefix fails with "Path must start with ...".
func TestFileOrStringRulePathBranch(t *testing.T) {
	client := tests.New(t, laraveltest.FakeDisk())
	ctx := client.Context()

	disk, err := tenancy.Disk(ctx)
	if err != nil {
		t.Fatalf("resolving the tenant disk: %v", err)
	}
	if err := disk.Put(ctx, "images/test.jpg", []byte("jpeg bytes")); err != nil {
		t.Fatalf("seeding the disk: %v", err)
	}

	// A valid existing path under the prefix passes.
	pathRule := files.NewFileOrStringRule([]validation.Rule{rule.Image}, "images")
	if err := pathRule.Validate(ctx, validation.Field{
		Path:    "image",
		Value:   "images/test.jpg",
		Present: true,
	}); err != nil {
		t.Errorf("a valid existing path should pass, got %v", err)
	}

	// A string the disk does not hold fails with "File not exist".
	err = pathRule.Validate(ctx, validation.Field{
		Path:    "image",
		Value:   "images/test2.png",
		Present: true,
	})
	if err == nil {
		t.Fatalf("a missing file should fail")
	}
	if err.Error() != "File not exist" {
		t.Errorf("the missing-file message = %q, want %q", err.Error(), "File not exist")
	}

	// A path that exists but sits outside the prefix fails with the prefix
	// message. The rule answers a *validation.Failure whose Replace fills the
	// :pathPrefix placeholder; the engine renders it to the PHP message.
	prefixRule := files.NewFileOrStringRule([]validation.Rule{rule.Image}, "pathPrefix")
	err = prefixRule.Validate(ctx, validation.Field{
		Path:    "image",
		Value:   "images/test.jpg",
		Present: true,
	})
	if err == nil {
		t.Fatalf("a path outside the prefix should fail")
	}

	var failure *validation.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("the prefix failure is %T, want *validation.Failure", err)
	}
	if failure.Message != "Path must start with :pathPrefix" {
		t.Errorf("the prefix message = %q, want %q", failure.Message, "Path must start with :pathPrefix")
	}
	if failure.Replace["pathPrefix"] != "pathPrefix" {
		t.Errorf("the prefix replacement = %q, want %q", failure.Replace["pathPrefix"], "pathPrefix")
	}
}
