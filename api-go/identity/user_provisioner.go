package identity

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"app/auth"
	"app/compat"
	"app/contracts"
	"app/core"
	"app/permissions"
)

// This file ports Ulams\Identity\Services\Scim\UserProvisioner
// (api/packages/identity/src/Services/Scim/UserProvisioner.php): the SCIM
// user writes. Every change goes through the domain services (UserService,
// the model fields, the manager link), never to the auth tables directly.
//
// A client sees and changes only users it provisioned. A userName or e-mail
// address that belongs to an account the provider did not provision is a 409
// uniqueness, except when the provider is trusted for the address's domain —
// then the account is adopted. Administrators and superadministrators cannot
// be changed, deactivated or deleted through SCIM. `active=false` deactivates
// (the AccountBlocked listener revokes the tokens and sessions); DELETE
// deactivates, unlinks and keeps the learning record, or with
// delete_behaviour = anonymise masks the account through the MaskUserData
// listener. Nothing is hard-deleted.
//
// The PHP class is a service the container injects; the Go port is a struct
// with a constructor.

// The create outcomes, the third element of the PHP create() return array.
const (
	ScimUserCreated = "created"
	ScimUserAdopted = "adopted"
	ScimUserRevived = "revived"
)

// UserProvisioner is the Go port of
// Ulams\Identity\Services\Scim\UserProvisioner.
type UserProvisioner struct {
	groups *GroupProvisioner
}

// NewUserProvisioner builds the user provisioner over the group provisioner,
// the Go counterpart of the container's injection.
func NewUserProvisioner() *UserProvisioner {
	return &UserProvisioner{groups: NewGroupProvisioner()}
}

