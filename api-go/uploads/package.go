// Package uploads is the Go port of the PHP Ulams\Uploads package
// (api/packages/uploads). This task ports the zip-hardening core: the zip
// limits and entry value objects (contracts), the UploadRejected error
// (contracts), the zip inspector (path normalisation and every
// hostile-archive check) and the safe extractor (entry-by-entry extraction
// with real-byte counting and cleanup). Later tasks add the upload guard,
// the content route and the config loader.
package uploads

import (
	laravel "go.laravel.com"
)

// Package installs the uploads package.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations. Task 101801 registers
// nothing yet: task 101802 adds the config, the contracts provider and the
// routes.
func (p *Package) Register(app *laravel.Registrar) error {
	return nil
}