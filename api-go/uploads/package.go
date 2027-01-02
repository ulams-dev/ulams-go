// Package uploads is the Go port of the PHP Ulams\Uploads package
// (api/packages/uploads). Task 101801 ported the zip-hardening core: the
// zip limits and entry value objects (contracts), the UploadRejected error
// (contracts), the zip inspector (path normalisation and every
// hostile-archive check) and the safe extractor (entry-by-entry extraction
// with real-byte counting and cleanup). Task 101802 adds the ulams_uploads
// config, the upload guard, the virus-scanner contract with its NullScanner
// default, the SafeUpload validation rule and the contracts.Uploads
// provider. Later tasks add the content route and the S3 hardening.
package uploads

import (
	laravel "go.laravel.com"

	"app/contracts"
)

// Package installs the uploads package.
type Package struct{}

// New returns the package.
func New() *Package {
	return &Package{}
}

// Register installs the package's components. Laravel may call it more than
// once; every call produces the same registrations: the scanner binding is
// the same value and contracts.Provide replaces the earlier provider.
func (p *Package) Register(app *laravel.Registrar) error {
	// Bind the scanner the config selects, the Go counterpart of the PHP
	// register()'s VirusScannerContract singleton: the package guard answers
	// it from here on. NullScanner until task 101803 adds ClamdScanner. The
	// config itself reads the process environment on every access
	// (config.go), so there is nothing to load here.
	guard.Scanner = newScanner()

	// The contracts.Uploads implementation: the upload guard and the zip
	// inspector and extractor, so the consumer packages (scorm, cmi5,
	// courses-import-export, interactive, course-builder, liascript) can
	// check uploads and handle archives through the contract.
	contracts.Provide[contracts.Uploads](app, uploadsService{})

	return nil
}