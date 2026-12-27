package auth_test

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the auth package's DisarmLegacySocialPasswordsCommandTest
// (api/packages/auth/tests/Console/DisarmLegacySocialPasswordsCommandTest.php,
// six methods, the dry-run included) against the Go command harness: the
// command runs on the tenant-bound context through runAuthCommand, the Go
// counterpart of the PHP artisan call inside a tenant (commands_test.go).
// The PHP test spies on the Log facade; the framework carries no log fake,
// so the two log assertions capture the default slog logger the command's
// summary line goes through (port/packages/auth/deviations.md).

// --- the log capture ---------------------------------------------------------

// capturedLog is one record the capturing handler saw.
type capturedLog struct {
	level slog.Level
	msg   string
	attrs map[string]any
}

// capturingLogHandler collects the records logged through the default
// logger. The command writes its summary with slog.InfoContext, the Go
// counterpart of the PHP Log::info call the PHPUnit test spies on.
type capturingLogHandler struct {
	records []capturedLog
}

func (h *capturingLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *capturingLogHandler) Handle(_ context.Context, record slog.Record) error {
	captured := capturedLog{level: record.Level, msg: record.Message, attrs: map[string]any{}}
	record.Attrs(func(attr slog.Attr) bool {
		captured.attrs[attr.Key] = attr.Value.Any()
		return true
	})
	h.records = append(h.records, captured)

	return nil
}

func (h *capturingLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *capturingLogHandler) WithGroup(string) slog.Handler { return h }

// captureSlogLogs installs the capturing handler as the process's default
// logger and answers it with the restore function.
func captureSlogLogs(t *testing.T) (*capturingLogHandler, func()) {
	t.Helper()

	handler := &capturingLogHandler{}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))

	return handler, func() { slog.SetDefault(previous) }
}

// summaryLogs answers the captured auth.legacy_social_passwords records.
func (h *capturingLogHandler) summaryLogs() []capturedLog {
	var found []capturedLog
	for _, record := range h.records {
		if record.msg == "auth.legacy_social_passwords" {
			found = append(found, record)
		}
	}

	return found
}

// logAttrPair answers the two integer attributes' values. slog.Any carries
// an int as an int64, so both forms count; ok is false when either key is
// missing or carries another type.
func logAttrPair(attrs map[string]any, first, second string) (a, b int64, ok bool) {
	read := func(key string) (int64, bool) {
		switch value := attrs[key].(type) {
		case int:
			return int64(value), true
		case int64:
			return value, true
		}

		return 0, false
	}

	a, ok = read(first)
	if !ok {
		return 0, 0, false
	}

	b, ok = read(second)
	if !ok {
		return a, 0, false
	}

	return a, b, true
}

// --- ulams:auth:disarm-legacy-social-passwords --------------------------------
//
// The port of DisarmLegacySocialPasswordsCommandTest
// (api/packages/auth/tests/Console/DisarmLegacySocialPasswordsCommandTest.php).

// TestDisarmDisarmsTheLegacyPasswordOfSocialAccountsAndRevokesTheirTokens
// ports testDisarmsTheLegacyPasswordOfSocialAccountsAndRevokesTheirTokens.
func TestDisarmDisarmsTheLegacyPasswordOfSocialAccountsAndRevokesTheirTokens(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	legacy := newUserWithPassword(t, client, a, "legacy@a.test", "1", true)
	tokenID := createAccessTokenRows(t, client, a, legacy.ID)
	oldHash := legacy.Password

	logs, restore := captureSlogLogs(t)
	output := runAuthCommand(t, client, a, &auth.DisarmLegacySocialPasswordsCommand{}, "")
	restore()
	if !strings.Contains(output, "Disarmed 1 of 1 social login accounts") {
		t.Errorf("the output is %q, want it to report the disarm", output)
	}

	fresh, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return model.Find[auth.User](ctx, legacy.ID)
	})
	if err != nil {
		t.Fatalf("reading the user: %v", err)
	}

	if fresh.Password == oldHash {
		t.Error("the password did not change")
	}
	if hash.Check("1", fresh.Password) {
		t.Error("the password still verifies against \"1\"")
	}
	if fresh.Password == "" {
		t.Error("the password is empty")
	}
	if !tokenRevoked(t, client, a, tokenID) {
		t.Error("the token is not revoked")
	}

	// The PHP test spies on the Log facade: the command logs the summary
	// once, at info level, with the checked and disarmed counts.
	summary := logs.summaryLogs()
	if len(summary) != 1 {
		t.Fatalf("the command logged %d auth.legacy_social_passwords records, want one", len(summary))
	}
	if summary[0].level != slog.LevelInfo {
		t.Errorf("the summary's level = %v, want info", summary[0].level)
	}
	if checked, disarmed, ok := logAttrPair(summary[0].attrs, "checked", "disarmed"); !ok || checked != 1 || disarmed != 1 {
		t.Errorf("the summary's payload = %v, want checked=1 disarmed=1", summary[0].attrs)
	}
}

