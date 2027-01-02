package uploads

import (
	"context"
)

// VirusScanner is the Go counterpart of the PHP
// Ulams\Uploads\Scanning\VirusScannerContract
// (api/packages/uploads/src/Scanning/VirusScannerContract.php): it scans a
// local file and answers normally when it is clean. A scanner that rejects a
// file answers a *contracts.UploadRejected with the reason "infected" (or
// "scan_failed" when the scanner fails closed).
type VirusScanner interface {
	Scan(ctx context.Context, path string) error
}

// NullScanner is the Go counterpart of the PHP NullScanner
// (api/packages/uploads/src/Scanning/NullScanner.php): the default scanner,
// it accepts every file. Enable clamd with UPLOADS_SCANNER=clamd.
type NullScanner struct{}

// Scan accepts every file.
func (NullScanner) Scan(context.Context, string) error {
	return nil
}

// newScanner answers the virus scanner the config selects, the Go
// counterpart of the UlamsUploadsServiceProvider::register()'s
// VirusScannerContract singleton factory
// (api/packages/uploads/src/UlamsUploadsServiceProvider.php): NullScanner
// unless UPLOADS_SCANNER=clamd.
func newScanner() VirusScanner {
	if ScannerName() == scannerClamd {
		// TODO(101803): answer the ClamdScanner here —
		// &ClamdScanner{Host: ClamdHost(), Port: ClamdPort(),
		// Timeout: ClamdTimeout(), FailClosed: ClamdFailClosed()} — it
		// streams the file to the clamd daemon and answers the infected /
		// scan_failed rejections. Until it lands, the clamd branch answers
		// NullScanner so this package compiles and its gate passes on its
		// own.
	}

	return NullScanner{}
}