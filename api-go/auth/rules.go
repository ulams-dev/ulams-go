package auth

import (
	"context"
	"strings"

	"go.laravel.com/validation"

	"app/models"
	"app/passport"
)

// This file ports the auth package's validation rules
// (api/packages/auth/src/Rules). A framework rule is a type with a
// Validate(ctx, validation.Field) error method (the validation-and-input
// skill); the PHP Rule interface's passes/message pair becomes that method
// answering field.Fail with the PHP message. See
// port/packages/auth/deviations.md.

// MatchOldPassword is the Go port of Ulams\Auth\Rules\MatchOldPassword: the
// rule that checks a password against the authenticated user's current
// password. The PHP version reads Auth::user()->password and runs
// Hash::check; the Go port reads the current user from the context and runs
// passport.CheckPassword, the bcrypt check Laravel's Hash::check performs.
// A request that carries no authenticated user fails the rule: the PHP
// version would answer a null-pointer error there, and a failed rule is the
// port's counterpart.
type MatchOldPassword struct{}

// Validate answers the rule's outcome: the field's value must match the
// current user's stored password hash. A request that carries no
// authenticated user fails the rule: the PHP version reads
// Auth::user()->password and answers a null-pointer error there, and a
// failed rule is the port's counterpart (see currentUser below).
func (MatchOldPassword) Validate(ctx context.Context, field validation.Field) error {
	user, ok := currentUser(ctx)
	if !ok || !passport.CheckPassword(field.String(), user.Password) {
		return field.Fail("The :attribute is not match with old password.")
	}

	return nil
}

// currentUser answers the authenticated user, or false when the context
// carries none: the framework's current-user accessor panics without one,
// and the rule answers a failure rather than the panic.
func currentUser(ctx context.Context) (user *models.User, ok bool) {
	defer func() {
		if recover() != nil {
			user, ok = nil, false
		}
	}()

	user = models.CurrentUser(ctx)

	return user, user != nil
}

// AllowedReturnUrl is the Go port of Ulams\Auth\Rules\AllowedReturnUrl: the
// rule that accepts a return URL the tenant's ReturnUrlPolicy allows. The
// PHP version is used by every request that makes the API put a
// caller-supplied link into an e-mail (password reset, verification, account
// deletion, imported users), so a stranger cannot point the link, and the
// token in it, at another site. A value that is not a string fails the rule,
// the PHP is_string check.
type AllowedReturnUrl struct{}

// Validate answers the rule's outcome: the field's value must be a URL the
// tenant's ReturnUrlPolicy allows.
func (AllowedReturnUrl) Validate(ctx context.Context, field validation.Field) error {
	value := field.String()
	if !NewReturnUrlPolicy(ctx).IsAllowed(value) {
		return field.Fail("The return URL is not allowed for this site.")
	}

	return nil
}

// NoHtmlTags is the Go port of Ulams\Auth\Rules\NoHtmlTags: the rule that
// rejects a value carrying HTML tags. The PHP version compares the value
// with strip_tags($value); the Go port compares it with stripTags below.
type NoHtmlTags struct{}

// Validate answers the rule's outcome: the field's value must equal its own
// tag-stripped form.
func (NoHtmlTags) Validate(ctx context.Context, field validation.Field) error {
	value := field.String()
	if value != stripTags(value) {
		return field.Fail("The :attribute must not contain HTML tags.")
	}

	return nil
}

// stripTags is the Go counterpart of PHP's strip_tags: it removes everything
// between a "<" and the next ">", the HTML and PHP tags alike, and keeps an
// unterminated "<" the way strip_tags keeps an unterminated tag. The PHP
// function is a byte scanner over the same rule; the port is too (see
// port/packages/auth/deviations.md).
func stripTags(value string) string {
	var stripped strings.Builder

	for i := 0; i < len(value); {
		if value[i] == '<' {
			if end := strings.IndexByte(value[i:], '>'); end >= 0 {
				i += end + 1

				continue
			}
		}

		stripped.WriteByte(value[i])
		i++
	}

	return stripped.String()
}