// TestDisarmLeavesRealPasswordsUntouched ports
// testUsersWithARealPasswordAreUntouched.
func TestDisarmLeavesRealPasswordsUntouched(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	social := newUserWithPassword(t, client, a, "real@a.test", "zaq1@WSX-real", true)
	local := newUserWithPassword(t, client, a, "local@a.test", "1", false) // a local account that chose "1" itself is not ours to change

	socialToken := createAccessTokenRows(t, client, a, social.ID)
	localToken := createAccessTokenRows(t, client, a, local.ID)
	socialHash := social.Password
	localHash := local.Password

	output := runAuthCommand(t, client, a, &auth.DisarmLegacySocialPasswordsCommand{}, "")
	if !strings.Contains(output, "Disarmed 0 of 1 social login accounts") {
		t.Errorf("the output is %q, want it to report no disarm", output)
	}

	freshSocial, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return model.Find[auth.User](ctx, social.ID)
	})
	if err != nil {
		t.Fatalf("reading the social user: %v", err)
	}
	freshLocal, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return model.Find[auth.User](ctx, local.ID)
	})
	if err != nil {
		t.Fatalf("reading the local user: %v", err)
	}

	if freshSocial.Password != socialHash || freshLocal.Password != localHash {
		t.Error("a password changed, want both untouched")
	}
	if tokenRevoked(t, client, a, socialToken) || tokenRevoked(t, client, a, localToken) {
		t.Error("a token was revoked, want both untouched")
	}
}

// TestDisarmRunningItAgainChangesNothing ports testRunningItAgainChangesNothing.
func TestDisarmRunningItAgainChangesNothing(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	legacy := newUserWithPassword(t, client, a, "again@a.test", "1", true)
	runAuthCommand(t, client, a, &auth.DisarmLegacySocialPasswordsCommand{}, "")

	fresh, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return model.Find[auth.User](ctx, legacy.ID)
	})
	if err != nil {
		t.Fatalf("reading the user: %v", err)
	}
	afterFirst := fresh.Password

	tokenID := createAccessTokenRows(t, client, a, legacy.ID)

	output := runAuthCommand(t, client, a, &auth.DisarmLegacySocialPasswordsCommand{}, "")
	if !strings.Contains(output, "Disarmed 0 of 1 social login accounts") {
		t.Errorf("the output is %q, want it to report no disarm", output)
	}

	freshAgain, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return model.Find[auth.User](ctx, legacy.ID)
	})
	if err != nil {
		t.Fatalf("reading the user: %v", err)
	}

	if freshAgain.Password != afterFirst {
		t.Error("the password changed on the second run")
	}
	if tokenRevoked(t, client, a, tokenID) {
		t.Error("a token issued after the first run was revoked, want it to survive the second")
	}
}

// TestDisarmSkipsAccountsWithoutPassword ports testAnAccountWithoutPasswordIsSkipped.
func TestDisarmSkipsAccountsWithoutPassword(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// The user carries no password: the column stays NULL, the PHP
	// forceFill(['password' => null]).
	var userID int64
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		email := "nopassword@a.test"
		id, err := db.Table("users").InsertGetID(ctx, db.Values{
			"name":       "No Password",
			"first_name": "No",
			"last_name":  "Password",
			"email":      email,
			"is_active":  true,
			"created_at": time.Now(),
			"updated_at": time.Now(),
		})
		userID = id
		if err != nil {
			return err
		}

		account := auth.SocialAccount{UserID: id, Provider: "google", ProviderID: "google-" + uuid.NewString()}

		return model.Create(ctx, &account)
	}); err != nil {
		t.Fatalf("creating the passwordless user: %v", err)
	}

	output := runAuthCommand(t, client, a, &auth.DisarmLegacySocialPasswordsCommand{}, "")
	if !strings.Contains(output, "Disarmed 0 of 0") {
		t.Errorf("the output is %q, want it to report no account", output)
	}

	// The password column is nullable (a social-only account carries no
	// password), so it is read as a *string: a NULL stays nil and the
	// non-pointer models.User.Password would error scanning it.
	password, err := tenancyRun2(t, client, a, func(ctx context.Context) (*string, error) {
		return db.Table("users").WhereEq("id", userID).Value[*string](ctx, "password")
	})
	if err != nil {
		t.Fatalf("reading the user: %v", err)
	}
	if password != nil {
		t.Errorf("the password is %q, want it to stay NULL", *password)
	}
}

// TestDisarmDryRunCountsAndChangesNothing ports testDryRunCountsAndChangesNothing.
func TestDisarmDryRunCountsAndChangesNothing(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	legacy := newUserWithPassword(t, client, a, "dry@a.test", "1", true)
	oldHash := legacy.Password

	logs, restore := captureSlogLogs(t)
	output := runAuthCommand(t, client, a, &auth.DisarmLegacySocialPasswordsCommand{DryRun: true}, "")
	restore()
	if !strings.Contains(output, "Would disarm 1 of 1") {
		t.Errorf("the output is %q, want it to report the dry run", output)
	}

	fresh, err := tenancyRun2(t, client, a, func(ctx context.Context) (auth.User, error) {
		return model.Find[auth.User](ctx, legacy.ID)
	})
	if err != nil {
		t.Fatalf("reading the user: %v", err)
	}
	if fresh.Password != oldHash {
		t.Error("the dry run changed the password")
	}

	// The PHP test asserts the Log facade received no info call: the dry
	// run logs no summary line.
	if summary := logs.summaryLogs(); len(summary) != 0 {
		t.Errorf("the dry run logged %d auth.legacy_social_passwords records, want none", len(summary))
	}
}

// TestDisarmOutputNamesNoUser ports testTheOutputNamesNoUser.
func TestDisarmOutputNamesNoUser(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	legacy := newUserWithPassword(t, client, a, "secret.person@example.test", "1", true)

	output := runAuthCommand(t, client, a, &auth.DisarmLegacySocialPasswordsCommand{}, "")
	if strings.Contains(output, "secret.person") {
		t.Error("the output names the user's address")
	}
	if strings.Contains(output, strconv.FormatInt(legacy.ID, 10)+"@") {
		t.Error("the output names the user's id")
	}
}