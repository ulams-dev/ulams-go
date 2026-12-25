package auth_test

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"strconv"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/notificationtest"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the auth package's password reset and e-mail verification
// endpoint tests for the four handlers (task 101314): AuthApiController@
// forgotPassword, @resetPassword, @verifyEmail and @resendEmailVerification.
// It covers the main behaviour the PHP AuthApiTest asserts for these routes —
// the forgot mail and the timing equalisation, the reset with a valid and a
// wrong token, the verification with a valid and a bad signature, the resend
// mail and its throttle — plus the two-tenant isolation test every new
// endpoint gets. The full 1:1 port of tests/API/AuthApiTest.php lands in
// task 101337.
//
// The categories and model-fields packages are not ported, so the tests fake
// them through the contracts registry (the handlerClient helper the public
// handler tests define); the registration's additional-fields step is then a
// no-op.

// sha1Of answers the sha1 hex digest the verification URL carries, the Go
// counterpart of the PHP sha1($user->getEmailForVerification()).
func sha1Of(email string) string {
	sum := sha1.Sum([]byte(email))

	return hex.EncodeToString(sum[:])
}

// setResetToken stores the password reset token on the user the way the
// CreatePasswordResetToken listener does.
func setResetToken(t *testing.T, client interface{ Context() context.Context }, tenant tenancy.Tenant, userID int64, token string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update users set password_reset_token = ? where id = ?", token, userID)

		return err
	}); err != nil {
		t.Fatalf("setting the reset token: %v", err)
	}
}

// emailVerified answers whether the user's e-mail is verified in the tenant's
// database.
func emailVerified(t *testing.T, client interface{ Context() context.Context }, tenant tenancy.Tenant, userID int64) bool {
	t.Helper()

	var verified bool
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user, err := model.Find[auth.User](ctx, userID)
		if err != nil {
			return err
		}

		verified = user.EmailVerified()

		return nil
	}); err != nil {
		t.Fatalf("reading the user back: %v", err)
	}

	return verified
}

// issueUserToken issues a personal access token for the user directly, the
// way the login flow does, so a test can authenticate the resend endpoint
// without the login's verified-e-mail check.
func issueUserToken(t *testing.T, client interface{ Context() context.Context }, tenant tenancy.Tenant, user *auth.User) string {
	t.Helper()

	var token string
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		issued, err := auth.NewAuthService().CreateTokenForUser(ctx, user, false)
		if err != nil {
			return err
		}

		token = issued.Token

		return nil
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	return token
}

// TestForgotPasswordSendsTheResetMail ports AuthApiController@forgotPassword
// for a known e-mail: the endpoint answers the PHP success envelope, the
// CreatePasswordResetToken listener stores the reset token and sends the
// ResetPassword mail.
func TestForgotPasswordSendsTheResetMail(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")
	sent := notificationtest.New(client)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/password/forgot", tenancytest.HostA, "", map[string]any{
		"email":      "alice@a.test",
		"return_url": "http://localhost:3000/password-forgot",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Password reset email sent")
	res.AssertJSONMissingPath("data")

	// The listener stored the 32-character reset token.
	var fresh auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		fresh, err = model.Query[auth.User]().Find(ctx, user.ID)

		return err
	}); err != nil {
		t.Fatalf("reading the user back: %v", err)
	}
	if fresh.PasswordResetToken == nil || len(*fresh.PasswordResetToken) != 32 {
		t.Errorf("the password reset token is %v, want a 32-character token", fresh.PasswordResetToken)
	}

	// The reset mail went out.
	sent.AssertSentTimes[auth.ResetPasswordNotification](1)
}

// TestForgotPasswordUnknownEmailAnswersTheSame ports the timing
// equalisation: an unknown e-mail answers the same success envelope (the
// service sleeps instead of dispatching), so the response does not reveal
// whether the account exists, and no mail goes out.
func TestForgotPasswordUnknownEmailAnswersTheSame(t *testing.T) {
	client := handlerClient(t, nil)
	_, _ = tenancytest.TwoTenants(t, client)
	sent := notificationtest.New(client)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/password/forgot", tenancytest.HostA, "", map[string]any{
		"email":      "unknown@a.test",
		"return_url": "http://localhost:3000/password-forgot",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Password reset email sent")

	sent.AssertNotSent[auth.ResetPasswordNotification]()
}

// TestResetPasswordWithValidToken ports AuthApiController@resetPassword for a
// valid token: the endpoint answers the success envelope, the password is
// replaced and the token cleared.
func TestResetPasswordWithValidToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")
	setResetToken(t, client, a, user.ID, "reset-token-123")

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/password/reset", tenancytest.HostA, "", map[string]any{
		"email":    "alice@a.test",
		"token":    "reset-token-123",
		"password": "zaq1@WSX",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "New password saved")
	res.AssertJSONMissingPath("data")

	var fresh auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		fresh, err = model.Query[auth.User]().Find(ctx, user.ID)

		return err
	}); err != nil {
		t.Fatalf("reading the user back: %v", err)
	}
	if !hash.Check("zaq1@WSX", fresh.Password) {
		t.Error("the stored password does not verify against the new password")
	}
	if fresh.PasswordResetToken != nil {
		t.Errorf("the password_reset_token = %q after the reset, want it cleared", *fresh.PasswordResetToken)
	}
}

