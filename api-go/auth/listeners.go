package auth

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/notification"

	"app/core"
	"app/models"
	"app/passport"
)

// This file ports the auth package's listeners
// (api/packages/auth/src/Listeners) and the model-event bridges that dispatch
// the AccountDeleted and AccountBlocked events the PHP User model's boot
// hooks fire (api/packages/auth/src/Models/User.php boot). The PHP
// EventServiceProvider maps AccountRegistered to
// SendEmailVerificationNotification, ForgotPassword to
// CreatePasswordResetToken, AccountBlocked to RevokeUserTokens and
// AccountDeleted to RevokeUserTokens, EmailAnonymisation,
// RemoveUserSocialAccounts and MaskUserData.
//
// The durable/in-process classification (port/LARAVEL-GO-NOTES.md §7,
// recorded in port/packages/auth/deviations.md):
//
//   - SendEmailVerificationNotification — durable (ListenQueued): it sends
//     mail to an external service.
//   - CreatePasswordResetToken — durable (ListenQueued): it sends mail.
//   - RevokeUserTokens — in-process (Listen): fast DB updates whose loss
//     only costs a stale session.
//   - EmailAnonymisation — in-process (Listen): one DB write.
//   - RemoveUserSocialAccounts — in-process (Listen): one DB delete.
//   - MaskUserData — in-process (Listen): recomputable masking, no external
//     effect.
//
// The model-event bridges (model.Deleted and model.Updated dispatching
// AccountDeleted and AccountBlocked) are in-process too.

// authListeners is the package's listener list; Package.Register installs it
// with app.Listeners.
func init() {
	authListeners = []laravel.Listener{
		// The model-event bridges, the Go port of the PHP User model's
		// boot hooks: deleting dispatches AccountDeleted, updated
		// dispatches AccountBlocked when is_active turns false. The
		// users table soft-deletes, and the framework's soft delete
		// writes deleted_at through an update, so the soft-delete
		// transition arrives as a model.Updated event too.
		laravel.Listen(DispatchAccountDeleted),
		laravel.Listen(DispatchUserSoftDeleted),
		laravel.Listen(DispatchAccountBlocked),

		// The durable mail listeners: queued, so a mail provider outage
		// retries instead of losing the mail.
		laravel.ListenQueued(SendEmailVerificationNotification),
		laravel.ListenQueued(CreatePasswordResetToken),

		// The in-process AccountDeleted and AccountBlocked listeners.
		laravel.Listen(RevokeUserTokens),
		laravel.Listen(RevokeUserTokensOnDelete),
		laravel.Listen(EmailAnonymisation),
		laravel.Listen(RemoveUserSocialAccounts),
		laravel.Listen(MaskUserData),
	}
}

// --- the static on/off switches ---------------------------------------------
//
// The PHP listeners carry a static callable switch
// (SendEmailVerificationNotification::$runEventEmailVerification,
// CreatePasswordResetToken::$runEventForgotPassword) that the templates-email
// package sets to take the listeners over; unset, the listeners run. The Go
// port carries the same switches as package-level function values.

var runEventEmailVerification func() bool

// SetRunEventEmailVerification sets the switch the PHP
// SendEmailVerificationNotification::setRunEventEmailVerification carries:
// when set, the listener runs only while it answers true.
func SetRunEventEmailVerification(run func() bool) {
	runEventEmailVerification = run
}

// RunEventEmailVerification answers the switch, the PHP
// SendEmailVerificationNotification::getRunEventEmailVerification.
func RunEventEmailVerification() func() bool {
	return runEventEmailVerification
}

// emailVerificationRuns answers whether the SendEmailVerificationNotification
// listener runs: yes when no switch is set, otherwise the switch's answer.
func emailVerificationRuns() bool {
	return runEventEmailVerification == nil || runEventEmailVerification()
}

var runEventForgotPassword func() bool

// SetRunEventForgotPassword sets the switch the PHP
// CreatePasswordResetToken::setRunEventForgotPassword carries.
func SetRunEventForgotPassword(run func() bool) {
	runEventForgotPassword = run
}

// RunEventForgotPassword answers the switch, the PHP
// CreatePasswordResetToken::getRunEventForgotPassword.
func RunEventForgotPassword() func() bool {
	return runEventForgotPassword
}

// forgotPasswordRuns answers whether the CreatePasswordResetToken listener
// runs: yes when no switch is set, otherwise the switch's answer.
func forgotPasswordRuns() bool {
	return runEventForgotPassword == nil || runEventForgotPassword()
}

// --- the model-event bridges -------------------------------------------------

