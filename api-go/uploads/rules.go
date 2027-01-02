package uploads

import (
	"context"
	"io"
	"os"

	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// SafeUpload is the Go counterpart of the PHP SafeUpload validation rule
// (api/packages/uploads/src/Rules/SafeUpload.php): a form rule that checks
// the uploaded file against the policy of its kind and fails validation with
// the rejection message, so the author sees what was wrong (a zip-slip path,
// the size, the type, the virus, ...). The PHP rule is used as
// `'zip' => ['required', 'file', new SafeUpload('scorm')]`.
//
// The consumer packages (scorm, cmi5, courses-import-export, interactive,
// course-builder, liascript) cannot import app/uploads — the import rule in
// port/CONTRACTS.md — so they cannot use this rule type. Each consumer
// writes a small validation rule of its own that reads the
// contracts.Uploads implementation with contracts.Use and calls its Check
// method, failing the field with the rejection message:
//
//	type SafeScormUpload struct{}
//
//	func (SafeScormUpload) Validate(ctx context.Context, field validation.Field) error {
//		uploads, err := contracts.Use[contracts.Uploads](ctx)
//		if err != nil {
//			return err
//		}
//
//		upload, ok := field.Value.(*web.Upload)
//		if !ok {
//			return field.Fail("The :attribute must be an uploaded file.")
//		}
//
//		if err := uploads.Check(ctx, upload, "scorm", ""); err != nil {
//			return field.Fail(err.Error())
//		}
//
//		return nil
//	}
//
// This rule is the uploads package's own copy of that pattern; it checks
// through the package guard directly. See port/packages/uploads/deviations.md.
type SafeUpload struct {
	// Kind is the upload policy the file is checked against: "scorm",
	// "cmi5", "liascript", "interactive" or "course-import".
	Kind string
}

// Validate checks the uploaded file against the policy of the rule's kind.
// The field value is a *web.Upload when the form was validated directly and
// the framework's validation.File adapter when it came through a request;
// both are checked, and anything else fails with the PHP message.
func (r SafeUpload) Validate(ctx context.Context, field validation.Field) error {
	switch value := field.Value.(type) {
	case *web.Upload:
		if err := guard.Check(ctx, value, r.Kind, ""); err != nil {
			return field.Fail(err.Error())
		}

		return nil

	case validation.File:
		// The framework's request decoder wraps the upload in its own
		// unexported validation.File adapter (web.uploadFile), which
		// carries no path; the rule copies the file to a temporary path
		// and checks the path.
		path, err := copyToTempFile(value)
		if err != nil {
			return field.Fail("The :attribute must be an uploaded file.")
		}
		defer os.Remove(path)

		if err := guard.Check(ctx, path, r.Kind, value.Name()); err != nil {
			return field.Fail(err.Error())
		}

		return nil

	default:
		return field.Fail("The :attribute must be an uploaded file.")
	}
}

// copyToTempFile copies a validation.File to a temporary file and answers
// its path; the caller removes it.
func copyToTempFile(file validation.File) (string, error) {
	source, err := file.Open()
	if err != nil {
		return "", err
	}
	defer source.Close()

	temp, err := os.CreateTemp("", "ulams-upload-*")
	if err != nil {
		return "", err
	}

	if _, err := io.Copy(temp, source); err != nil {
		temp.Close()
		os.Remove(temp.Name())

		return "", err
	}

	if err := temp.Close(); err != nil {
		os.Remove(temp.Name())

		return "", err
	}

	return temp.Name(), nil
}