// Create is the Go port of UserProvisioner::create: it provisions the user
// the parsed document describes. It answers the user, its external id row and
// the outcome — ScimUserCreated, ScimUserAdopted or ScimUserRevived. A
// userName or externalId of a live row is a 409; a tombstoned row revives the
// earlier account; an e-mail of an account the provider did not provision is
// a 409 unless the provider is trusted for its domain, then it is adopted.
func (p *UserProvisioner) Create(ctx context.Context, provider *IdentityProvider, in UserParse) (auth.User, ExternalId, string, error) {
	key := strings.ToLower(in.UserName)

	var resultUser auth.User
	var resultExt ExternalId
	var outcome string

	err := db.Transaction(ctx, func(ctx context.Context) error {
		byName, byNameFound, err := findExternalByUserNameKey(ctx, key)
		if err != nil {
			return err
		}

		var byExternal *ExternalId
		if in.ExternalID != nil {
			found, err := model.Query[ExternalId]().
				WhereEq("provider_id", provider.ID).
				WhereEq("resource_type", ExternalIdUser).
				WhereEq("external_id", *in.ExternalID).
				First(ctx)
			if err != nil {
				var notFound *db.NotFoundError
				if !errors.As(err, &notFound) {
					return err
				}
			} else {
				byExternal = &found
			}
		}

		if byNameFound && byName.DeletedAt == nil {
			return ScimUniqueness("The userName is already in use.")
		}
		if byExternal != nil && byExternal.DeletedAt == nil {
			return ScimUniqueness("The externalId is already in use.")
		}

		var tomb *ExternalId
		if byNameFound {
			row := byName
			tomb = &row
		} else if byExternal != nil {
			tomb = byExternal
		}

		if byNameFound && byExternal != nil && byName.ID != byExternal.ID {
			return ScimUniqueness("The userName and the externalId belong to different earlier resources.")
		}

		// The revive branch: a tombstone of this provider revives the earlier
		// account it pointed at.
		if tomb != nil {
			if tomb.ProviderID != provider.ID {
				return ScimUniqueness("The userName is already in use.")
			}

			user, err := findUserWithTrashed(ctx, tomb.LocalID)
			if err != nil {
				return err
			}
			if user == nil || user.DeletedAt != nil {
				return ScimUniqueness("The earlier account for this userName was removed.")
			}
			if err := p.AssertManageable(ctx, user); err != nil {
				return err
			}

			tomb.DeletedAt = nil
			if err := model.Save(ctx, tomb); err != nil {
				return err
			}

			active := orTrue(in.Active)
			if _, err := p.write(ctx, provider, user, tomb, in, &active); err != nil {
				return err
			}

			refreshed, err := FindUser(ctx, user.ID)
			if err != nil {
				return err
			}
			*user = *refreshed
			if err := p.audit(ctx, "scim.user_created", provider, user, map[string]any{
				"revived": true,
				"active":  user.IsActive,
			}); err != nil {
				return err
			}

			ext, err := findExternalByID(ctx, tomb.ID)
			if err != nil {
				return err
			}

			resultUser = *user
			resultExt = *ext
			outcome = ScimUserRevived

			return nil
		}

		// The adopt branch: an account with the address the provider vouches
		// for is adopted.
		existing, err := findUserByEmailWithTrashed(ctx, in.Email)
		if err != nil {
			return err
		}
		if existing != nil {
			mayAdopt, err := p.mayAdopt(ctx, provider, existing, in.Email)
			if err != nil {
				return err
			}
			if !mayAdopt {
				return ScimUniqueness("The e-mail address belongs to an account that this identity provider did not provision.")
			}

			ext, err := p.newExternal(ctx, provider, existing, in)
			if err != nil {
				return err
			}

			active := orTrue(in.Active)
			if _, err := p.write(ctx, provider, existing, ext, in, &active); err != nil {
				return err
			}

			refreshed, err := FindUser(ctx, existing.ID)
			if err != nil {
				return err
			}
			*existing = *refreshed
			if err := p.audit(ctx, "scim.user_created", provider, existing, map[string]any{
				"adopted": true,
				"active":  existing.IsActive,
			}); err != nil {
				return err
			}

			stored, err := findExternalByID(ctx, ext.ID)
			if err != nil {
				return err
			}

			resultUser = *existing
			resultExt = *stored
			outcome = ScimUserAdopted

			return nil
		}

		// The create branch: a new account.
		email := in.Email
		created, err := auth.NewUserService().Create(ctx, auth.UserSaveDto{
			FirstName: in.Given,
			LastName:  in.Family,
			IsActive:  orTrue(in.Active),
			Roles:     []string{providerRole(provider)},
			Email:     &email,
			Verified:  true,
		})
		if err != nil {
			return err
		}
		user := &created

		ext, err := p.newExternal(ctx, provider, user, in)
		if err != nil {
			return err
		}

		if _, err := p.write(ctx, provider, user, ext, in, nil); err != nil {
			return err
		}

		refreshed, err := FindUser(ctx, user.ID)
		if err != nil {
			return err
		}
		*user = *refreshed
		if err := p.audit(ctx, "scim.user_created", provider, user, map[string]any{
			"active": user.IsActive,
		}); err != nil {
			return err
		}

		stored, err := findExternalByID(ctx, ext.ID)
		if err != nil {
			return err
		}

		resultUser = *user
		resultExt = *stored
		outcome = ScimUserCreated

		return nil
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return auth.User{}, ExternalId{}, "", ScimUniqueness("The userName, externalId or e-mail address is already in use.")
		}

		return auth.User{}, ExternalId{}, "", err
	}

	return resultUser, resultExt, outcome, nil
}

