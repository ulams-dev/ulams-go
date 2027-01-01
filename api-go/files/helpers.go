package files

import (
	"context"

	"go.laravel.com/web"

	"app/tenancy"
)

// This file ports Ulams\Files\Helpers\FileHelper
// (api/packages/files/src/Helpers/FileHelper.php), the static helper other
// packages call to turn an upload or a storage path into a stored path. The
// PHP class is static; the Go port is a set of plain functions taking the
// context first (the house pattern). Every disk operation goes through
// tenancy.Disk(ctx), the tenant's disk, the Go counterpart of PHP's default
// disk.

// GetFilePath is the Go port of FileHelper::getFilePath. It answers the
// path an upload or a storage string resolves to:
//
//   - a *web.Upload is stored on the tenant's disk under destinationPath
//     with its slugified name and original extension, and the stored path
//     is answered (the PHP storePubliclyAs branch);
//   - a string that exists on the tenant's disk is answered unchanged;
//   - anything else — a string the disk does not hold, or a value that is
//     neither an upload nor a string — answers the empty string, the Go
//     counterpart of the PHP null.
func GetFilePath(ctx context.Context, fileOrString any, destinationPath string) (string, error) {
	switch value := fileOrString.(type) {
	case *web.Upload:
		return StorePublicly(ctx, value, destinationPath)

	case string:
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return "", err
		}

		exists, err := disk.Exists(ctx, value)
		if err != nil {
			return "", err
		}
		if exists {
			return value, nil
		}

		return "", nil

	default:
		return "", nil
	}
}

// StorePublicly is the upload branch of GetFilePath, the Go counterpart of
// the PHP storePubliclyAs call: it stores the uploaded file on the tenant's
// disk under dir with its slugified name and original extension, and
// answers the stored path. It is the method the contracts.Files interface
// carries (see api-go/contracts).
func StorePublicly(ctx context.Context, file *web.Upload, dir string) (string, error) {
	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return "", err
	}

	return file.StoreAs(ctx, disk, dir, cleanFilenameString(file.Name))
}

// GetMimesRule is the Go port of FileHelper::getMimesRule: the "mimes:"
// rule string built from the files.mimes config value, or the empty string
// when the config holds no mimes (the PHP null). The context is accepted
// for symmetry with the other helpers; the mimes config is global, not
// tenant-bound.
func GetMimesRule(_ context.Context) string {
	mimes := Mimes()
	if mimes == "" {
		return ""
	}

	return "mimes:" + mimes
}

// filesService provides the contracts.Files interface: the files package's
// StorePublicly, the GetFilePath upload branch. The package registers it in
// its Register with contracts.Provide; the unported packages read it back
// with contracts.Use once they are ported.
type filesService struct{}

// StorePublicly implements contracts.Files: it stores the uploaded file on
// the tenant's disk under dir with its slugified name and original
// extension and answers the stored path.
func (filesService) StorePublicly(ctx context.Context, file *web.Upload, dir string) (string, error) {
	return StorePublicly(ctx, file, dir)
}
