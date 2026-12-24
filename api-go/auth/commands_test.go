package auth_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the auth package's console command tests: the
// DisarmLegacySocialPasswordsCommandTest suite (six methods, the dry-run
// included) and the prune, seeder, export and admin-creator commands. The
// commands run on tenant-bound contexts through runAuthCommand, the Go
// counterpart of the PHP artisan call inside a tenant.

// --- helpers ---------------------------------------------------------------

// runAuthCommand runs the command on tenant's database and answers its
// combined output.
func runAuthCommand(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, cmd laravel.Command, stdin string) string {
	t.Helper()

	var stdout, stderr bytes.Buffer
	con := console.New(strings.NewReader(stdin), &stdout, &stderr)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return cmd.Run(ctx, con)
	}); err != nil {
		t.Fatalf("running %s: %v\n%s", cmd.Name(), err, stderr.String())
	}

	return stdout.String() + "\n" + stderr.String()
}

// newUserWithPassword creates a user with the hashed password and, when
// social, a linked social account, and answers it.
func newUserWithPassword(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, email, password string, social bool) auth.User {
	t.Helper()

	user := newListenerUser(t, client, tenant, email, password)
	if social {
		createSocialAccount(t, client, tenant, user.ID)
	}

	return user
}

// tokenRevoked answers whether the access token row is revoked.
func tokenRevoked(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, tokenID string) bool {
	t.Helper()

	var revoked bool
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		revoked, err = db.Table("oauth_access_tokens").WhereEq("id", tokenID).Value[bool](ctx, "revoked")

		return err
	}); err != nil {
		t.Fatalf("reading the token: %v", err)
	}

	return revoked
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

	output := runAuthCommand(t, client, a, &auth.DisarmLegacySocialPasswordsCommand{}, "")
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

	output := runAuthCommand(t, client, a, &auth.DisarmLegacySocialPasswordsCommand{DryRun: true}, "")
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

// --- ulams:auth:prune-agent-audit ----------------------------------------------

// TestPruneAgentAuditDeletesOldRows proves the prune: the audit rows older
// than the retention period and the usage rows older than the usage window
// plus the margin go, the recent rows stay.
func TestPruneAgentAuditDeletesOldRows(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := time.Now()
	old := now.AddDate(0, 0, -400)
	recent := now.AddDate(0, 0, -5)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := db.Table("agent_audit_log").Insert(ctx,
			db.Values{"method": "GET", "path": "/api/old", "status": 200, "created_at": old},
			db.Values{"method": "GET", "path": "/api/new", "status": 200, "created_at": recent},
		); err != nil {
			return err
		}

		// The usage rows' token_id carries a foreign key to
		// oauth_access_tokens, so the two tokens the usage rows point at
		// exist first.
		if err := db.Table("oauth_access_tokens").Insert(ctx,
			db.Values{"id": "old-token", "client_id": uuid.NewString(), "revoked": false, "created_at": old, "updated_at": old},
			db.Values{"id": "new-token", "client_id": uuid.NewString(), "revoked": false, "created_at": recent, "updated_at": recent},
		); err != nil {
			return err
		}

		return db.Table("api_token_usage_daily").Insert(ctx,
			db.Values{"token_id": "old-token", "day": old.Format("2006-01-02"), "requests": 1, "created_at": old, "updated_at": old},
			db.Values{"token_id": "new-token", "day": recent.Format("2006-01-02"), "requests": 1, "created_at": recent, "updated_at": recent},
		)
	}); err != nil {
		t.Fatalf("seeding the audit rows: %v", err)
	}

	output := runAuthCommand(t, client, a, &auth.PruneAgentAuditCommand{Days: 30}, "")
	if !strings.Contains(output, "Deleted 1 audit rows older than 30 days.") {
		t.Errorf("the output is %q, want it to report the audit prune", output)
	}
	if !strings.Contains(output, "Deleted 1 daily usage rows older than 97 days.") {
		t.Errorf("the output is %q, want it to report the usage prune", output)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		oldCount, err := db.Table("agent_audit_log").WhereEq("path", "/api/old").Count(ctx)
		if err != nil {
			return err
		}
		if oldCount != 0 {
			t.Error("the old audit row survived")
		}

		newCount, err := db.Table("agent_audit_log").WhereEq("path", "/api/new").Count(ctx)
		if err != nil {
			return err
		}
		if newCount != 1 {
			t.Error("the recent audit row did not survive")
		}

		usageOld, err := db.Table("api_token_usage_daily").WhereEq("token_id", "old-token").Count(ctx)
		if err != nil {
			return err
		}
		if usageOld != 0 {
			t.Error("the old usage row survived")
		}

		usageNew, err := db.Table("api_token_usage_daily").WhereEq("token_id", "new-token").Count(ctx)
		if err != nil {
			return err
		}
		if usageNew != 1 {
			t.Error("the recent usage row did not survive")
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the pruned rows: %v", err)
	}
}