// Update is the Go port of UserProvisioner::update: PUT and PATCH replace
// what the client sent. An omitted `active` keeps the current state, so a
// replace that leaves it out can never switch an account back on. It answers
// the refreshed user.
func (p *UserProvisioner) Update(ctx context.Context, provider *IdentityProvider, user *auth.User, ext *ExternalId, in UserParse) (auth.User, error) {
	if err := p.AssertManageable(ctx, user); err != nil {
		return auth.User{}, err
	}

	var result auth.User
	err := db.Transaction(ctx, func(ctx context.Context) error {
		key := strings.ToLower(in.UserName)
		if ext.UserNameKey == nil || *ext.UserNameKey != key {
			exists, err := model.Query[ExternalId]().
				WhereEq("resource_type", ExternalIdUser).
				WhereEq("user_name_key", key).
				WhereNe("id", ext.ID).
				Exists(ctx)
			if err != nil {
				return err
			}
			if exists {
				return ScimUniqueness("The userName is already in use.")
			}
		}

		if in.ExternalID != nil && !scimPtrEqual(in.ExternalID, ext.ExternalID) {
			exists, err := model.Query[ExternalId]().
				WhereEq("provider_id", provider.ID).
				WhereEq("resource_type", ExternalIdUser).
				WhereEq("external_id", *in.ExternalID).
				WhereNe("id", ext.ID).
				Exists(ctx)
			if err != nil {
				return err
			}
			if exists {
				return ScimUniqueness("The externalId is already in use.")
			}
		}

		userEmail := ""
		if user.Email != nil {
			userEmail = strings.ToLower(*user.Email)
		}
		if userEmail != in.Email {
			exists, err := WithTrashedUsers(ctx).
				WhereRaw("LOWER(email) = ?", in.Email).
				WhereNe("id", user.ID).
				Exists(ctx)
			if err != nil {
				return err
			}
			if exists {
				return ScimUniqueness("The e-mail address is already in use.")
			}
		}

		before := user.IsActive
		changed, err := p.write(ctx, provider, user, ext, in, in.Active)
		if err != nil {
			return err
		}

		refreshed, err := FindUser(ctx, user.ID)
		if err != nil {
			return err
		}
		*user = *refreshed
		after := user.IsActive

		if before && !after {
			if err := p.audit(ctx, "scim.user_deactivated", provider, user, map[string]any{"via": "active"}); err != nil {
				return err
			}
		} else if !before && after {
			if err := p.audit(ctx, "scim.user_reactivated", provider, user, nil); err != nil {
				return err
			}
		}

		// a change of `active` has its own audit entry above
		others := withoutValue(changed, "active")
		if len(others) > 0 {
			if err := p.audit(ctx, "scim.user_updated", provider, user, map[string]any{"changed": others}); err != nil {
				return err
			}
		}

		result = *refreshed

		return nil
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return auth.User{}, ScimUniqueness("The userName, externalId or e-mail address is already in use.")
		}

		return auth.User{}, err
	}

	return result, nil
}

// Delete is the Go port of UserProvisioner::delete: DELETE /Users/{id}. It
// deactivates and unlinks (the default) or anonymises; the resource is gone
// for the client either way. Nothing is hard-deleted.
func (p *UserProvisioner) Delete(ctx context.Context, provider *IdentityProvider, user *auth.User, ext *ExternalId) error {
	if err := p.AssertManageable(ctx, user); err != nil {
		return err
	}

	behaviour := "deactivate"
	if ConfigFrom(ctx).SCIM.DeleteBehaviour == "anonymise" {
		behaviour = "anonymise"
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		if behaviour == "anonymise" {
			// soft delete: the existing listeners revoke the tokens and mask
			// the personal data, the learning records stay
			if err := compat.SoftDelete(ctx, user); err != nil {
				return err
			}

			now := date.Now(ctx)
			ext.DeletedAt = &now
			ext.ExternalID = nil
			ext.UserName = nil
			ext.UserNameKey = nil
			ext.Meta = nil
			if err := model.Save(ctx, ext); err != nil {
				return err
			}
		} else {
			if user.IsActive {
				roles, err := userRoleNames(ctx, user.ID)
				if err != nil {
					return err
				}
				if _, err := auth.NewUserService().Update(ctx, user, auth.UserSaveDto{
					FirstName: user.FirstName,
					LastName:  user.LastName,
					IsActive:  false,
					Roles:     roles,
				}); err != nil {
					return err
				}
			}

			now := date.Now(ctx)
			ext.DeletedAt = &now
			if err := model.Save(ctx, ext); err != nil {
				return err
			}
		}

		if _, err := model.Query[IdentityLink]().
			WhereEq("provider_id", provider.ID).
			WhereEq("user_id", user.ID).
			Delete(ctx); err != nil {
			return err
		}

		// the person leaves the groups this provider manages along with the
		// account (and the roles they gave)
		if err := p.groups.LeaveAll(ctx, provider, user); err != nil {
			return err
		}

		return p.audit(ctx, "scim.user_deleted", provider, user, map[string]any{"behaviour": behaviour})
	})
}