// TestResetPasswordWithWrongToken ports the reset controller's error branch:
// a wrong token answers the sendError envelope with the 401 the PHP controller
// maps the AuthorizationException to.
func TestResetPasswordWithWrongToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")
	setResetToken(t, client, a, user.ID, "reset-token-123")

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/password/reset", tenancytest.HostA, "", map[string]any{
		"email":    "alice@a.test",
		"token":    "wrong-token",
		"password": "zaq1@WSX",
	}))
	res.AssertUnauthorized()
	res.AssertJSONPath("success", false)
	res.AssertJSONPath("message", "Wrong password reset token")
}

// TestVerifyEmailWithValidSignature ports AuthApiController@verifyEmail for a
// valid id/hash pair: the endpoint answers the success envelope and stamps the
// user's email_verified_at.
func TestVerifyEmailWithValidSignature(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	path := "/api/auth/email/verify/" + strconv.FormatInt(user.ID, 10) + "/" + sha1Of("alice@a.test")
	res := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Your email address was successfully verified")

	if !emailVerified(t, client, a, user.ID) {
		t.Error("the user's e-mail is not verified after the valid verify call")
	}
}

// TestVerifyEmailWithBadSignature ports the verification's guard: a hash that
// does not match the sha1 of the verification e-mail verifies nothing, yet the
// endpoint still answers the success envelope the PHP controller does.
func TestVerifyEmailWithBadSignature(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	user := createAuthUser(t, client, a, "Alice", "alice@a.test")

	path := "/api/auth/email/verify/" + strconv.FormatInt(user.ID, 10) + "/" + sha1Of("other@a.test")
	res := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	if emailVerified(t, client, a, user.ID) {
		t.Error("the user's e-mail is verified after a bad-signature verify call, want it unverified")
	}
}

// TestResendEmailVerificationQueuesTheMail ports AuthApiController@
// resendEmailVerification: an authenticated request for an unverified e-mail
// answers the success envelope and the SendEmailVerificationNotification
// listener queues the verification mail.
func TestResendEmailVerificationQueuesTheMail(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	target := createAuthUser(t, client, a, "Alice", "alice@a.test")
	token := issueUserToken(t, client, a, &target)
	sent := notificationtest.New(client)

	res := client.Do(apiRequest(http.MethodPost, "/api/auth/email/resend", tenancytest.HostA, "Bearer "+token, map[string]any{
		"email":      "alice@a.test",
		"return_url": "http://localhost:3000/email-verify",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Verification message resent if email exists in database")

	sent.AssertSentTimes[auth.VerifyEmailNotification](1)
}

// TestResendEmailVerificationThrottle ports the resend route's throttle:6,1:
// the seventh request within the minute answers 429.
func TestResendEmailVerificationThrottle(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTokenTenant(t, client, &a)
	target := createAuthUser(t, client, a, "Alice", "alice@a.test")
	token := issueUserToken(t, client, a, &target)
	_ = notificationtest.New(client)

	body := map[string]any{
		"email":      "alice@a.test",
		"return_url": "http://localhost:3000/email-verify",
	}

	for i := 1; i <= 6; i++ {
		res := client.Do(apiRequest(http.MethodPost, "/api/auth/email/resend", tenancytest.HostA, "Bearer "+token, body))
		if res.Status != http.StatusOK {
			t.Fatalf("resend request %d answered %d, want 200", i, res.Status)
		}
	}

	// The seventh request is over the 6-per-minute limit.
	over := client.Do(apiRequest(http.MethodPost, "/api/auth/email/resend", tenancytest.HostA, "Bearer "+token, body))
	over.AssertStatus(http.StatusTooManyRequests)
}

// TestTenantIsolationForPasswordHandlers proves the two-tenant isolation the
// password and verification handlers carry: the reset tokens and the
// verification states of tenant a are invisible to tenant b. The same e-mail
// address lives in both databases, each with its own reset token.
func TestTenantIsolationForPasswordHandlers(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)

	userA := createAuthUser(t, client, a, "Alice", "same@example.com")
	userB := createAuthUser(t, client, b, "Bob", "same@example.com")
	setResetToken(t, client, a, userA.ID, "token-a")
	setResetToken(t, client, b, userB.ID, "token-b")

	// The reset on tenant a with a's token succeeds.
	onA := client.Do(apiRequest(http.MethodPost, "/api/auth/password/reset", tenancytest.HostA, "", map[string]any{
		"email":    "same@example.com",
		"token":    "token-a",
		"password": "new-secret",
	}))
	onA.AssertOK()

	// The same reset on tenant b with a's token fails: b's token is token-b,
	// so a's token is invisible to b.
	onB := client.Do(apiRequest(http.MethodPost, "/api/auth/password/reset", tenancytest.HostB, "", map[string]any{
		"email":    "same@example.com",
		"token":    "token-a",
		"password": "new-secret",
	}))
	onB.AssertUnauthorized()

	// The verification on tenant a verifies a's user only.
	verifyPath := "/api/auth/email/verify/" + strconv.FormatInt(userA.ID, 10) + "/" + sha1Of("same@example.com")
	verified := client.Do(apiRequest(http.MethodGet, verifyPath, tenancytest.HostA, "", nil))
	verified.AssertOK()

	if !emailVerified(t, client, a, userA.ID) {
		t.Error("tenant a's user is not verified after the verify call")
	}
	if emailVerified(t, client, b, userB.ID) {
		t.Error("tenant b's user is verified, want it unverified: a's verification is invisible to b")
	}
}