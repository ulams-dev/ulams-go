package core_test

// The local-path storage helper tests, ported from
// api/packages/core/tests/Features/LocalCopyTest.php. The PHP test fakes S3
// with a FakeS3 mock that records the commands; the Go port stands up a small
// httptest server that answers the S3 REST calls the driver makes (PUT, HEAD,
// GET), which is the closest counterpart to FakeS3. The local branch runs on
// the tenancy local fallback the tests use.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/storage"

	"app/core"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// fakeS3 stands up an httptest server that answers the S3 REST calls the
// framework's S3 driver makes, and returns the disk config pointed at it. It
// is the Go counterpart of the PHP FakeS3: it keeps the objects in memory and
// serves PUT, HEAD and GET, so LocalCopy's non-local branch can run end to
// end.
func fakeS3(t *testing.T) config.S3Disk {
	t.Helper()

	var mu sync.Mutex
	objects := map[string][]byte{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/test-bucket/")

		mu.Lock()
		defer mu.Unlock()

		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[key] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			if _, ok := objects[key]; ok {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case http.MethodGet:
			body, ok := objects[key]
			if !ok {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>`)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(body)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)

	return config.S3Disk{
		Bucket:      "test-bucket",
		Region:      "us-east-1",
		Endpoint:    server.URL,
		PathStyle:   true,
		Credentials: config.AWSCredentials{AccessKeyID: "AKID", SecretAccessKey: "secret"},
	}
}

// leftovers answers the temporary files LocalCopy leaves in the system temp
// directory, the PHP LocalCopyTest::leftovers.
func leftovers(t *testing.T) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(os.TempDir(), "ulams-copy-*"))
	if err != nil {
		t.Fatalf("listing the temporary files: %v", err)
	}

	return matches
}

// TestLocalCopyHandsOutTheFileItselfOnALocalDisk ports
// LocalCopyTest::testALocalDiskHandsOutTheFileItself: on a local disk the
// callback gets the file's own path, nothing is copied, and the object stays.
func TestLocalCopyHandsOutTheFileItselfOnALocalDisk(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return err
		}
		if err := disk.Put(ctx, "docs/a.pdf", []byte("local bytes")); err != nil {
			return err
		}

		own, err := disk.Path(ctx, "docs/a.pdf")
		if err != nil {
			return err
		}

		var seenPath string
		got, err := core.LocalCopy(ctx, "docs/a.pdf", func(localPath string) (string, error) {
			seenPath = localPath
			data, err := os.ReadFile(localPath)

			return string(data), err
		}, "")
		if err != nil {
			return err
		}
		if got != "local bytes" {
			return fmt.Errorf("LocalCopy answered %q, want %q", got, "local bytes")
		}
		if seenPath != own {
			return fmt.Errorf("the callback got %q, want the file's own path %q", seenPath, own)
		}

		exists, err := disk.Exists(ctx, "docs/a.pdf")
		if err != nil {
			return err
		}
		if !exists {
			return errors.New("the object is gone after LocalCopy")
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestAnS3ObjectIsCopiedToATemporaryFileThatIsRemovedAfterwards ports
// LocalCopyTest::testAnS3ObjectIsCopiedToATemporaryFileThatIsRemovedAfterwards:
// on a non-local disk the object is streamed to a temporary file named after
// its extension, the callback reads it, and the file is removed afterwards.
func TestAnS3ObjectIsCopiedToATemporaryFileThatIsRemovedAfterwards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	disk, err := storage.Build(ctx, fakeS3(t))
	if err != nil {
		t.Fatalf("building the fake S3 disk: %v", err)
	}
	if err := disk.Put(ctx, "course/1/doc.pdf", []byte("remote bytes")); err != nil {
		t.Fatalf("putting the object: %v", err)
	}

	before := leftovers(t)

	var seenPath string
	got, err := core.LocalCopyOnDisk(ctx, disk, "course/1/doc.pdf", func(localPath string) (string, error) {
		seenPath = localPath
		data, err := os.ReadFile(localPath)

		return string(data), err
	}, "")
	if err != nil {
		t.Fatalf("LocalCopy: %v", err)
	}
	if got != "remote bytes" {
		t.Errorf("LocalCopy answered %q, want %q", got, "remote bytes")
	}
	if !strings.HasSuffix(seenPath, ".pdf") {
		t.Errorf("libraries that sniff the extension keep working: the temporary file %q must end in .pdf", seenPath)
	}

	// The temporary file is removed once the callback is done.
	if _, err := os.Stat(seenPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the temporary file %q still exists after LocalCopy", seenPath)
	}

	after := leftovers(t)
	if len(after) != len(before) {
		t.Errorf("LocalCopy left %d temporary file(s) behind, had %d before", len(after), len(before))
	}

	// The object itself is untouched on the disk.
	exists, err := disk.Exists(ctx, "course/1/doc.pdf")
	if err != nil {
		t.Fatalf("checking the object: %v", err)
	}
	if !exists {
		t.Error("the object itself must be untouched")
	}
}

// TestTheTemporaryFileIsRemovedWhenTheCallbackErrors ports
// LocalCopyTest::testTheTemporaryFileIsRemovedWhenTheCallbackThrows: the
// callback's error passes through and the temporary file is still removed.
func TestTheTemporaryFileIsRemovedWhenTheCallbackErrors(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	disk, err := storage.Build(ctx, fakeS3(t))
	if err != nil {
		t.Fatalf("building the fake S3 disk: %v", err)
	}
	if err := disk.Put(ctx, "a.zip", []byte("zip")); err != nil {
		t.Fatalf("putting the object: %v", err)
	}

	before := leftovers(t)

	var seenPath string
	_, err = core.LocalCopyOnDisk(ctx, disk, "a.zip", func(localPath string) (string, error) {
		seenPath = localPath

		return "", errors.New("the library failed")
	}, "")
	if err == nil || !strings.Contains(err.Error(), "the library failed") {
		t.Fatalf("LocalCopy error = %v, want the library's error to pass through", err)
	}

	if _, statErr := os.Stat(seenPath); !errors.Is(statErr, fs.ErrNotExist) {
		t.Errorf("the temporary file %q still exists after the callback errored", seenPath)
	}

	after := leftovers(t)
	if len(after) != len(before) {
		t.Errorf("LocalCopy left %d temporary file(s) behind, had %d before", len(after), len(before))
	}
}

// TestAMissingObjectThrowsAndLeavesNothingBehind ports
// LocalCopyTest::testAMissingObjectThrowsAndLeavesNothingBehind: a missing
// object is an error and no temporary file is left behind.
func TestAMissingObjectThrowsAndLeavesNothingBehind(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	disk, err := storage.Build(ctx, fakeS3(t))
	if err != nil {
		t.Fatalf("building the fake S3 disk: %v", err)
	}

	before := leftovers(t)

	_, err = core.LocalCopyOnDisk(ctx, disk, "nope/missing.png", func(localPath string) (string, error) {
		return "unreachable", nil
	}, "")
	if err == nil {
		t.Fatal("a missing object must error")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the error must be a not-exist error, got %v", err)
	}

	after := leftovers(t)
	if len(after) != len(before) {
		t.Errorf("LocalCopy left %d temporary file(s) behind, had %d before", len(after), len(before))
	}
}

// TestAMissingLocalFileThrows ports LocalCopyTest::testAMissingLocalFileThrows:
// on a local disk a missing object is a not-exist error and the callback
// never runs.
func TestAMissingLocalFileThrows(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var reached bool

		_, err := core.LocalCopy(ctx, "nope.txt", func(localPath string) (string, error) {
			reached = true

			return "unreachable", nil
		}, "")
		if err == nil {
			return errors.New("a missing local file must error")
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the error must be a not-exist error, got %v", err)
		}
		if reached {
			return errors.New("the callback must not run for a missing file")
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestTheExtensionCanBeForced ports LocalCopyTest::testTheExtensionCanBeForced:
// a forced extension names the temporary file even when the object has none.
func TestTheExtensionCanBeForced(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	disk, err := storage.Build(ctx, fakeS3(t))
	if err != nil {
		t.Fatalf("building the fake S3 disk: %v", err)
	}
	if err := disk.Put(ctx, "blob", []byte("x")); err != nil {
		t.Fatalf("putting the object: %v", err)
	}

	var seenPath string
	if _, err := core.LocalCopyOnDisk(ctx, disk, "blob", func(localPath string) (string, error) {
		seenPath = localPath

		return "", nil
	}, "zip"); err != nil {
		t.Fatalf("LocalCopy: %v", err)
	}

	if !strings.HasSuffix(seenPath, ".zip") {
		t.Errorf("the temporary file %q must end in the forced extension .zip", seenPath)
	}
}

// TestIsLocalDiskTellsTheDisksApart ports
// LocalCopyTest::testIsLocalTellsTheDisksApart: a local disk is local, an S3
// disk is not.
func TestIsLocalDiskTellsTheDisksApart(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	local, err := storage.Build(ctx, config.LocalDisk{Root: t.TempDir()})
	if err != nil {
		t.Fatalf("building the local disk: %v", err)
	}
	isLocal, err := core.IsLocalDisk(ctx, local)
	if err != nil {
		t.Fatalf("IsLocalDisk on the local disk: %v", err)
	}
	if !isLocal {
		t.Error("the local disk must be local")
	}

	s3Disk, err := storage.Build(ctx, fakeS3(t))
	if err != nil {
		t.Fatalf("building the fake S3 disk: %v", err)
	}
	isLocal, err = core.IsLocalDisk(ctx, s3Disk)
	if err != nil {
		t.Fatalf("IsLocalDisk on the S3 disk: %v", err)
	}
	if isLocal {
		t.Error("the S3 disk must not be local")
	}
}