// AssertManageable is the Go port of UserProvisioner::assertManageable: an
// administrator or superadministrator cannot be changed through SCIM.
func (p *UserProvisioner) AssertManageable(ctx context.Context, user *auth.User) error {
	isAdmin, err := permissions.HasRole(ctx, &user.User, string(core.UserRoleAdmin))
	if err != nil {
		return err
	}

	userEmail := ""
	if user.Email != nil {
		userEmail = strings.ToLower(*user.Email)
	}

	if isAdmin || slices.Contains(lowerAll(auth.SuperadminEmails()), userEmail) {
		return ScimForbidden("Administrators cannot be changed through SCIM.")
	}

	return nil
}

// mayAdopt is the Go port of UserProvisioner::mayAdopt: whether the provider
// may adopt the existing account — it is live, active, verified, the provider
// trusts the address's domain, the address is not a superadmin's and the
// account is neither an administrator nor a tutor.
func (p *UserProvisioner) mayAdopt(ctx context.Context, provider *IdentityProvider, existing *auth.User, email string) (bool, error) {
	if existing.DeletedAt != nil || !existing.IsActive || existing.EmailVerifiedAt == nil {
		return false, nil
	}
	if !provider.TrustEmail || !provider.OwnsDomainOf(email) {
		return false, nil
	}
	if slices.Contains(lowerAll(auth.SuperadminEmails()), email) {
		return false, nil
	}

	roles, err := userRoleNames(ctx, existing.ID)
	if err != nil {
		return false, err
	}
	if slices.Contains(roles, string(core.UserRoleAdmin)) || slices.Contains(roles, string(core.UserRoleTutor)) {
		return false, nil
	}

	return true, nil
}

// newExternal is the Go port of UserProvisioner::newExternal: the external id
// row that flags a user as provisioned by this provider.
func (p *UserProvisioner) newExternal(ctx context.Context, provider *IdentityProvider, user *auth.User, in UserParse) (*ExternalId, error) {
	userName := in.UserName
	userNameKey := strings.ToLower(in.UserName)
	ext := ExternalId{
		ProviderID:   provider.ID,
		ResourceType: ExternalIdUser,
		LocalID:      user.ID,
		ExternalID:   in.ExternalID,
		UserName:     &userName,
		UserNameKey:  &userNameKey,
		Source:       "scim",
	}
	if err := model.Create(ctx, &ext); err != nil {
		return nil, err
	}

	return &ext, nil
}