// --- ulams:auth:prune-device-authorizations ------------------------------------

// TestPruneDeviceAuthorizations proves the prune: the approved-but-uncollected
// authorizations are revoked, the expired pending ones expire and the rows
// expired for over a day are deleted.
func TestPruneDeviceAuthorizations(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := time.Now()

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return db.Table("device_authorizations").Insert(ctx,
			db.Values{
				"device_code_hash": "approved-code", "user_code_hash": "approved-user",
				"client_name": "cli", "status": auth.DeviceAuthorizationApproved,
				"requested_scopes": db.JSON[[]string]{V: []string{"users:read"}},
				"token_id": "token-1", "expires_at": now.Add(-2 * time.Hour),
				"created_at": now, "updated_at": now,
			},
			db.Values{
				"device_code_hash": "pending-code", "user_code_hash": "pending-user",
				"client_name": "cli", "status": auth.DeviceAuthorizationPending,
				"requested_scopes": db.JSON[[]string]{V: []string{"users:read"}},
				"token_id": nil, "expires_at": now.Add(-2 * time.Hour),
				"created_at": now, "updated_at": now,
			},
			db.Values{
				"device_code_hash": "old-code", "user_code_hash": "old-user",
				"client_name": "cli", "status": auth.DeviceAuthorizationPending,
				"requested_scopes": db.JSON[[]string]{V: []string{"users:read"}},
				"token_id": nil, "expires_at": now.AddDate(0, 0, -2),
				"created_at": now.AddDate(0, 0, -3), "updated_at": now.AddDate(0, 0, -3),
			},
		)
	}); err != nil {
		t.Fatalf("seeding the device authorizations: %v", err)
	}

	output := runAuthCommand(t, client, a, &auth.PruneDeviceAuthorizationsCommand{}, "")
	if !strings.Contains(output, "Revoked 1 uncollected tokens, deleted 1 requests.") {
		t.Errorf("the output is %q, want it to report the prune", output)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		oldCount, err := db.Table("device_authorizations").WhereEq("device_code_hash", "old-code").Count(ctx)
		if err != nil {
			return err
		}
		if oldCount != 0 {
			t.Error("the row expired for over a day survived")
		}

		pendingStatus, err := db.Table("device_authorizations").WhereEq("device_code_hash", "pending-code").Value[string](ctx, "status")
		if err != nil {
			return err
		}
		if pendingStatus != auth.DeviceAuthorizationExpired {
			t.Errorf("the pending row's status is %q, want it expired", pendingStatus)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the pruned authorizations: %v", err)
	}
}

// --- ulams:auth:prune-login-handoff --------------------------------------------

