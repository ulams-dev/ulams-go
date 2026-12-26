package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"go.laravel.com/model"

	"app/compat"
	"app/contracts"
	"app/passport"
	"app/permissions"
)

// This file ports the auth package's HTTP resources
// (api/packages/auth/src/Http/Resources): LoginResource, UserResource and
// UserSimpleResource. The PHP resources are JsonResource classes; the Go
// port builds the same JSON shapes as maps (UserResource and
// UserSimpleResource carry dynamic keys — the model-fields additional
// fields — that a struct cannot hold) and as a struct for LoginResource.
// See port/packages/auth/deviations.md.

// loginResource is the Go port of LoginResource
// (api/packages/auth/src/Http/Resources/LoginResource.php): the token
// fields the login endpoint answers. The PHP reads the issued token's
// access token and its expiry; the Go port reads the same off the issued
// passport token.
type loginResource struct {
	// Token is the signed JWT, the PHP PersonalAccessTokenResult's
	// accessToken.
	Token string `json:"token"`
	// ExpiresAt is the access token's expiry, the PHP
	// PersonalAccessTokenResult's token->expires_at.
	ExpiresAt *time.Time `json:"expires_at"`
}

// newLoginResource builds the login resource from the issued token, the Go
// port of LoginResource::toArray.
func newLoginResource(issued passport.IssuedToken) loginResource {
	return loginResource{
		Token:     issued.Token,
		ExpiresAt: issued.AccessToken.ExpiresAt,
	}
}

// MetaFieldVisibilityPublic is the Ulams\ModelFields\Enum\
// MetaFieldVisibilityEnum::PUBLIC value: the visibility bit a model field
// carries when the public resources render it. The enum is a flagged
// (bitwise) enum; the model-fields package's task ports it, and the port
// keeps the constant until then (see port/packages/auth/deviations.md).
const MetaFieldVisibilityPublic = 1

// MetaFieldVisibilityAdmin is the Ulams\ModelFields\Enum\
// MetaFieldVisibilityEnum::ADMIN value (1 << 2): the visibility bit the
// full resources' additional-field extension carries. See
// MetaFieldVisibilityPublic.
const MetaFieldVisibilityAdmin = 4

// newUserSimpleResource is the Go port of UserSimpleResource::toArray
// (api/packages/auth/src/Http/Resources/UserSimpleResource.php): the subset
// the listings use. The PHP carries no array_filter, so the email is
// included even when null.
func newUserSimpleResource(user User) map[string]any {
	return map[string]any{
		"id":         user.ID,
		"first_name": user.FirstName,
		"last_name":  user.LastName,
		"email":      user.Email,
	}
}

