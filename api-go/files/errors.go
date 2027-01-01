package files

import (
	"fmt"
	"net/http"
)

// This file ports the files package's four exception types
// (api/packages/files/src/Http/Exceptions) to Go error types. The PHP
// classes implement the Renderable contract
// (Http/Exceptions/Contracts/Renderable.php) and carry their HTTP status
// and {"message": ...} body in render(); the Go port carries the message
// and the status, and the framework's web.Fail answers the status with the
// {"message": ...} JSON envelope the PHP render() builds — the framework's
// JSON error body is {"message": ...}, the same shape. The PHP
// AccessDeniedHttpException → 403 {"error": message} mapping the package's
// Handler registers is already the framework's 403 shape; see
// port/packages/files/deviations.md.

// fileError is the base the four error types below embed: the message and
// the HTTP status the PHP exception renders. It is the Go counterpart of
// the shared shape the four PHP exceptions carry — each extends \Exception
// or \LogicException and implements Renderable with the same
// JsonResponse(["message" => $this->getMessage()], $status) body.
type fileError struct {
	// Message is the error message, the PHP exception's getMessage().
	Message string
	// Status is the HTTP status the PHP exception renders.
	Status int
}

// Error answers the message, the Go counterpart of getMessage().
func (e *fileError) Error() string { return e.Message }

// StatusCode answers the HTTP status the PHP exception renders, so the
// framework's web.Fail answers the same status the PHP exception handler
// does (the framework reads the status off any error in the chain that
// implements StatusCode() int; the concrete errors below promote this
// method).
func (e *fileError) StatusCode() int { return e.Status }

// CannotDeleteFileError is the Go port of
// Ulams\Files\Http\Exceptions\CannotDeleteFile: the file at the URL does
// not exist or could not be removed. The PHP exception renders
// {"message": ...} with 400.
type CannotDeleteFileError struct{ fileError }

// NewCannotDeleteFileError builds the error with the PHP message and 400.
func NewCannotDeleteFileError(url string) *CannotDeleteFileError {
	return &CannotDeleteFileError{fileError{
		Message: fmt.Sprintf(`Failed to delete the file "%s"`, url),
		Status:  http.StatusBadRequest,
	}}
}

// DirectoryOutsideOfRootError is the Go port of
// Ulams\Files\Http\Exceptions\DirectoryOutsideOfRootException: the
// directory climbs above the disk root. The PHP exception extends
// \LogicException and renders {"message": ...} with 405.
type DirectoryOutsideOfRootError struct{ fileError }

// NewDirectoryOutsideOfRootError builds the error with the PHP message and
// 405.
func NewDirectoryOutsideOfRootError(directory string) *DirectoryOutsideOfRootError {
	return &DirectoryOutsideOfRootError{fileError{
		Message: fmt.Sprintf(`Directory "%s" is outside of allowed root`, directory),
		Status:  http.StatusMethodNotAllowed,
	}}
}

// MoveError is the Go port of Ulams\Files\Http\Exceptions\MoveException:
// the move failed or the source file does not exist. The PHP exception
// renders {"message": ...} with 422.
type MoveError struct{ fileError }

// NewMoveError builds the error with the PHP message and 422.
func NewMoveError(sourceURL, destinationURL string) *MoveError {
	return &MoveError{fileError{
		Message: fmt.Sprintf("Cannot move file %s to %s", sourceURL, destinationURL),
		Status:  http.StatusUnprocessableEntity,
	}}
}

// PutAllError is the Go port of Ulams\Files\Http\Exceptions\PutAllException:
// an upload could not be stored. The PHP exception renders
// {"message": ...} with 422.
type PutAllError struct{ fileError }

// NewPutAllError builds the error with the PHP message and 422.
func NewPutAllError(filename, directory string) *PutAllError {
	return &PutAllError{fileError{
		Message: fmt.Sprintf("Cannot put file %s to %s", filename, directory),
		Status:  http.StatusUnprocessableEntity,
	}}
}