// DispatchAccountDeleted bridges the framework's model.Deleted event to the
// AccountDeleted event, the Go port of the PHP User model's
// static::deleting(fn () => event(new AccountDeleted($user))) hook. The
// AccountDeleted listeners (RevokeUserTokens, EmailAnonymisation,
// RemoveUserSocialAccounts, MaskUserData) hang off the event, the way the
// PHP EventServiceProvider wires them.
func DispatchAccountDeleted(ctx context.Context, e model.Deleted[User]) error {
	event.Dispatch(ctx, AccountDeleted{User: e.Model.User})

	return nil
}

// DispatchUserSoftDeleted bridges the soft-delete transition to the
// AccountDeleted event: the PHP users table soft-deletes
// (Ulams\Core\Models\User uses Eloquent's SoftDeletes trait) and Eloquent
// fires its deleting/deleted hooks on a soft delete too, so the PHP
// AccountDeleted dispatch runs on every user deletion. The framework's
// compat.SoftDelete writes deleted_at through an update, so the transition
// arrives as a model.Updated event carrying the deleted_at change; the
// listeners run after the row holds its deleted_at, the way the PHP
// listeners run after the soft delete.
func DispatchUserSoftDeleted(ctx context.Context, e model.Updated[User]) error {
	change, ok := e.Changed("deleted_at")
	if !ok || change.New == nil {
		return nil // not a deletion (a restore clears the column)
	}

	event.Dispatch(ctx, AccountDeleted{User: e.Model.User})

	return nil
}

// DispatchAccountBlocked bridges the framework's model.Updated event to the
// AccountBlocked event, the Go port of the PHP User model's
// static::updated hook: it dispatches when is_active changed and the new
// value is false.
func DispatchAccountBlocked(ctx context.Context, e model.Updated[User]) error {
	change, ok := e.Changed("is_active")
	if !ok {
		return nil
	}

	newActive, _ := change.New.(bool)
	if newActive {
		return nil
	}

	event.Dispatch(ctx, AccountBlocked{User: e.Model.User})

	return nil
}

// --- the durable mail listeners ----------------------------------------------

// sendEmailVerificationJob is the queued job the
// SendEmailVerificationNotification listener pushes: the durable counterpart
// of the PHP listener's synchronous mail send (LARAVEL-GO-NOTES.md §7). It
// carries the user id and email the work needs, the way the framework's
// queued listeners copy their event's values.
type sendEmailVerificationJob struct {
	UserID int64
	Email  string
	// Name carries the user's display name so the notifiable the mail
	// channel addresses matches the user it was sent to: the PHP listener
	// notifies the full Eloquent user, whose mail address carries the name
	// (Ulams\Core\Models\User::getEmailForVerification and the mail
	// channel's recipient). See port/packages/auth/deviations.md.
	Name string

	// Skip marks the events the PHP listener's guards exclude — an
	// already verified user or one without an email; the framework skips
	// pushing the job when ShouldQueue answers false.
	Skip bool
}

// ShouldQueue answers whether the job pushes: false for the events the PHP
// listener's guards exclude (the user verifies already or carries no email).
func (j sendEmailVerificationJob) ShouldQueue() bool { return !j.Skip }

// Handle sends the verification mail. The static on/off switch
// (SetRunEventEmailVerification) gates the send here, the way the PHP
// listener's handle checks it at run time.
func (j sendEmailVerificationJob) Handle(ctx context.Context) error {
	if !emailVerificationRuns() {
		return nil
	}

	email := j.Email
	notify := User{User: models.User{ID: j.UserID, Email: &email, Name: j.Name}}

	return notification.Send(ctx, VerifyEmailNotification{
		VerifyURL: VerifyEmailURL(ctx, j.UserID, email),
	}, &notify)
}

// SendEmailVerificationNotification is the Go port of
// Ulams\Auth\Listeners\SendEmailVerificationNotification
// (api/packages/auth/src/Listeners/SendEmailVerificationNotification.php):
// when the account registered and its email is not verified yet, it sends
// the verification mail. The PHP listener sends Laravel's VerifyEmail
// notification synchronously; the Go port queues it (durable, per
// LARAVEL-GO-NOTES.md §7) and builds the verification URL the way the front
// expects it — the front's verify-email page reads id and hash from the
// query and the API verifies sha1 of the verification email (the PHP
// AuthApiController::verifyEmail). See port/packages/auth/deviations.md.
func SendEmailVerificationNotification(e AccountRegistered) sendEmailVerificationJob {
	job := sendEmailVerificationJob{UserID: e.User.ID, Name: e.User.Name}
	if e.User.Email != nil {
		job.Email = *e.User.Email
	}

	// The PHP guards: the user must verify and must not be verified yet.
	job.Skip = e.User.EmailVerifiedAt != nil || job.Email == ""

	return job
}