// TestPruneLoginHandoff proves the prune: the states and codes that expired
// more than a day ago are deleted, the recent ones stay.
func TestPruneLoginHandoff(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	now := time.Now()

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := db.Table("login_handoff_states").Insert(ctx,
			db.Values{
				"state_hash": "old-state", "protocol": "oidc", "provider": "google",
				"host": "a.test", "return_to": "/", "challenge": "c1",
				"expires_at": now.AddDate(0, 0, -2),
				"created_at": now.AddDate(0, 0, -3), "updated_at": now.AddDate(0, 0, -3),
			},
			db.Values{
				"state_hash": "new-state", "protocol": "oidc", "provider": "google",
				"host": "a.test", "return_to": "/", "challenge": "c2",
				"expires_at": now.Add(time.Hour),
				"created_at": now, "updated_at": now,
			},
		); err != nil {
			return err
		}

		return db.Table("login_handoff_codes").Insert(ctx,
			db.Values{
				"code_hash": "old-code", "kind": auth.LoginHandoffKindLogin,
				"host": "a.test", "challenge": "c3",
				"expires_at": now.AddDate(0, 0, -2),
				"created_at": now.AddDate(0, 0, -3), "updated_at": now.AddDate(0, 0, -3),
			},
			db.Values{
				"code_hash": "new-code", "kind": auth.LoginHandoffKindLogin,
				"host": "a.test", "challenge": "c4",
				"expires_at": now.Add(time.Hour),
				"created_at": now, "updated_at": now,
			},
		)
	}); err != nil {
		t.Fatalf("seeding the handoff rows: %v", err)
	}

	output := runAuthCommand(t, client, a, &auth.PruneLoginHandoffCommand{}, "")
	if !strings.Contains(output, "Deleted 2 expired login states and codes.") {
		t.Errorf("the output is %q, want it to report the prune", output)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		oldStates, err := db.Table("login_handoff_states").WhereEq("state_hash", "old-state").Count(ctx)
		if err != nil {
			return err
		}
		newStates, err := db.Table("login_handoff_states").WhereEq("state_hash", "new-state").Count(ctx)
		if err != nil {
			return err
		}
		oldCodes, err := db.Table("login_handoff_codes").WhereEq("code_hash", "old-code").Count(ctx)
		if err != nil {
			return err
		}
		newCodes, err := db.Table("login_handoff_codes").WhereEq("code_hash", "new-code").Count(ctx)
		if err != nil {
			return err
		}

		if oldStates != 0 || oldCodes != 0 {
			t.Error("an expired row survived")
		}
		if newStates != 1 || newCodes != 1 {
			t.Error("a recent row did not survive")
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the pruned handoff rows: %v", err)
	}
}

// --- the seeders ----------------------------------------------------------------

// TestAuthPermissionSeederGrantsAndIsIdempotent proves the seeder: the three
// roles and the 28 permissions exist, the admin holds 27 permissions, the
// tutor 9 and the student 7, and running it twice changes nothing.
func TestAuthPermissionSeederGrantsAndIsIdempotent(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return auth.SeedAuthPermissions(ctx)
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}

	counts := func(ctx context.Context) (roles, perms, adminGrants, tutorGrants, studentGrants int, err error) {
		roles, err = db.Table("roles").WhereEq("guard_name", permissions.Guard).Count(ctx)
		if err != nil {
			return
		}

		perms, err = db.Table("permissions").WhereEq("guard_name", permissions.Guard).Count(ctx)
		if err != nil {
			return
		}

		countFor := func(role string) (int, error) {
			roleID, err := db.Table("roles").
				WhereEq("name", role).
				WhereEq("guard_name", permissions.Guard).
				Value[int64](ctx, "id")
			if err != nil {
				return 0, err
			}

			return db.Table("role_has_permissions").WhereEq("role_id", roleID).Count(ctx)
		}

		adminGrants, err = countFor("admin")
		if err != nil {
			return
		}

		tutorGrants, err = countFor("tutor")
		if err != nil {
			return
		}

		studentGrants, err = countFor("student")

		return
	}

	var first countsType
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		first.roles, first.perms, first.adminGrants, first.tutorGrants, first.studentGrants, err = counts(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the seeded rows: %v", err)
	}

	if first.roles != 3 {
		t.Errorf("roles = %d, want 3", first.roles)
	}
	if first.perms != len(auth.AuthPermissions) {
		t.Errorf("permissions = %d, want %d", first.perms, len(auth.AuthPermissions))
	}
	if first.adminGrants != 27 {
		t.Errorf("admin grants = %d, want 27", first.adminGrants)
	}
	if first.tutorGrants != 9 {
		t.Errorf("tutor grants = %d, want 9", first.tutorGrants)
	}
	if first.studentGrants != 7 {
		t.Errorf("student grants = %d, want 7", first.studentGrants)
	}

	// Running it again changes nothing: the find-or-create keeps it idempotent.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return auth.SeedAuthPermissions(ctx)
	}); err != nil {
		t.Fatalf("re-seeding: %v", err)
	}

	var second countsType
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		second.roles, second.perms, second.adminGrants, second.tutorGrants, second.studentGrants, err = counts(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the re-seeded rows: %v", err)
	}

	if second != first {
		t.Errorf("the second run changed the seed: %+v then %+v", first, second)
	}
}

