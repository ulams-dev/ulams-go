package auth

import (
	"context"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/core"
)

// This file ports Ulams\Auth\Notifications\ResetPassword
// (api/packages/auth/src/Notifications/ResetPassword.php), the mail
// notification the CreatePasswordResetToken listener (task 101308) sends
// when a password reset is requested. The PHP notification extends
// Illuminate's ResetPassword and overrides the reset URL; the Go port is a
// notification.Notification whose Messages method builds the mail message.
// See port/packages/auth/deviations.md.

// ResetPasswordURL builds the reset URL the PHP ResetPassword notification's
// resetUrl answers: the return URL with ?email=…&token=… appended when the
// event carries one, the front's password reset page otherwise. The PHP
// fallback builds url(route('password.reset', …)) — the API route's URL;
// the Go port builds the front's /reset-password page, the page the front
// actually renders (see port/packages/auth/deviations.md).
func ResetPasswordURL(ctx context.Context, returnUrl, email, token string) string {
	if returnUrl != "" {
		return returnUrl + "?email=" + email + "&token=" + token
	}

	return core.ConfigFrom(ctx).Security.FrontendURL + "/reset-password?email=" + email + "&token=" + token
}

// ResetPasswordNotification is the Go port of
// Ulams\Auth\Notifications\ResetPassword: the mail notification carrying the
// password reset link. The framework calls Messages once per recipient
// before sending anything and gives it no context, so the reset URL is
// built before the send — ResetPasswordURL builds it from the event's
// return URL or the front's password reset page — and the notification
// carries it (see port/packages/auth/deviations.md).
type ResetPasswordNotification struct {
	// Token is the password reset token the mail's link carries.
	Token string
	// ResetURL is the URL the mail's link points at, built with
	// ResetPasswordURL before the send.
	ResetURL string
}

// Messages builds the notification's mail message for the user: the
// "Reset Password" mail whose body carries the reset URL. The PHP
// notification renders Laravel's default markdown mail; the Go port carries
// the reset URL as plain text, the port having no markdown views (see
// port/packages/auth/deviations.md).
func (n ResetPasswordNotification) Messages(user *User) (notification.Messages, error) {
	return notification.Messages{
		Mail: mail.Message{
			Subject: "Reset Password",
			Text: "You are receiving this email because we received a password reset request for your account.\n\n" +
				n.ResetURL + "\n\n" +
				"If you did not request a password reset, no further action is required.",
		},
	}, nil
}

// VerifyEmailNotification is the Go port of the mail Laravel's
// Illuminate\Auth\Notifications\VerifyEmail sends: the SendEmailVerificationNotification
// listener (listeners.go) queues it when an account registers unverified.
// The PHP notification renders Laravel's default markdown mail with a
// temporarily signed verification URL; the Go port carries the verification
// URL as plain text, built with VerifyEmailURL before the send (the
// framework calls Messages without a context), and the mail text mirrors
// Laravel's VerifyEmail mail (see port/packages/auth/deviations.md).
type VerifyEmailNotification struct {
	// VerifyURL is the URL the mail's verification link points at, built
	// with VerifyEmailURL before the send.
	VerifyURL string
}

// Messages builds the notification's mail message for the user: the
// "Please verify your email address" mail whose body carries the
// verification URL.
func (n VerifyEmailNotification) Messages(user *User) (notification.Messages, error) {
	return notification.Messages{
		Mail: mail.Message{
			Subject: "Please verify your email address",
			Text: "Thanks for signing up! Before getting started, could you verify your email address by clicking on the link below?\n\n" +
				n.VerifyURL + "\n\n" +
				"If you did not create an account, no further action is required.",
		},
	}, nil
}