// write is the Go port of UserProvisioner::write: it applies the parsed
// document to the user, its external id row, its model fields and its manager
// link. It answers the names of the attributes that changed.
func (p *UserProvisioner) write(ctx context.Context, provider *IdentityProvider, user *auth.User, ext *ExternalId, in UserParse, active *bool) ([]string, error) {
	changed := []string{}

	// The user attributes the document carries.
	if user.FirstName != in.Given {
		changed = append(changed, "name.givenName")
	}
	if user.LastName != in.Family {
		changed = append(changed, "name.familyName")
	}
	userEmail := ""
	if user.Email != nil {
		userEmail = *user.Email
	}
	if userEmail != in.Email {
		changed = append(changed, "emails")
	}

	wasActive := user.IsActive
	target := wasActive
	if active != nil {
		target = *active
	}
	if target != wasActive {
		changed = append(changed, "active")
	}

	if len(withoutValue(changed, "active")) > 0 || target != wasActive {
		roles, err := userRoleNames(ctx, user.ID)
		if err != nil {
			return nil, err
		}
		email := in.Email
		updated, err := auth.NewUserService().Update(ctx, user, auth.UserSaveDto{
			FirstName: in.Given,
			LastName:  in.Family,
			IsActive:  target,
			Roles:     roles,
			Email:     &email,
		})
		if err != nil {
			return nil, err
		}
		*user = updated
	}

	// The displayName the server derives from the name is not a value the
	// client chose.
	fullName := strings.TrimSpace(in.Given + " " + in.Family)
	var display *string
	if in.DisplayName != nil && *in.DisplayName == fullName {
		display = nil
	} else {
		display = in.DisplayName
	}

	enterprise := map[string]any{}
	for attribute, value := range in.Enterprise {
		if value != nil {
			enterprise[attribute] = *value
		}
	}

	mappedRoles := any([]any{})
	if ext.Meta != nil {
		if value, ok := ext.Meta.V["mapped_roles"]; ok && value != nil {
			mappedRoles = value
		}
	}

	var managerID *string
	if in.Manager != nil {
		if *in.Manager == strconv.FormatInt(user.ID, 10) {
			return nil, ScimInvalidValue("A user cannot be their own manager.")
		}
		managerLocalID, err := strconv.ParseInt(*in.Manager, 10, 64)
		if err != nil {
			return nil, ScimInvalidValue("manager.value does not refer to a user of this identity provider.")
		}
		if _, err := ScimUsers(provider).WhereEq("users.id", managerLocalID).First(ctx); err != nil {
			var notFound *db.NotFoundError
			if !errors.As(err, &notFound) {
				return nil, err
			}

			return nil, ScimInvalidValue("manager.value does not refer to a user of this identity provider.")
		}
		managerIDStr := strconv.FormatInt(managerLocalID, 10)
		managerID = &managerIDStr
	}

	meta := map[string]any{
		"displayName":  anyString(display),
		"title":        anyString(in.Title),
		"enterprise":   enterprise,
		"manager":      anyString(managerID),
		"mapped_roles": mappedRoles,
	}

	before := map[string]any{}
	if ext.Meta != nil {
		before = ext.Meta.V
	}
	for _, name := range []string{"displayName", "title", "enterprise", "manager"} {
		if scimMetaNorm(before[name]) != scimMetaNorm(meta[name]) {
			changed = append(changed, name)
		}
	}

	newKey := strings.ToLower(in.UserName)
	if ext.UserNameKey != nil && *ext.UserNameKey != newKey {
		changed = append(changed, "userName")
	}
	if !scimPtrEqual(ext.ExternalID, in.ExternalID) {
		changed = append(changed, "externalId")
	}

	ext.UserName = &in.UserName
	ext.UserNameKey = &newKey
	ext.ExternalID = in.ExternalID
	ext.Meta = &db.JSON[map[string]any]{V: meta}
	if err := model.Save(ctx, ext); err != nil {
		return nil, err
	}

	if err := p.mirrorFields(ctx, user, in); err != nil {
		return nil, err
	}
	if err := p.linkManager(ctx, user, managerID); err != nil {
		return nil, err
	}

	return uniqueStrings(changed), nil
}

// mirrorFields is the Go port of UserProvisioner::mirrorFields: it writes the
// enterprise attributes and the title into the academy's own model fields
// when it defines them (never creates one). It reaches the model fields
// through contracts.ModelFields; when no package provides it the academy
// defines no fields and nothing is mirrored. See
// port/packages/identity/deviations.md.
func (p *UserProvisioner) mirrorFields(ctx context.Context, user *auth.User, in UserParse) error {
	fields, err := contracts.Use[contracts.ModelFields](ctx)
	if err != nil {
		var missing *contracts.MissingError
		if errors.As(err, &missing) {
			return nil
		}

		return err
	}

	defined, err := fields.FieldTypes(ctx, auth.UserClass)
	if err != nil {
		return err
	}

	values := map[string]string{}
	for attribute, value := range in.Enterprise {
		if value != nil {
			values[attribute] = *value
		}
	}
	if in.Title != nil {
		values["title"] = *in.Title
	}

	current, err := fields.ValuesForUser(ctx, user.ID)
	if err != nil {
		return err
	}

	updates := map[string]string{}
	for attribute, field := range ScimUserFieldMap {
		if _, ok := defined[field]; !ok {
			continue
		}
		if value := values[attribute]; current[field] != value {
			updates[field] = value
		}
	}

	if len(updates) > 0 {
		return fields.SetValuesForUser(ctx, user.ID, updates)
	}

	return nil
}

