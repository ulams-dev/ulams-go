package tenancy

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"go.laravel.com/config"
)

// HandOverStorage hands a tenant storage directory over to the owner of the
// application storage path and fixes the Passport key modes, the PHP
// Ulams\Tenancy\Support\StorageOwnership::handOver. Tenant commands usually
// run as root (`docker compose exec`), while php-fpm runs as the owner of
// the storage directory and must read the tenant's Passport keys and write
// its logs.
//
// The key permissions are applied whenever the directory exists. The chown
// only runs when the process is root: a Go process usually is not, and the
// hand-over is then a no-op beyond the key modes
// (port/packages/tenancy/deviations.md).
func HandOverStorage(ctx context.Context, directory string) error {
	if info, err := os.Stat(directory); err == nil && info.IsDir() {
		if err := ApplyPassportKeyPermissions(directory); err != nil {
			return err
		}
	}

	if os.Geteuid() != 0 {
		// the PHP hands over only when posix_geteuid() === 0
		return nil
	}

	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() {
		return nil
	}

	// the owner and group of the application storage path, the PHP
	// fileowner(storage_path()) and filegroup(storage_path())
	storage, err := os.Stat(config.From(ctx).App.StoragePath())
	if err != nil {
		// the PHP @fileowner answers false and the hand-over stops
		return nil
	}
	stat, ok := storage.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	owner, group := stat.Uid, stat.Gid
	if owner == 0 {
		// the PHP $owner === 0 check: the owner already is root
		return nil
	}

	// os.Chown sets the owner and the group in one call, the PHP chown and
	// chgrp pair
	if err := os.Chown(directory, int(owner), int(group)); err != nil {
		return fmt.Errorf("tenancy: chowning %s: %w", directory, err)
	}

	// the PHP walks the directory and chowns every item, suppressing the
	// errors of the items it cannot touch
	return filepath.WalkDir(directory, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		_ = os.Chown(path, int(owner), int(group))

		return nil
	})
}