// VerifyEmailURL builds the verification URL the SendEmailVerificationNotification
// listener mails: the front's verify-email page with the user id and the
// sha1 hash of the verification email, the pair the API's verify endpoint
// checks (the PHP verifyEmail controller compares the hash with
// sha1($user->getEmailForVerification())).
func VerifyEmailURL(ctx context.Context, userID int64, email string) string {
	sum := sha1.Sum([]byte(email))

	return core.ConfigFrom(ctx).Security.FrontendURL +
		"/verify-email?id=" + strconv.FormatInt(userID, 10) +
		"&hash=" + hex.EncodeToString(sum[:])
}

// createPasswordResetTokenJob is the queued job the CreatePasswordResetToken
// listener pushes: the durable counterpart of the PHP listener's synchronous
// token write and mail send (LARAVEL-GO-NOTES.md §7). It carries the user id,
// email and return URL the work needs, the way the framework's queued
// listeners copy their event's values.
type createPasswordResetTokenJob struct {
	UserID    int64
	Email     string
	ReturnURL string
	// Name carries the user's display name so the notifiable the mail
	// channel addresses matches the user it was sent to: the PHP listener
	// notifies the full Eloquent user, whose mail address carries the name
	// (the mail channel routes to User::MailAddress, which carries the
	// name). See port/packages/auth/deviations.md.
	Name string
}

// Handle stores the random password reset token on the user and sends the
// ResetPassword mail. The static on/off switch (SetRunEventForgotPassword)
// gates the work here, the way the PHP listener's handle checks it at run
// time.
func (j createPasswordResetTokenJob) Handle(ctx context.Context) error {
	if !forgotPasswordRuns() {
		return nil
	}

	token := randomAlphanumeric(32)

	repo := NewUserRepository()
	if _, err := repo.Update(ctx, map[string]any{"password_reset_token": token}, j.UserID); err != nil {
		return err
	}

	email := j.Email
	notify := User{User: models.User{ID: j.UserID, Email: &email, Name: j.Name}}

	return notification.Send(ctx, ResetPasswordNotification{
		Token:    token,
		ResetURL: ResetPasswordURL(ctx, j.ReturnURL, email, token),
	}, &notify)
}

// CreatePasswordResetToken is the Go port of
// Ulams\Auth\Listeners\CreatePasswordResetToken
// (api/packages/auth/src/Listeners/CreatePasswordResetToken.php): when a
// password reset is requested, it stores a random 32-character
// password_reset_token on the user and notifies them with the ResetPassword
// mail. The PHP listener stores the token and notifies synchronously; the
// Go port queues it (durable, per LARAVEL-GO-NOTES.md §7).
func CreatePasswordResetToken(e ForgotPasswordEvent) createPasswordResetTokenJob {
	job := createPasswordResetTokenJob{UserID: e.User.ID, ReturnURL: e.ReturnURL, Name: e.User.Name}
	if e.User.Email != nil {
		job.Email = *e.User.Email
	}

	return job
}

// --- the in-process listeners -------------------------------------------------

// RevokeUserTokens is the Go port of
// Ulams\Auth\Listeners\RevokeUserTokens
// (api/packages/auth/src/Listeners/RevokeUserTokens.php), the listener the
// AccountBlocked event runs: a blocked user stops being signed in
// everywhere — every Passport access and refresh token is revoked and a
// device login approved but not yet collected is cleared.
func RevokeUserTokens(ctx context.Context, e AccountBlocked) error {
	return revokeUserTokens(ctx, e.User)
}

// RevokeUserTokensOnDelete is the Go port of the same listener on the
// AccountDeleted event: the PHP EventServiceProvider maps both events to
// RevokeUserTokens; the Go port registers one function per event type.
func RevokeUserTokensOnDelete(ctx context.Context, e AccountDeleted) error {
	return revokeUserTokens(ctx, e.User)
}

