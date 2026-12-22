package tenancy

import (
	"fmt"
	"os"
	"path/filepath"
)

// The Passport key files and the modes Passport 13 (league/oauth2-server 9)
// accepts, the PHP Ulams\Tenancy\Support\PassportKeyPermissions: it refuses
// key files whose mode is not 400, 440, 600, 640 or 660, so every request
// that loads the key fails with "Key file ... permissions are not correct".
const (
	// PassportPrivateKeyFile is the tenant's private key file.
	PassportPrivateKeyFile = "oauth-private.key"
	// PassportPublicKeyFile is the tenant's public key file.
	PassportPublicKeyFile = "oauth-public.key"
	// PassportPrivateKeyMode is the mode of the private key: readable by its
	// owner only (the php-fpm user, see HandOverStorage).
	PassportPrivateKeyMode os.FileMode = 0o600
	// PassportPublicKeyMode is the mode of the public key: also
	// group-readable, because the H5P service (api/h5p) verifies tokens with
	// it through a read-only mount; that container gets the storage group
	// (group_add in docker-compose.yml).
	PassportPublicKeyMode os.FileMode = 0o640
)

// ApplyPassportKeyPermissions applies the modes Passport accepts to the key
// files in a storage directory, the PHP
// PassportKeyPermissions::apply. Missing files are skipped.
func ApplyPassportKeyPermissions(directory string) error {
	for _, key := range []struct {
		file string
		mode os.FileMode
	}{
		{PassportPrivateKeyFile, PassportPrivateKeyMode},
		{PassportPublicKeyFile, PassportPublicKeyMode},
	} {
		path := filepath.Join(directory, key.file)
		if _, err := os.Stat(path); err != nil {
			// missing files are skipped, the PHP is_file check
			continue
		}
		if err := os.Chmod(path, key.mode); err != nil {
			return fmt.Errorf("tenancy: setting the mode of %s: %w", path, err)
		}
	}

	return nil
}