// linkManager is the Go port of UserProvisioner::linkManager: it writes the
// manager link through the compliance package's ManagerService. The compliance
// package is not ported yet, so the port guards on the table's existence and
// writes the link row directly. See port/packages/identity/deviations.md.
func (p *UserProvisioner) linkManager(ctx context.Context, user *auth.User, managerID *string) error {
	has, err := schema.HasTable(ctx, "compliance_manager_links")
	if err != nil {
		return err
	}
	if !has {
		return nil
	}

	if managerID == nil {
		_, err := db.Table("compliance_manager_links").
			WhereEq("user_id", user.ID).
			Delete(ctx)

		return err
	}

	managerLocalID, err := strconv.ParseInt(*managerID, 10, 64)
	if err != nil {
		return err
	}
	if managerLocalID == user.ID {
		return errors.New("A user cannot manage themselves.")
	}

	return db.Table("compliance_manager_links").UpdateOrInsert(ctx,
		db.Values{"user_id": user.ID},
		db.Values{"manager_id": managerLocalID, "updated_at": date.Now(ctx)},
	)
}

// audit is the Go port of UserProvisioner::audit: one identity audit row with
// the scim actor.
func (p *UserProvisioner) audit(ctx context.Context, action string, provider *IdentityProvider, user *auth.User, data map[string]any) error {
	actor := ActorScim
	subjectType := "user"
	subjectID := strconv.FormatInt(user.ID, 10)
	providerID := provider.ID
	_, err := Record(ctx, action, AuditContext{
		Actor:       &actor,
		ActorID:     provider.ScimUserID,
		ProviderID:  &providerID,
		SubjectType: &subjectType,
		SubjectID:   &subjectID,
		Data:        data,
	})

	return err
}

// findExternalByUserNameKey answers the external id row with the user name
// key, whether it is a tombstone or not (the PHP ExternalId model carries no
// SoftDeletes trait). The second answer is false when no row matches.
func findExternalByUserNameKey(ctx context.Context, key string) (ExternalId, bool, error) {
	ext, err := model.Query[ExternalId]().
		WhereEq("resource_type", ExternalIdUser).
		WhereEq("user_name_key", key).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return ExternalId{}, false, nil
		}

		return ExternalId{}, false, err
	}

	return ext, true, nil
}

// findUserByEmailWithTrashed answers the user with the e-mail address,
// including the soft-deleted rows, or nil when no row matches.
func findUserByEmailWithTrashed(ctx context.Context, email string) (*auth.User, error) {
	user, err := WithTrashedUsers(ctx).
		WhereRaw("LOWER(email) = ?", email).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &user, nil
}

// findExternalByID answers the external id row with the id.
func findExternalByID(ctx context.Context, id int64) (*ExternalId, error) {
	ext, err := model.Query[ExternalId]().
		WhereEq("id", id).
		First(ctx)
	if err != nil {
		return nil, err
	}

	return &ext, nil
}

// orTrue answers the flag, true when it is nil — the PHP `$in['active'] ??
// true`.
func orTrue(active *bool) bool {
	if active == nil {
		return true
	}

	return *active
}

// anyString answers the pointer as an untyped value for the meta map: nil for
// a nil pointer, the string otherwise.
func anyString(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

// scimPtrEqual answers whether two optional strings are equal.
func scimPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}

// lowerAll answers the values lower-cased and without the empty entries, the
// PHP array_map('strtolower', array_filter(...)).
func lowerAll(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		out = append(out, strings.ToLower(value))
	}

	return out
}

// withoutValue answers the values without the named one, the PHP array_diff.
func withoutValue(values []string, drop string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value != drop {
			out = append(out, value)
		}
	}

	return out
}

// uniqueStrings answers the values without their duplicates, in their
// first-occurrence order, the PHP array_values(array_unique(...)).
func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}

	return out
}

// scimMetaNorm is the canonical form the PHP write() $norm closure compares
// meta entries with: nil, the empty string and the empty list or object all
// answer "", anything else answers its JSON encoding, so two entries the PHP
// `!==` treats as equal answer the same string.
func scimMetaNorm(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		if typed == "" {
			return ""
		}

		return typed
	case []any:
		if len(typed) == 0 {
			return ""
		}
	case map[string]any:
		if len(typed) == 0 {
			return ""
		}
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}

	return string(encoded)
}