// revokeUserTokens revokes the user's Passport tokens and clears their
// uncollected device authorization, the body of the PHP listener's handle.
func revokeUserTokens(ctx context.Context, user models.User) error {
	tokenIDs, err := model.Query[passport.AccessToken]().
		WhereEq("user_id", user.ID).
		Pluck[string](ctx, "id")
	if err != nil {
		return err
	}

	if len(tokenIDs) > 0 {
		if _, err := model.Query[passport.AccessToken]().
			WhereIn("id", tokenIDs).
			Update(ctx, db.Values{"revoked": true}); err != nil {
			return err
		}

		if _, err := db.Table("oauth_refresh_tokens").
			WhereIn("access_token_id", tokenIDs).
			Update(ctx, db.Values{"revoked": true}); err != nil {
			return err
		}
	}

	// A device login approved but not yet collected loses its token and
	// expires; the PHP runs this update unconditionally.
	_, err = db.Table("device_authorizations").
		WhereEq("user_id", user.ID).
		WhereNotNull("access_token_encrypted").
		Update(ctx, db.Values{"access_token_encrypted": nil, "status": DeviceAuthorizationExpired})

	return err
}

// EmailAnonymisation is the Go port of
// Ulams\Auth\Listeners\EmailAnonymisation
// (api/packages/auth/src/Listeners/EmailAnonymisation.php): the deleted
// account's email is anonymised through UserService::anonymiseEmail.
func EmailAnonymisation(ctx context.Context, e AccountDeleted) error {
	user := e.User

	return NewUserService().AnonymiseEmail(ctx, &User{User: user})
}

// RemoveUserSocialAccounts is the Go port of
// Ulams\Auth\Listeners\RemoveUserSocialAccounts
// (api/packages/auth/src/Listeners/RemoveUserSocialAccounts.php): the
// deleted account's social_accounts rows go with it.
func RemoveUserSocialAccounts(ctx context.Context, e AccountDeleted) error {
	_, err := model.Query[SocialAccount]().
		WhereEq("user_id", e.User.ID).
		Delete(ctx)

	return err
}

// MaskUserData is the Go port of
// Ulams\Auth\Listeners\MaskUserData
// (api/packages/auth/src/Listeners/MaskUserData.php): the deleted account's
// personal columns are replaced with random values, the GDPR-style
// anonymisation. The PHP listener fills every non-guarded, non-skipped
// column of the users table through Faker; the Go port masks the columns the
// User model maps, with the hand-rolled per-column generators of
// maskGenerators (the fakerphp choice is recorded in port/DEPENDENCIES.md).
// Columns the PHP skips — the timestamps, email_verified_at, gender,
// delete_user_token, current_timezone and password — stay, and the id is
// guarded. Empty values stay empty, the PHP empty() guard. See
// port/packages/auth/deviations.md.
func MaskUserData(ctx context.Context, e AccountDeleted) error {
	user := e.User

	values := db.Values{}
	maskString(&values, "name", user.Name)
	maskOptionalString(&values, "email", user.Email, maskSafeEmail)
	maskString(&values, "first_name", user.FirstName)
	maskString(&values, "last_name", user.LastName)
	maskOptionalString(&values, "phone", user.Phone, maskPhoneNumber)
	maskOptionalString(&values, "remember_token", user.RememberToken, maskWord)
	maskOptionalString(&values, "path_avatar", user.PathAvatar, maskWord)
	maskOptionalInt(&values, "age", user.Age, maskAge)
	maskOptionalString(&values, "country", user.Country, maskCountry)
	maskOptionalString(&values, "city", user.City, maskCity)
	maskOptionalString(&values, "street", user.Street, maskStreet)
	maskOptionalString(&values, "postcode", user.Postcode, maskPostcode)
	maskBool(&values, "is_active", user.IsActive)
	maskBool(&values, "onboarding_completed", user.OnboardingCompleted)

	if len(values) == 0 {
		return nil
	}

	_, err := model.Query[User]().WhereEq("id", user.ID).Update(ctx, values)

	return err
}

// maskString masks a non-empty string column with the default generator.
func maskString(values *db.Values, column, value string) {
	if value == "" || value == "0" { // the PHP empty() guard
		return
	}

	(*values)[column] = maskWord()
}

// maskOptionalString masks a non-empty optional string column.
func maskOptionalString(values *db.Values, column string, value *string, generate func() string) {
	if value == nil || *value == "" || *value == "0" {
		return
	}

	(*values)[column] = generate()
}

// maskOptionalInt masks a non-empty optional integer column.
func maskOptionalInt(values *db.Values, column string, value *int64, generate func() int64) {
	if value == nil || *value == 0 {
		return
	}

	(*values)[column] = generate()
}

// maskBool masks a boolean column with a random boolean. The PHP assigns a
// Faker word to every column it masks, boolean columns included — a value
// Postgres only accepts when the word happens to be a boolean literal; the
// Go port assigns a type-appropriate random boolean instead (see
// port/packages/auth/deviations.md).
func maskBool(values *db.Values, column string, value bool) {
	if !value { // the PHP empty() guard: false stays false
		return
	}

	(*values)[column] = rand.IntN(2) == 0
}