// newUserResource is the Go port of UserResource::toArray
// (api/packages/auth/src/Http/Resources/UserResource.php): the user's
// profile, its interests (via contracts.Categories), its roles and
// permissions and its model-fields additional fields (via
// contracts.ModelFields, PUBLIC visibility only). The PHP array_filter
// drops the null values, so the port adds the nullable columns only when
// they carry one. See port/packages/auth/deviations.md.
func newUserResource(ctx context.Context, user User) (map[string]any, error) {
	fields := map[string]any{
		"id":                   user.ID,
		"name":                 user.FullName(),
		"first_name":           user.FirstName,
		"last_name":            user.LastName,
		"is_active":            user.IsActive,
		"created_at":           user.CreatedAt,
		"onboarding_completed": user.OnboardingCompleted,
		"email_verified":       user.EmailVerified(),
	}

	// The nullable columns, dropped when null (the PHP array_filter).
	if user.Email != nil {
		fields["email"] = user.Email
	}
	if user.Age != nil {
		fields["age"] = user.Age
	}
	if user.Gender != nil {
		fields["gender"] = user.Gender
	}
	if user.Country != nil {
		fields["country"] = user.Country
	}
	if user.City != nil {
		fields["city"] = user.City
	}
	if user.Street != nil {
		fields["street"] = user.Street
	}
	if user.Postcode != nil {
		fields["postcode"] = user.Postcode
	}
	if user.Phone != nil {
		fields["phone"] = user.Phone
	}

	// The avatar and its path, the UserResource's avatar and the
	// path_avatar extension. The tenant's disk has no public URL when the
	// platform has no S3 configured and the tenant holds no bucket — the
	// local fallback directory the tests run on — and the URL then degrades
	// to no avatar instead of failing the resource, the way the settings
	// package's theme logo degrades its URL (see
	// port/packages/auth/deviations.md).
	avatar, err := user.AvatarURL(ctx)
	if err != nil {
		if !errors.Is(err, errors.ErrUnsupported) {
			return nil, err
		}

		avatar = nil
	}
	if avatar != nil {
		fields["avatar"] = avatar
	}
	if user.PathAvatar != nil {
		fields["path_avatar"] = user.PathAvatar
	}

	interests, err := userInterestData(ctx, user)
	if err != nil {
		return nil, err
	}
	fields["interests"] = interests

	roles, err := roleNamesForUser(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	fields["roles"] = roles

	permissionNames, err := permissionNamesForUser(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	fields["permissions"] = permissionNames

	// The model-fields additional fields, the UserResource's PUBLIC
	// visibility extension.
	additional, err := publicAdditionalFields(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	for name, value := range additional {
		fields[name] = value
	}

	return fields, nil
}

// userInterestData answers the user's interests as the category data the
// PHP CategoryResource::collection renders: the user's category ids from the
// category_user pivot, the category data through contracts.Categories and
// each category as a map. The CategoryRef carries the fields the
// categories package's CategoryResource renders except
// name_with_breadcrumbs, created_at and updated_at (see
// port/packages/auth/deviations.md).
func userInterestData(ctx context.Context, user User) ([]map[string]any, error) {
	ids, err := model.Query[CategoryUser]().
		WhereEq("user_id", user.ID).
		Pluck[int64](ctx, "category_id")
	if err != nil {
		return nil, err
	}

	interests := make([]map[string]any, 0, len(ids))
	if len(ids) == 0 {
		return interests, nil
	}

	categories, err := contracts.Use[contracts.Categories](ctx)
	if err != nil {
		return nil, err
	}

	refs, err := categories.Data(ctx, ids)
	if err != nil {
		return nil, err
	}

	for _, ref := range refs {
		interests = append(interests, map[string]any{
			"id":          ref.ID,
			"name":        ref.Name,
			"description": ref.Description,
			"slug":        ref.Slug,
			"icon":        ref.Icon,
			"icon_class":  ref.IconClass,
			"is_active":   ref.IsActive,
			"parent_id":   ref.ParentID,
			"count":       ref.Count,
			"order":       ref.Order,
		})
	}

	return interests, nil
}

// roleNamesForUser answers the names of the roles the user holds on the api
// guard, the PHP UserResource's roles mapping.
func roleNamesForUser(ctx context.Context, userID int64) ([]string, error) {
	roleIDs, err := model.Query[permissions.ModelHasRole]().
		WhereEq("model_id", userID).
		WhereEq("model_type", permissions.ModelType).
		Pluck[int64](ctx, "role_id")
	if err != nil {
		return nil, err
	}

	if len(roleIDs) == 0 {
		return []string{}, nil
	}

	return model.Query[permissions.Role]().
		WhereIn("id", roleIDs).
		WhereEq("guard_name", permissions.Guard).
		Pluck[string](ctx, "name")
}

// permissionNamesForUser answers the names of the permissions the user holds
// directly or through a role on the api guard, the PHP UserResource's
// getAllPermissions mapping.
func permissionNamesForUser(ctx context.Context, userID int64) ([]string, error) {
	permissionIDs, err := model.Query[permissions.ModelHasPermission]().
		WhereEq("model_id", userID).
		WhereEq("model_type", permissions.ModelType).
		Pluck[int64](ctx, "permission_id")
	if err != nil {
		return nil, err
	}

	roleIDs, err := model.Query[permissions.ModelHasRole]().
		WhereEq("model_id", userID).
		WhereEq("model_type", permissions.ModelType).
		Pluck[int64](ctx, "role_id")
	if err != nil {
		return nil, err
	}

	if len(roleIDs) > 0 {
		viaRoles, err := model.Query[permissions.RoleHasPermission]().
			WhereIn("role_id", roleIDs).
			Pluck[int64](ctx, "permission_id")
		if err != nil {
			return nil, err
		}
		permissionIDs = append(permissionIDs, viaRoles...)
	}

	if len(permissionIDs) == 0 {
		return []string{}, nil
	}

	return model.Query[permissions.Permission]().
		WhereIn("id", permissionIDs).
		WhereEq("guard_name", permissions.Guard).
		Pluck[string](ctx, "name")
}

// publicAdditionalFields answers the user's model-fields additional fields
// whose visibility carries the PUBLIC bit, the PHP UserResource's
// getExtraAttributesValues(resource, MetaFieldVisibilityEnum::PUBLIC)
// extension. The contracts.ModelFields carries the values and the metadata's
// visibility, so the port filters the values by the PUBLIC bit.
func publicAdditionalFields(ctx context.Context, userID int64) (map[string]any, error) {
	return additionalFieldsWithVisibility(ctx, userID, MetaFieldVisibilityPublic)
}

// adminAdditionalFields answers the user's model-fields additional fields
// whose visibility carries the ADMIN bit, the PHP UserFullResource's
// getExtraAttributesValues(resource, MetaFieldVisibilityEnum::ADMIN) merge.
func adminAdditionalFields(ctx context.Context, userID int64) (map[string]any, error) {
	return additionalFieldsWithVisibility(ctx, userID, MetaFieldVisibilityAdmin)
}

// additionalFieldsWithVisibility answers the user's model-fields additional
// fields whose visibility carries the given bit: the PHP
// ModelFieldsService::getExtraAttributesValues with the visibility argument,
// whose checkVisibility is the bitwise AND. The contracts.ModelFields
// carries the values and the metadata's visibility, so the port filters the
// values by the bit.
func additionalFieldsWithVisibility(ctx context.Context, userID int64, visibility int) (map[string]any, error) {
	modelFields, err := contracts.Use[contracts.ModelFields](ctx)
	if err != nil {
		return nil, err
	}

	meta, err := modelFields.FieldTypes(ctx, UserClassType)
	if err != nil {
		return nil, err
	}

	values, err := modelFields.ValuesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	additional := make(map[string]any, len(values))
	for name, value := range values {
		field, ok := meta[name]
		if !ok || field.Visibility&visibility == 0 {
			continue
		}

		additional[name] = value
	}

	return additional, nil
}

// newUserSettingCollection is the Go port of UserSettingCollection::toArray
// (api/packages/auth/src/Http/Resources/UserSettingCollection.php) over the
// UserSettingResource it wraps: the user's settings flattened into one
// object of key → value pairs. The PHP collection drops the wrapping and
// merges every UserSettingResource's fields — each a single {key: value}
// pair whose value reads through the UserSettingValueCast — into one
// object; the port builds the same flat object, every value through
// UserSettingValue (casts.go), the port of the cast. A user without
// settings answers the empty array the PHP ResourceCollection answers for
// an empty collection, not the empty object (see
// port/packages/auth/deviations.md).
func newUserSettingCollection(settings []UserSetting) any {
	if len(settings) == 0 {
		return []map[string]any{}
	}

	fields := make(map[string]any, len(settings))
	for _, setting := range settings {
		fields[setting.Key] = UserSettingValue(setting.Key, setting.Value)
	}

	return fields
}

// newUserInterestResource is the Go port of UserInterestResource::toArray
// (api/packages/auth/src/Http/Resources/UserInterestResource.php): one
// interest's id and name. The PHP renders the category model's toArray()
// without the users relation; the port renders the id and name the task's
// JSON shape names, from the category data contracts.Categories answers
// (the categories package is not ported; see
// port/packages/auth/deviations.md). The admin interests endpoints
// (task 101329) use it through the UserInterestCollection.
func newUserInterestResource(ref contracts.CategoryRef) map[string]any {
	return map[string]any{
		"id":   ref.ID,
		"name": ref.Name,
	}
}

// newUserInterestCollection is the Go port of UserInterestCollection
// (api/packages/auth/src/Http/Resources/UserInterestCollection.php) over
// the UserInterestResource it wraps: the user's interests as a list of
// {id, name} objects, the shape the task's JSON shapes name. The PHP
// collection renders every Category model of the user's interests
// relation through UserInterestResource (the category's toArray without
// the users relation); the port reads the category ids off the relation's
// answer and renders each through contracts.Categories (the categories
// package is not ported; see port/packages/auth/deviations.md), keeping
// the relation's order. An interest the contract does not confirm drops
// from the answer: every interest names a category row, so the pair
// matches in practice. A user without interests answers the empty array
// the PHP ResourceCollection answers for an empty collection.
func newUserInterestCollection(ctx context.Context, interests []CategoryInterest) ([]map[string]any, error) {
	ids := make([]int64, 0, len(interests))
	for _, interest := range interests {
		ids = append(ids, interest.ID)
	}

	out := make([]map[string]any, 0, len(ids))
	if len(ids) == 0 {
		return out, nil
	}

	categories, err := contracts.Use[contracts.Categories](ctx)
	if err != nil {
		return nil, err
	}

	refs, err := categories.Data(ctx, ids)
	if err != nil {
		return nil, err
	}

	byID := make(map[int64]contracts.CategoryRef, len(refs))
	for _, ref := range refs {
		byID[ref.ID] = ref
	}

	for _, id := range ids {
		if ref, ok := byID[id]; ok {
			out = append(out, newUserInterestResource(ref))
		}
	}

	return out, nil
}

// newUserFullResource is the Go port of UserFullResource::toArray
// (api/packages/auth/src/Http/Resources/UserFullResource.php): the
// UserResource's fields plus the model-fields additional fields whose
// visibility carries the ADMIN bit, merged over them. The PHP
// UserFullResource carries no columns here (the controller builds it
// without any), so the port merges the two additional-field sets; a field
// carrying both bits appears once, the PHP array_merge keeping the same
// value. See port/packages/auth/deviations.md.
func newUserFullResource(ctx context.Context, user User) (map[string]any, error) {
	fields, err := newUserResource(ctx, user)
	if err != nil {
		return nil, err
	}

	additional, err := adminAdditionalFields(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	for name, value := range additional {
		fields[name] = value
	}

	return fields, nil
}

// --- scoped tokens (task 101322) ----------------------------------------------

// apiTokenResource is the Go port of ApiTokenResource::toArray
// (api/packages/auth/src/Http/Resources/ApiTokenResource.php): a scoped
// token as shown in lists. The secret is never part of it: it is returned
// once, by the create call (apiTokenCreatedResource). The PHP reads the
// meta row's token relation; the port reads the same fields off the
// relation the service loaded, and the PHP nullsafe chains answer null for
// a missing token or column.
func apiTokenResource(meta ApiTokenMeta) map[string]any {
	token := meta.Token

	out := map[string]any{
		"id":                    meta.TokenID,
		"name":                  nil,
		"scopes":                []string{},
		"kind":                  meta.Kind,
		"agent_name":            meta.AgentName,
		"created_via":           meta.CreatedVia,
		"rate_limit_per_minute": meta.RateLimitPerMinute,
		"resource_ids":          nil,
		"user_id":               nil,
		"created_at":            nil,
		"expires_at":            nil,
		"last_used_at":          iso8601Ptr(meta.LastUsedAt),
		"last_used_ip":          meta.LastUsedIP,
		"revoked":               false,
	}

	if meta.ResourceIDs != nil {
		out["resource_ids"] = meta.ResourceIDs.V
	}

	if token == nil {
		return out
	}

	out["name"] = token.Name

	// The PHP array_values((array) ($token?->scopes ?? [])): the token
	// row's scopes column, a JSON array.
	if token.Scopes != nil {
		var scopes []string
		if err := json.Unmarshal([]byte(*token.Scopes), &scopes); err == nil {
			out["scopes"] = scopes
		}
	}

	if token.UserID != nil {
		out["user_id"] = *token.UserID
	}

	out["created_at"] = iso8601(token.CreatedAt)
	out["expires_at"] = iso8601Ptr(token.ExpiresAt)
	out["revoked"] = token.Revoked

	return out
}

// apiTokenCreatedResource is the Go port of ApiTokenCreatedResource::toArray
// (api/packages/auth/src/Http/Resources/ApiTokenCreatedResource.php): the
// create response — the token list item plus the secret, which is shown
// exactly once. The PHP's `+` array union appends the token key to the list
// item; the port sets it on the list item's map.
func apiTokenCreatedResource(issued IssuedToken) map[string]any {
	out := apiTokenResource(issued.Meta)
	out["token"] = issued.Secret

	return out
}

// iso8601 formats t the way the PHP resources' toIso8601String does, or nil
// for the zero time the PHP nullable timestamps answer null for.
func iso8601(t time.Time) *string {
	if t.IsZero() {
		return nil
	}

	formatted := t.Format(time.RFC3339)

	return &formatted
}

// iso8601Ptr formats a nullable timestamp the way the PHP resources'
// toIso8601String does, or nil for the null the PHP answers.
func iso8601Ptr(t *time.Time) *string {
	if t == nil {
		return nil
	}

	return iso8601(*t)
}

// --- agent audit log (task 101325) ----------------------------------------------

// agentAuditResource is the Go port of AgentAuditResource::toArray
// (api/packages/auth/src/Http/Resources/AgentAuditResource.php): one row
// of the agent audit log as the API shows it. The PHP nullsafe chain on
// created_at answers null for a missing timestamp; the port's iso8601
// answers nil for the zero time. The route_params column is a JSON
// object; the port answers the decoded map, null when the column carries
// none.
func agentAuditResource(row AgentAuditLog) map[string]any {
	out := map[string]any{
		"id":              row.ID,
		"token_id":        row.TokenID,
		"user_id":         row.UserID,
		"agent_name":      row.AgentName,
		"client":          row.Client,
		"user_agent":      row.UserAgent,
		"method":          row.Method,
		"route_name":      row.RouteName,
		"path":            row.Path,
		"route_params":    nil,
		"status":          row.Status,
		"dry_run":         row.DryRun,
		"idempotency_key": row.IdempotencyKey,
		"request_id":      row.RequestID,
		"duration_ms":     row.DurationMs,
		"ip":              row.IP,
		"created_at":      iso8601(row.CreatedAt),
	}

	if row.RouteParams != nil {
		out["route_params"] = row.RouteParams.V
	}

	return out
}

// --- UserGroupDetailedResource -------------------------------------------------

// newUserGroupDetailedResource is the Go port of
// UserGroupDetailedResource::toArray
// (api/packages/auth/src/Http/Resources/UserGroupDetailedResource.php): the
// group's id, name, its members' count and the members themselves (the
// UserSimpleResource shape), the parent_id, the registerable flag and the
// name_with_breadcrumbs accessor. The PHP reads the users relation, which
// the User model's SoftDeletes trait keeps free of the deleted users; the
// port carries the scope. The parent chain loads the way
// newUserGroupResource does (loadParentChain).
func newUserGroupDetailedResource(ctx context.Context, group Group) (map[string]any, error) {
	users, err := model.Related[User](&group, "users").
		Scope(compat.NotDeleted[User]()).
		Get(ctx)
	if err != nil {
		return nil, err
	}

	members := make([]map[string]any, 0, len(users))
	for _, member := range users {
		members = append(members, newUserSimpleResource(member))
	}

	if err := loadParentChain(ctx, &group); err != nil {
		return nil, err
	}

	return map[string]any{
		"id":                    group.ID,
		"name":                  group.Name,
		"users_count":           len(users),
		"users":                 members,
		"parent_id":             group.ParentID,
		"registerable":          group.Registerable,
		"name_with_breadcrumbs": group.NameWithBreadcrumbs(),
	}, nil
}

// --- UserGroupTreeResource -----------------------------------------------------

// newUserGroupTreeResource is the Go port of UserGroupTreeResource::toArray
// (api/packages/auth/src/Http/Resources/UserGroupTreeResource.php): the
// UserGroupResource's fields plus the subgroups — the group's children,
// each rendered the same way, so the tree nests as deep as the hierarchy
// goes. The PHP queries the children fresh per group and filters them to
// the groups the user belongs to for a list-self user; the caller
// (groupTreePaginator in handlers_user_groups_read.go) pre-filters the
// rendered set the same way and indexes the children by parent in byParent.
// The path set carries the groups on the current recursion branch, the
// cycle guard the PHP recursion lacks — a corrupt cycle ends instead of
// overflowing the stack (see port/packages/auth/deviations.md).
func newUserGroupTreeResource(ctx context.Context, group Group, byParent map[int64][]Group, path map[int64]bool) (map[string]any, error) {
	fields, err := newUserGroupResource(ctx, group)
	if err != nil {
		return nil, err
	}

	path[group.ID] = true

	subgroups := make([]map[string]any, 0, len(byParent[group.ID]))
	for _, child := range byParent[group.ID] {
		if path[child.ID] {
			continue
		}

		subgroup, err := newUserGroupTreeResource(ctx, child, byParent, path)
		if err != nil {
			return nil, err
		}

		subgroups = append(subgroups, subgroup)
	}

	delete(path, group.ID)

	fields["subgroups"] = subgroups

	return fields, nil
}
