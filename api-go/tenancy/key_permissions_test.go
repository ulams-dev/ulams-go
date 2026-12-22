package tenancy_test

import (
	"os"
	"path/filepath"
	"testing"

	"app/tenancy"
)

// The tests in this file port the PHP package's
// tests/Unit/PassportKeyPermissionsTest.php and cover the Passport key-file
// permissions helper.

// TestKeyFilesGetModesPassportAccepts ports
// PassportKeyPermissionsTest::testKeyFilesGetModesPassportAccepts: the key
// files get the modes Passport 13 accepts, whatever mode they had before.
func TestKeyFilesGetModesPassportAccepts(t *testing.T) {
	directory := t.TempDir()

	for _, file := range []string{tenancy.PassportPrivateKeyFile, tenancy.PassportPublicKeyFile} {
		path := filepath.Join(directory, file)
		if err := os.WriteFile(path, []byte("key"), 0o775); err != nil {
			t.Fatalf("writing %s: %v", file, err)
		}
		if err := os.Chmod(path, 0o775); err != nil {
			t.Fatalf("chmod-ing %s: %v", file, err)
		}
	}

	if err := tenancy.ApplyPassportKeyPermissions(directory); err != nil {
		t.Fatalf("applying the key permissions: %v", err)
	}

	for _, check := range []struct {
		file string
		mode os.FileMode
	}{
		{tenancy.PassportPrivateKeyFile, tenancy.PassportPrivateKeyMode},
		{tenancy.PassportPublicKeyFile, tenancy.PassportPublicKeyMode},
	} {
		info, err := os.Stat(filepath.Join(directory, check.file))
		if err != nil {
			t.Fatalf("stat-ing %s: %v", check.file, err)
		}
		if info.Mode().Perm() != check.mode {
			t.Errorf("%s mode = %o, want %o", check.file, info.Mode().Perm(), check.mode)
		}
	}
}

// TestMissingKeyFilesAreSkipped ports
// PassportKeyPermissionsTest::testMissingKeyFilesAreSkipped: applying the
// permissions to a directory without key files neither fails nor creates
// them.
func TestMissingKeyFilesAreSkipped(t *testing.T) {
	directory := t.TempDir()

	if err := tenancy.ApplyPassportKeyPermissions(directory); err != nil {
		t.Fatalf("applying the key permissions: %v", err)
	}

	if _, err := os.Stat(filepath.Join(directory, tenancy.PassportPrivateKeyFile)); !os.IsNotExist(err) {
		t.Errorf("the private key file should not exist: %v", err)
	}
}