// countsType carries the seeder's row counts.
type countsType struct {
	roles, perms, adminGrants, tutorGrants, studentGrants int
}

// TestUserGroupsSeederFillsDemoData proves the development seeder: 15 users,
// 5 groups and 5 members per group.
func TestUserGroupsSeederFillsDemoData(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return auth.SeedUserGroups(ctx)
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		users, err := db.Table("users").Count(ctx)
		if err != nil {
			return err
		}
		if users != 15 {
			t.Errorf("users = %d, want 15", users)
		}

		groups, err := db.Table("groups").Count(ctx)
		if err != nil {
			return err
		}
		if groups != 5 {
			t.Errorf("groups = %d, want 5", groups)
		}

		members, err := db.Table("group_user").Count(ctx)
		if err != nil {
			return err
		}
		if members != 25 {
			t.Errorf("group members = %d, want 25", members)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the demo data: %v", err)
	}
}

// --- the users export -------------------------------------------------------------

// TestUsersExportProducesTheRows proves the export: the headings and one row
// per user with the id, the names, the gender, the roles, the status and the
// onboarding state, and the workbook writes.
func TestUsersExportProducesTheRows(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	age := int64(34)
	gender := int64(1)
	country := "Poland"
	city := "Warsaw"

	var adminUser, studentUser auth.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		adminEmail := "admin.export@a.test"
		adminUser = auth.User{User: models.User{
			FirstName: "Admin", LastName: "Export", Email: &adminEmail,
			Age: &age, Gender: &gender, Country: &country, City: &city,
			IsActive: true,
		}}
		if err := model.Create(ctx, &adminUser); err != nil {
			return err
		}

		if err := permissions.Assign(ctx, &adminUser.User, "admin"); err != nil {
			return err
		}

		studentEmail := "student.export@a.test"
		studentUser = auth.User{User: models.User{
			FirstName: "Student", LastName: "Export", Email: &studentEmail,
			IsActive: false,
		}}

		if err := model.Create(ctx, &studentUser); err != nil {
			return err
		}

		// The is_active column carries the PHP default true through
		// db:",default": an insert that leaves a false value out gets the
		// database default, so an inactive user needs the explicit update.
		if _, err := db.Exec(ctx, "update users set is_active = false where id = ?", studentUser.ID); err != nil {
			return err
		}
		studentUser.IsActive = false

		return nil
	}); err != nil {
		t.Fatalf("creating the export users: %v", err)
	}

	export := auth.UsersExport{Users: []auth.User{adminUser, studentUser}}

	headings := export.Headings()
	if len(headings) != 15 || headings[0] != "Sl.no" || headings[14] != "Updated at" {
		t.Errorf("the headings are %v, want the PHP list", headings)
	}

	var rows [][]any
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		rows, err = export.Rows(ctx)

		return err
	}); err != nil {
		t.Fatalf("building the rows: %v", err)
	}

	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}

	adminRow := rows[0]
	if adminRow[1] != "Admin" || adminRow[2] != "Export" {
		t.Errorf("the admin row's names are %v/%v", adminRow[1], adminRow[2])
	}
	if adminRow[4] != "Male" {
		t.Errorf("the admin row's gender is %v, want Male", adminRow[4])
	}
	if adminRow[10] != "Admin" {
		t.Errorf("the admin row's roles are %v, want Admin", adminRow[10])
	}
	if adminRow[11] != "Active" || adminRow[12] != "Waiting" {
		t.Errorf("the admin row's status/onboarding are %v/%v", adminRow[11], adminRow[12])
	}

	studentRow := rows[1]
	if studentRow[10] != "" {
		t.Errorf("the student row's roles are %v, want none", studentRow[10])
	}
	if studentRow[11] != "Inactive" {
		t.Errorf("the student row's status is %v, want Inactive", studentRow[11])
	}

	// The workbook writes: the xlsx bytes start with the zip magic.
	var xlsx []byte
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		xlsx, err = export.Xlsx(ctx)

		return err
	}); err != nil {
		t.Fatalf("writing the workbook: %v", err)
	}
	if len(xlsx) < 4 || xlsx[0] != 'P' || xlsx[1] != 'K' {
		t.Error("the workbook is not a zip (xlsx) document")
	}
}