// --- the hand-rolled faker equivalents ----------------------------------------
//
// The PHP MaskUserData fills its columns through fakerphp/faker. The Go port
// hand-rolls the per-column generators with the standard library; the choice
// is recorded in port/DEPENDENCIES.md. The values are random and carry a
// random suffix, standing in for the PHP faker->unique() uniqueness.

var maskWords = []string{
	"amber", "bridge", "candle", "dapple", "ember", "falcon", "garden",
	"harbor", "ivory", "jungle", "kettle", "lumen", "meadow", "nectar",
	"oracle", "pepper", "quartz", "ribbon", "saddle", "timber", "velvet",
	"willow", "xenon", "yonder", "zephyr",
}

var maskFirstNames = []string{
	"Ada", "Bogumil", "Celina", "Dariusz", "Ewa", "Filip", "Gracja",
	"Hanna", "Igor", "Jadwiga", "Kacper", "Lucja", "Marek", "Nina",
	"Oskar", "Patrycja", "Radoslaw", "Sylwia", "Tomasz", "Urszula",
}

var maskLastNames = []string{
	"Adamczyk", "Bakalarz", "Cichocki", "Dabrowski", "Ekspert",
	"Faronel", "Gornicki", "Hercog", "Iwanski", "Jankowski",
	"Kowalski", "Lisowski", "Mazur", "Nowak", "Ostrowski",
}

var maskCountries = []string{
	"Poland", "Germany", "Austria", "Belgium", "Czechia", "Denmark",
	"Spain", "Finland", "France", "Netherlands", "Norway", "Sweden",
	"Switzerland", "United Kingdom",
}

var maskCities = []string{
	"Amsterdam", "Berlin", "Brussels", "Copenhagen", "Helsinki",
	"Lisbon", "London", "Madrid", "Oslo", "Paris", "Prague", "Stockholm",
	"Vienna", "Warsaw", "Zurich",
}

var maskStreets = []string{
	"Bagatela", "Dluga", "Freta", "Goldwyna", "Haniewicza", "Krupowki",
	"Lipowa", "Marszalkowska", "Nowowiejska", "Odrzanskiego",
}

// randomSuffix answers a short random suffix that keeps the generated values
// distinct, standing in for the PHP faker->unique().
func randomSuffix() string {
	return strconv.FormatInt(rand.Int64N(1 << 40), 36)
}

// maskWord answers a random word, the PHP faker->unique()->word.
func maskWord() string {
	return maskWords[rand.IntN(len(maskWords))] + "-" + randomSuffix()
}

// maskSafeEmail answers a random email, the PHP faker->unique()->safeEmail.
func maskSafeEmail() string {
	return maskWord() + "@" + maskWord() + ".test"
}

// maskAge answers a random age between 18 and 99, the PHP
// faker->numberBetween(18, 99).
func maskAge() int64 {
	return int64(18 + rand.IntN(82))
}

// maskPoints answers a random number between 0 and 1000, the PHP
// faker->numberBetween(0, 1000). The users table carries the points column
// only once the courses package's migration lands; the generator is ready
// for it (see port/packages/auth/deviations.md).
func maskPoints() int64 {
	return rand.Int64N(1001)
}

// maskPhoneNumber answers a random phone number, the PHP
// faker->phoneNumber.
func maskPhoneNumber() string {
	var b strings.Builder

	b.WriteByte('+')
	for i := 0; i < 11; i++ {
		if i == 1 || i == 4 || i == 7 {
			b.WriteByte('-')
		}

		b.WriteByte(byte('0' + rand.IntN(10)))
	}

	return b.String()
}

// maskCountry answers a random country name, the PHP faker->country.
func maskCountry() string {
	return maskCountries[rand.IntN(len(maskCountries))]
}

// maskCity answers a random city name, the PHP faker->city.
func maskCity() string {
	return maskCities[rand.IntN(len(maskCities))]
}

// maskStreet answers a random street address, the PHP
// faker->streetAddress.
func maskStreet() string {
	return strconv.Itoa(1 + rand.IntN(120)) + " " + maskStreets[rand.IntN(len(maskStreets))]
}

// maskPostcode answers a random postcode, the PHP faker->postcode.
func maskPostcode() string {
	return fmt.Sprintf("%02d-%03d", rand.IntN(100), rand.IntN(1000))
}

