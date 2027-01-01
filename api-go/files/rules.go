package files

import (
	"context"
	"errors"
	"strings"

	"go.laravel.com/validation"

	"app/tenancy"
)

// FileOrStringRule is the Go port of Ulams\Files\Rules\FileOrStringRule
// (api/packages/files/src/Rules/FileOrStringRule.php). It accepts either:
//
//   - an uploaded file that passes the nested fileRules, the PHP
//     isValidFile branch, or
//   - a string that exists on the tenant's disk and, when pathPrefix is
//     set, starts with pathPrefix.
//
// The PHP rule implements Illuminate\Contracts\Validation\Rule; the Go port
// is a validation.Rule (see port/packages/files/deviations.md). The failure
// messages are the PHP ones: "File not exist" and "Path must start with
// :pathPrefix".
type FileOrStringRule struct {
	fileRules  []validation.Rule
	pathPrefix string
}

// NewFileOrStringRule returns a FileOrStringRule that validates an uploaded
// file against fileRules, or a storage path that exists on the tenant's
// disk and starts with pathPrefix. An empty pathPrefix disables the prefix
// check.
func NewFileOrStringRule(fileRules []validation.Rule, pathPrefix string) *FileOrStringRule {
	return &FileOrStringRule{fileRules: fileRules, pathPrefix: pathPrefix}
}

// Validate implements validation.Rule. An uploaded file is checked against
// the nested rules; a string is checked against the tenant's disk and the
// optional prefix. A value that is neither an upload nor a string passes,
// the way the PHP passes() answers true for any other value.
func (r *FileOrStringRule) Validate(ctx context.Context, field validation.Field) error {
	if _, ok := field.File(); ok {
		return r.validateFile(ctx, field)
	}

	value, ok := field.Value.(string)
	if !ok {
		return nil
	}

	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return err
	}

	exists, err := disk.Exists(ctx, value)
	if err != nil {
		return err
	}
	if !exists {
		return field.Fail("File not exist")
	}

	if r.pathPrefix != "" && !strings.HasPrefix(value, r.pathPrefix) {
		return &validation.Failure{
			Rule:    "file_or_string",
			Message: "Path must start with :pathPrefix",
			Replace: map[string]string{"pathPrefix": r.pathPrefix},
		}
	}

	return nil
}

// validateFile is the Go port of FileOrStringRule::isValidFile: it runs the
// nested rules against the uploaded file and answers their failures. The
// PHP method concatenates every message with ","; the Go port answers the
// failures joined, so the validation engine reports each one.
func (r *FileOrStringRule) validateFile(ctx context.Context, field validation.Field) error {
	var failures []error
	for _, nested := range r.fileRules {
		if err := nested.Validate(ctx, field); err != nil {
			failures = append(failures, err)
		}
	}

	switch len(failures) {
	case 0:
		return nil
	case 1:
		return failures[0]
	default:
		return errors.Join(failures...)
	}
}