// --- ulams:admin ------------------------------------------------------------------

// TestCreateAdminCreatesTheAdminAccount proves the command: it asks for the
// email and the password, creates the verified active account and assigns
// the admin role.
func TestCreateAdminCreatesTheAdminAccount(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	output := runAuthCommand(t, client, a, &auth.CreateAdminCommand{}, "admin@ulams.test\nsecret123\n")
	if !strings.Contains(output, "Admin account created and admin roles have been assigned.") {
		t.Errorf("the output is %q, want it to report the creation", output)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user, err := model.Query[auth.User]().WhereEq("email", "admin@ulams.test").First(ctx)
		if err != nil {
			return err
		}

		if user.EmailVerifiedAt == nil {
			t.Error("the admin's email is not verified")
		}
		if !user.IsActive {
			t.Error("the admin is not active")
		}

		holds, err := permissions.HasRole(ctx, &user.User, "admin")
		if err != nil {
			return err
		}
		if !holds {
			t.Error("the admin does not hold the admin role")
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the admin account: %v", err)
	}
}

// TestCreateAdminRejectsShortPasswords proves the password loop: a password
// that does not comply is refused and the command asks again.
func TestCreateAdminRejectsShortPasswords(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	// The first answer is too short ("abc"), the second complies.
	output := runAuthCommand(t, client, a, &auth.CreateAdminCommand{}, "admin@ulams.test\nabc\nsecret123\n")
	if !strings.Contains(output, "This password does not comply with the password security rules.") {
		t.Errorf("the output is %q, want it to report the refusal", output)
	}
	if !strings.Contains(output, "Admin account created") {
		t.Errorf("the output is %q, want the account created after the retry", output)
	}
}

// --- ulams:tokens:export-scopes -----------------------------------------------------

// TestExportTokenScopesWritesAndChecks proves the exporter: it writes the
// JSON document and --check passes on the committed file and fails when it
// is out of date.
func TestExportTokenScopesWritesAndChecks(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	path := filepath.Join(t.TempDir(), "token-scopes.json")
	original := auth.TokenScopesPath
	auth.TokenScopesPath = path
	t.Cleanup(func() { auth.TokenScopesPath = original })

	runAuthCommand(t, client, a, &auth.ExportTokenScopesCommand{}, "")

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the exported file: %v", err)
	}
	if !strings.Contains(string(content), "\"contract\": 1") {
		t.Error("the exported document does not carry the contract")
	}
	if !strings.Contains(string(content), "\"pattern\"") || !strings.Contains(string(content), "\"area\"") {
		t.Error("the exported document does not carry the route map")
	}

	// --check passes on the committed file.
	runAuthCommand(t, client, a, &auth.ExportTokenScopesCommand{Check: true}, "")

	// --check fails when the file is out of date.
	if err := os.WriteFile(path, []byte("stale"), 0o644); err != nil {
		t.Fatalf("staling the file: %v", err)
	}

	var stdout, stderr bytes.Buffer
	con := console.New(strings.NewReader(""), &stdout, &stderr)
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return (&auth.ExportTokenScopesCommand{Check: true}).Run(ctx, con)
	}); err == nil {
		t.Error("the stale --check succeeded, want it to fail")
	}
	if !strings.Contains(stderr.String(), "out of date") {
		t.Errorf("the error output is %q, want it to report the staleness", stderr.String())
	}
}