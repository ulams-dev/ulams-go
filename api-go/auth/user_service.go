package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/hash"
	"go.laravel.com/pagination"
	"go.laravel.com/web"

	"app/compat"
	"app/contracts"
	"app/core"
	"app/permissions"
	"app/tenancy"
)

// This file ports Ulams\Auth\Services\UserService
// (api/packages/auth/src/Services/UserService.php), the user service the
// HTTP handlers call: the user create, update, login, impersonate, avatar,
// search, additional-fields, email-anonymisation and profile-deletion
// operations. The PHP service takes the UserRepositoryContract by injection;
// the Go port holds the package's UserRepository. Every function takes
// context.Context first, so the tenant's database flows through. See
// port/packages/auth/deviations.md.

// UserClass is the PHP class name the model-fields metadata keys the auth
// user's additional fields under: Ulams\Auth\Models\User, the class
// UserService::updateAdditionalFieldsFromRequest passes to
// ModelFields::getFieldsMetadata.
const UserClass = `Ulams\Auth\Models\User`

// ServiceError is an error an auth service answers: the PHP services throw
// plain Exceptions and AuthorizationException, and the HTTP handlers map
// them to 422 and 401 (LoginApiController answers every Exception with 422,
// AuthApiController maps AuthorizationException to 401 and
// DeletionTokenExpiredException renders 401). The Go port carries the
// message and the status the handler answers, so the handlers render the
// same body; StatusCode lets web.Fail answer the status.
type ServiceError struct {
	// Message is the visitor-facing message, the PHP exception's message.
	Message string
	// Status is the HTTP status the PHP handler answers for the error.
	Status int
}

// Error answers the message the error carries.
func (e *ServiceError) Error() string {
	return e.Message
}

// StatusCode answers the HTTP status the PHP handler answers, so web.Fail
// renders the error with it.
func (e *ServiceError) StatusCode() int {
	return e.Status
}

// UserService is the Go port of Ulams\Auth\Services\UserService.
type UserService struct {
	repo *UserRepository
}

// NewUserService builds the user service over the package's user
// repository, the Go counterpart of the container's injection.
func NewUserService() *UserService {
	return &UserService{repo: NewUserRepository()}
}

// Create is the Go port of UserService::create: it stores the user the DTO
// describes, marks the email verified and dispatches AccountConfirmed when
// the DTO carries the verified flag, and syncs the user's roles. The PHP
// version sets $attributes['remember_token'] = Str::random(10) but passes
// getUserAttributes() — not $attributes — to the repository's create, so
// the remember token is dead code; the Go port reproduces the behaviour,
// not the dead assignment (see port/packages/auth/deviations.md).
func (s *UserService) Create(ctx context.Context, dto UserSaveDto) (User, error) {
	attributes, err := dto.UserAttributes(ctx)
	if err != nil {
		return User{}, err
	}

	user, err := s.repo.Create(ctx, attributes)
	if err != nil {
		return User{}, err
	}

	// The is_active column carries the PHP default true through the model's
	// db:",default" tag: model.Create omits a column whose field holds its
	// zero value so the database default applies, and Go cannot tell an
	// explicit false from an omitted field (the framework's models docs
	// recommend a pointer for that; the shared model keeps the bool). A user
	// the DTO marks inactive — the registration's
	// account_must_be_enabled_by_admin branch — therefore needs the explicit
	// update, the same workaround the test helper carries.
	if !dto.IsActive {
		if _, err := db.Exec(ctx, "update users set is_active = false where id = ?", user.ID); err != nil {
			return User{}, err
		}

		user.IsActive = false
	}

	if dto.Verified {
		if err := s.markEmailAsVerified(ctx, &user); err != nil {
			return User{}, err
		}

		event.Dispatch(ctx, AccountConfirmed{User: user.User})
	}

	if err := permissions.SyncRoles(ctx, &user.User, dto.Roles...); err != nil {
		return User{}, err
	}

	return user, nil
}

// CreateWithSettings is the Go port of UserService::createWithSettings: it
// creates the user and replaces its settings with the settings DTO's.
func (s *UserService) CreateWithSettings(ctx context.Context, dto UserSaveDto, settings UserUpdateSettingsDto) (User, error) {
	user, err := s.Create(ctx, dto)
	if err != nil {
		return User{}, err
	}

	if _, err := s.repo.PutSettingsUsingDto(ctx, &user, settings); err != nil {
		return User{}, err
	}

	return user, nil
}

// Update is the Go port of UserService::update: it writes the DTO's
// attributes onto the user and syncs the roles. The PHP version returns the
// original (stale) model; the Go port answers the refreshed row the
// repository's update answers (see port/packages/auth/deviations.md).
func (s *UserService) Update(ctx context.Context, user *User, dto UserSaveDto) (User, error) {
	attributes, err := dto.UserAttributes(ctx)
	if err != nil {
		return User{}, err
	}

	updated, err := s.repo.Update(ctx, attributes, user.ID)
	if err != nil {
		return User{}, err
	}

	if err := permissions.SyncRoles(ctx, &updated.User, dto.Roles...); err != nil {
		return User{}, err
	}

	return updated, nil
}

// PutUsingDto is the Go port of UserService::putUsingDto: it writes the
// admin update DTO's data onto the user with the id and applies the admin
// columns — the email_verified flag and the roles. The PHP version keys the
// admin behaviour on $dto instanceof AdminUserUpdateDto; the Go port takes
// the admin DTO directly, the only DTO the admin user controller builds
// (see port/packages/auth/deviations.md).
func (s *UserService) PutUsingDto(ctx context.Context, dto AdminUserUpdateDto, id int64) (User, error) {
	data, err := dto.Attributes(ctx)
	if err != nil {
		return User{}, err
	}

	user, err := s.repo.Update(ctx, data, id)
	if err != nil {
		return User{}, err
	}

	if err := s.applyAdminUpdate(ctx, &user, dto.EmailVerified, dto.Roles, dto.RolesSet); err != nil {
		return User{}, err
	}

	return user, nil
}

// PatchUsingDto is the Go port of UserService::patchUsingDto: the PUT
// variant gated on the keys DTO — the roles sync runs only when the keys
// DTO marks roles present, the PHP $keysDto->getRoles() check.
func (s *UserService) PatchUsingDto(ctx context.Context, dto AdminUserUpdateDto, keys AdminUserUpdateKeysDto, id int64) (User, error) {
	data, err := dto.Attributes(ctx)
	if err != nil {
		return User{}, err
	}

	user, err := s.repo.Update(ctx, data, id)
	if err != nil {
		return User{}, err
	}

	if err := s.applyAdminUpdate(ctx, &user, dto.EmailVerified, dto.Roles, dto.RolesSet && keys.Roles); err != nil {
		return User{}, err
	}

	return user, nil
}

// applyAdminUpdate is the admin branch of putUsingDto and patchUsingDto:
// the email_verified flag verifies or un-verifies the user's email —
// dispatching AccountConfirmed when it turns verified — and the roles sync
// when the caller passes rolesSet.
func (s *UserService) applyAdminUpdate(ctx context.Context, user *User, emailVerified *bool, roles []string, rolesSet bool) error {
	if emailVerified != nil {
		if *emailVerified && !user.EmailVerified() {
			if err := s.markEmailAsVerified(ctx, user); err != nil {
				return err
			}

			event.Dispatch(ctx, AccountConfirmed{User: user.User})
		}

		if !*emailVerified {
			updated, err := s.repo.Update(ctx, map[string]any{"email_verified_at": nil}, user.ID)
			if err != nil {
				return err
			}

			*user = updated
		}
	}

	if rolesSet {
		if err := permissions.SyncRoles(ctx, &user.User, roles...); err != nil {
			return err
		}
	}

	return nil
}

// markEmailAsVerified is the Go port of Laravel's MustVerifyEmail
// markEmailAsVerified: it stamps email_verified_at with the current time,
// writes the row and keeps the model fresh with the refreshed row.
func (s *UserService) markEmailAsVerified(ctx context.Context, user *User) error {
	updated, err := s.repo.Update(ctx, map[string]any{"email_verified_at": date.Now(ctx)}, user.ID)
	if err != nil {
		return err
	}

	*user = updated

	return nil
}

// Login is the Go port of UserService::login: it verifies the credentials,
// auto-verifies a superadmin's unverified email, rejects an unverified or a
// deactivated account and dispatches the Login event. The PHP version
// throws plain Exceptions; the Go port answers *ServiceError values the
// login handler renders as the 422 the PHP controller answers (see
// port/packages/auth/deviations.md).
func (s *UserService) Login(ctx context.Context, email, password string) (User, error) {
	user, err := s.repo.FindByEmail(ctx, email)
	if err != nil {
		return User{}, err
	}

	if user == nil || !hash.Check(password, user.Password) {
		return User{}, &ServiceError{Message: "Invalid credentials", Status: http.StatusUnprocessableEntity}
	}

	// The superadmin auto-verification: an unverified superadmin email turns
	// verified on login, the PHP checkIfSuperadmin branch.
	if !user.EmailVerified() && checkIfSuperadmin(emailForVerification(user)) {
		if err := s.markEmailAsVerified(ctx, user); err != nil {
			return User{}, err
		}

		event.Dispatch(ctx, AccountConfirmed{User: user.User})
	}

	if !user.EmailVerified() {
		return User{}, &ServiceError{Message: "Email not validated", Status: http.StatusUnprocessableEntity}
	}

	if !user.IsActive {
		return User{}, &ServiceError{Message: "User account has been deactivated", Status: http.StatusUnprocessableEntity}
	}

	event.Dispatch(ctx, LoginEvent{User: user.User})

	return *user, nil
}

// checkIfSuperadmin is the Go port of UserService::checkIfSuperadmin:
// whether the email is one of the configured superadmins. The PHP config
// reads config('ulams_auth.superadmins'), the env AUTH_SUPERADMIN_EMAIL;
// the Go port reads the environment at registration into superadminEmails,
// the way the compat package reads its language settings (see
// port/packages/auth/deviations.md).
func checkIfSuperadmin(email string) bool {
	if email == "" {
		return false
	}

	for _, superadmin := range superadminEmails {
		if superadmin == email {
			return true
		}
	}

	return false
}

// emailForVerification is the Go counterpart of the User's
// getEmailForVerification: the user's email, the empty string when the user
// carries none (Laravel's MustVerifyEmail default answers the email
// attribute).
func emailForVerification(user *User) string {
	if user.Email == nil {
		return ""
	}

	return *user.Email
}

// Impersonate is the Go port of UserService::impersonate: it finds the user
// with the id, dispatches the Impersonate event and answers the user. The
// PHP version asserts the found user is an AuthUser — a missing id fails
// the assert; the Go port answers the not-found error (see
// port/packages/auth/deviations.md).
func (s *UserService) Impersonate(ctx context.Context, id int64) (User, error) {
	user, err := s.repo.Find(ctx, id)
	if err != nil {
		return User{}, err
	}

	if user == nil {
		return User{}, &db.NotFoundError{Table: "users"}
	}

	event.Dispatch(ctx, ImpersonateEvent{User: user.User})

	return *user, nil
}

// UploadAvatar is the Go port of UserService::uploadAvatar: it stores the
// avatar on the tenant's disk and points the user's path_avatar at it. The
// avatar is either an uploaded file — stored under avatars/<user id> with
// the slugified client name and the file's detected extension, the
// FileHelper::getFilePath behaviour — or the path string of a file already
// on the tenant's disk, which the admin request's FileOrStringRule has
// validated; the string is stored as the path as-is, the getFilePath string
// branch. A value that is neither is stored as a null path, the null
// getFilePath answers for it. A replacing upload removes the user's
// previous avatar file; the PHP version leaves it (see
// port/packages/auth/deviations.md).
func (s *UserService) UploadAvatar(ctx context.Context, user *User, avatar any) (User, error) {
	stored, err := avatarFilePath(ctx, user.ID, avatar)
	if err != nil {
		return User{}, err
	}

	var value any
	if stored != nil {
		value = *stored
	}

	if stored != nil && user.PathAvatar != nil && *user.PathAvatar != "" && *user.PathAvatar != *stored {
		s.forgetAvatarFile(ctx, *user.PathAvatar)
	}

	updated, err := s.repo.Update(ctx, map[string]any{"path_avatar": value}, user.ID)
	if err != nil {
		return User{}, err
	}

	return updated, nil
}

// avatarFilePath is the Go counterpart of FileHelper::getFilePath
// (api/packages/files/src/Helpers/FileHelper.php): the path the avatar is
// stored at. An uploaded file is stored on the tenant's disk under
// avatars/<userID> with the slugified client name and the file's detected
// extension; a string is the path as-is — the request's FileOrStringRule
// has validated that the file exists on the tenant's disk and that the path
// carries the avatars/<userID> prefix; anything else answers nil, the null
// the PHP getFilePath answers for a value that is neither.
func avatarFilePath(ctx context.Context, userID int64, avatar any) (*string, error) {
	switch a := avatar.(type) {
	case *web.Upload:
		disk, err := tenancy.Disk(ctx)
		if err != nil {
			return nil, err
		}

		stored, err := a.StoreAs(ctx, disk, avatarDirectory(userID), avatarFileName(a))
		if err != nil {
			return nil, err
		}

		return &stored, nil
	case string:
		return &a, nil
	default:
		return nil, nil
	}
}

// forgetAvatarFile removes the user's previous avatar file from the tenant's
// disk when an upload replaces it. A file that is already gone is left
// alone — the disk's delete succeeds for it — and the deletion is
// best-effort: the upload succeeded, and a failed cleanup does not fail the
// request, the way the settings package's theme logo forget step works.
func (s *UserService) forgetAvatarFile(ctx context.Context, oldPath string) {
	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return
	}

	_ = disk.Delete(ctx, oldPath)
}

// DeleteAvatar is the Go port of UserService::deleteAvatar: it deletes the
// user's avatar file from the tenant's disk — the Storage::delete call — and
// clears path_avatar, answering whether a path was deleted. The PHP version
// answers the Storage::delete result; the Go disk answers an error for a
// failed deletion and succeeds for a file that is already gone.
func (s *UserService) DeleteAvatar(ctx context.Context, user *User) (bool, error) {
	if user.PathAvatar == nil || *user.PathAvatar == "" {
		return false, nil
	}

	disk, err := tenancy.Disk(ctx)
	if err != nil {
		return false, err
	}

	if err := disk.Delete(ctx, *user.PathAvatar); err != nil {
		return false, err
	}

	if _, err := s.repo.Update(ctx, map[string]any{"path_avatar": nil}, user.ID); err != nil {
		return false, err
	}

	return true, nil
}

// Search is the Go port of UserService::search: the users the criteria
// match, within the pagination DTO's skip and limit.
func (s *UserService) Search(ctx context.Context, dto core.CriteriaDto[User], page core.PaginationDto) ([]User, error) {
	return s.repo.SearchByCriteria(ctx, dto.Criteria, page.Skip, page.Limit)
}

// SearchAndPaginate is the Go port of UserService::searchAndPaginate: one
// page of the users the criteria match, ordered by the order DTO. The PHP
// version restricts the selected columns (makeColumns) and loads the roles
// and permissions relations (makeRelations); the framework hydrates the
// full model, so the columns parameter has no counterpart and the relations
// load through the model's relation fields (see
// port/packages/auth/deviations.md). A perPage of zero or less falls back
// to compat.DefaultPerPage, the PHP config('app.paginate_count').
func (s *UserService) SearchAndPaginate(ctx context.Context, dto core.CriteriaDto[User], perPage, page int, order *core.OrderDto) (*pagination.Paginator[User], error) {
	if perPage <= 0 {
		perPage = compat.DefaultPerPage
	}

	q := s.repo.QueryWithAppliedCriteria(dto.Criteria)

	if order != nil && order.OrderBy != nil && *order.OrderBy != "" {
		direction := db.Asc
		if order.Order != nil && *order.Order != "" {
			parsed, err := db.ParseDirection(*order.Order)
			if err != nil {
				return nil, err
			}

			direction = parsed
		}

		q = q.OrderByDirection(*order.OrderBy, direction)
	}

	return q.Paginate(ctx, pagination.Page{Number: page, Size: perPage})
}

// UpdateAdditionalFieldsFromRequest is the Go port of
// UserService::updateAdditionalFieldsFromRequest: it writes the request's
// values for the user's additional fields. The PHP version reads the field
// metadata and updates the user row — the ModelFields trait's fill and save
// move the additional-field keys into the model_fields_values table. The Go
// port goes through the contracts.ModelFields interface: it reads the
// field names, keeps the request values the map names and writes them with
// SetValuesForUser (see port/packages/auth/deviations.md).
func (s *UserService) UpdateAdditionalFieldsFromRequest(ctx context.Context, user *User, values map[string]any) error {
	modelFields, err := contracts.Use[contracts.ModelFields](ctx)
	if err != nil {
		return err
	}

	meta, err := modelFields.FieldTypes(ctx, UserClass)
	if err != nil {
		return err
	}

	additional := make(map[string]string, len(values))
	for name, value := range values {
		field, ok := meta[name]
		if !ok {
			continue
		}

		additional[name] = fieldValueString(value, field)
	}

	return modelFields.SetValuesForUser(ctx, user.ID, additional)
}

// fieldValueString answers the stored value of one additional field: the
// ModelFields trait's convertValueForFill — a JSON field is JSON-encoded, a
// boolean becomes "true" or "", and anything else its string form. The Go
// port keeps the same shapes.
func fieldValueString(value any, field contracts.FieldMeta) string {
	switch field.Type {
	case MetaFieldTypeJSON:
		encoded, err := json.Marshal(value)
		if err != nil {
			return ""
		}

		return string(encoded)
	case MetaFieldTypeBoolean:
		if truthy(value) {
			return "true"
		}

		return ""
	default:
		if value == nil {
			return ""
		}

		if text, ok := value.(string); ok {
			return text
		}

		encoded, err := json.Marshal(value)
		if err != nil {
			return ""
		}

		return string(encoded)
	}
}

// AnonymiseEmail is the Go port of UserService::anonymiseEmail: it rewrites
// the user's email as <email>+deleted+<timestamp>, the write the
// EmailAnonymisation listener runs when the account is deleted.
func (s *UserService) AnonymiseEmail(ctx context.Context, user *User) error {
	email := ""
	if user.Email != nil {
		email = *user.Email
	}

	email += "+deleted+" + strconv.FormatInt(date.Now(ctx).Unix(), 10)

	_, err := s.repo.Update(ctx, map[string]any{"email": email}, user.ID)

	return err
}

// AssignableUsers is the Go port of the deprecated
// UserService::assignableUsers: the users assignable by the given role, one
// page of them. It builds the assignable DTO and delegates to
// AssignableUsersWithCriteria.
func (s *UserService) AssignableUsers(ctx context.Context, assignableBy string, perPage, page int) (*pagination.Paginator[User], error) {
	dto := core.NewCriteriaDto[User]([]core.Criterion[User]{NewAssignableByCriterion(assignableBy)})

	return s.AssignableUsersWithCriteria(ctx, dto, perPage, page, nil)
}

// AssignableUsersWithCriteria is the Go port of
// UserService::assignableUsersWithCriteria: the tutor-assignable users the
// criteria match, one page of them.
func (s *UserService) AssignableUsersWithCriteria(ctx context.Context, dto core.CriteriaDto[User], perPage, page int, order *core.OrderDto) (*pagination.Paginator[User], error) {
	return s.SearchAndPaginate(ctx, dto, perPage, page, order)
}

// InitProfileDeletion is the Go port of UserService::initProfileDeletion:
// it stores the encrypted deletion token — the current time plus one hour,
// the PHP Crypt::encrypt(Carbon::now()->addHour()) — on the user's
// delete_user_token column and dispatches AccountDeletionRequested. The PHP
// token encrypts a serialized Carbon; the Go port encrypts an RFC 3339
// timestamp — the token stays opaque to the client either way (see
// port/packages/auth/deviations.md).
func (s *UserService) InitProfileDeletion(ctx context.Context, user *User, returnUrl string) (*User, error) {
	expiresAt := date.Now(ctx).Add(time.Hour)

	token, err := crypt.EncryptString(ctx, expiresAt.Format(time.RFC3339))
	if err != nil {
		return nil, err
	}

	updated, err := s.repo.Update(ctx, map[string]any{"delete_user_token": token}, user.ID)
	if err != nil {
		return nil, err
	}

	event.Dispatch(ctx, AccountDeletionRequested{User: updated.User, ReturnURL: returnUrl, Token: token})

	return &updated, nil
}

// DeletionTokenExpired is the Go port of
// Ulams\Auth\Exceptions\DeletionTokenExpiredException: the exception
// confirmDeletionProfile throws for an invalid, missing or expired token.
// The PHP exception renders 401 with its message; the Go port carries the
// same status and the PHP default message.
func DeletionTokenExpired(message string) error {
	if message == "" {
		message = "Deletion token has expired"
	}

	return &ServiceError{Message: message, Status: http.StatusUnauthorized}
}

// ConfirmDeletionProfile is the Go port of
// UserService::confirmDeletionProfile: it verifies the deletion token —
// decrypting it, comparing it with the user's delete_user_token and
// checking it has not expired — and soft-deletes the user. The PHP version
// throws DeletionTokenExpiredException; the Go port answers the same error
// (see port/packages/auth/deviations.md).
func (s *UserService) ConfirmDeletionProfile(ctx context.Context, userID int64, token string) error {
	decrypted, err := crypt.DecryptString(ctx, token)
	if err != nil {
		return DeletionTokenExpired("Deletion token is invalid")
	}

	expiredAt, err := time.Parse(time.RFC3339, decrypted)
	if err != nil {
		return DeletionTokenExpired("Deletion token is invalid")
	}

	user, err := s.repo.Find(ctx, userID)
	if err != nil {
		return err
	}

	if user == nil || user.DeleteUserToken == nil || *user.DeleteUserToken != token {
		return DeletionTokenExpired("Deletion token is invalid")
	}

	if !expiredAt.After(date.Now(ctx)) {
		return DeletionTokenExpired("")
	}

	return compat.SoftDelete(ctx, user)
}

// AdminUserUpdateDto is the Go port of Ulams\Auth\Dtos\Admin\UserUpdateDto
// (api/packages/auth/src/Dtos/Admin/UserUpdateDto.php): the admin user
// update payload — the profile columns the base UserUpdateDto carries plus
// email, password, is_active, roles and email_verified. Task 101302 ported
// the base DTO family; the admin variant lands here because the user
// service's putUsingDto and patchUsingDto need it (see
// port/packages/auth/deviations.md).
type AdminUserUpdateDto struct {
	UserUpdateDto

	// Email is the email the request names; nil when it carries none.
	Email *string
	// Password is the plain-text password; Attributes hashes it, the PHP
	// admin toArray's Hash::make.
	Password *string
	// IsActive is the is_active flag the request names; nil when it carries
	// none.
	IsActive *bool
	// Roles are the roles the request names; RolesSet distinguishes a
	// present null from an absent key, the PHP getRoles() !== null check.
	Roles    []string
	RolesSet bool
	// EmailVerified is the email_verified flag the request names; nil when
	// it carries none.
	EmailVerified *bool
}

// Attributes is the Go port of the admin UserUpdateDto::toArray: the base
// profile columns plus email, the hashed password and is_active, each
// filtered to the keys the request carried — the PHP extendToArray entries
// the ExtendableDto keys filter keeps. The password is hashed, the PHP
// toArray's Hash::make.
func (d AdminUserUpdateDto) Attributes(ctx context.Context) (map[string]any, error) {
	data := map[string]any{}

	if base, ok := d.UserUpdateDto.ToArray().(map[string]any); ok {
		for key, value := range base {
			data[key] = value
		}
	}

	if d.Keys["email"] {
		data["email"] = d.Email
	}

	if d.Keys["password"] {
		if d.Password != nil && *d.Password != "" {
			hashed, err := hash.Make(ctx, *d.Password)
			if err != nil {
				return nil, err
			}

			data["password"] = hashed
		} else {
			data["password"] = nil
		}
	}

	if d.Keys["is_active"] {
		data["is_active"] = d.IsActive
	}

	return data, nil
}

// AdminUserUpdateFromRequest builds the admin DTO from the request, the Go
// port of Admin\UserUpdateDto::instantiateFromRequest: the base profile
// columns plus email, roles, password, email_verified and is_active.
func AdminUserUpdateFromRequest(r *web.Request) (AdminUserUpdateDto, error) {
	base, err := UserUpdateFromRequest(r)
	if err != nil {
		return AdminUserUpdateDto{}, err
	}

	dto := AdminUserUpdateDto{UserUpdateDto: base}

	body, err := r.Bind[map[string]any]()
	if err != nil {
		return AdminUserUpdateDto{}, err
	}

	if value, ok := body["email"]; ok {
		dto.Email = anyString(value)
	}

	if value, ok := body["roles"]; ok {
		dto.RolesSet = true
		dto.Roles = anyStrings(value)
	}

	if value, ok := body["password"]; ok {
		dto.Password = anyString(value)
	}

	if value, ok := body["is_active"]; ok {
		dto.IsActive = anyBool(value)
	}

	if value, ok := body["email_verified"]; ok {
		dto.EmailVerified = anyBool(value)
	}

	return dto, nil
}

// AdminUserUpdateKeysDto is the Go port of
// Ulams\Auth\Dtos\Admin\UserUpdateKeysDto
// (api/packages/auth/src/Dtos/Admin/UserUpdateKeysDto.php): which update
// columns the request carried — the base keys plus email, roles and
// password.
type AdminUserUpdateKeysDto struct {
	UserUpdateKeysDto

	// Email marks the request carried the email key.
	Email bool
	// Roles marks the request carried the roles key.
	Roles bool
	// Password marks the request carried the password key.
	Password bool
}

// AdminUserUpdateKeysFromRequest builds the keys DTO from the request, the
// Go port of Admin\UserUpdateKeysDto::instantiateFromRequest: each column's
// presence — whether the request body carries the key.
func AdminUserUpdateKeysFromRequest(r *web.Request) (AdminUserUpdateKeysDto, error) {
	base, err := UserUpdateKeysFromRequest(r)
	if err != nil {
		return AdminUserUpdateKeysDto{}, err
	}

	body, err := r.Bind[map[string]any]()
	if err != nil {
		return AdminUserUpdateKeysDto{}, err
	}

	keys := AdminUserUpdateKeysDto{UserUpdateKeysDto: base}

	_, keys.Email = body["email"]
	_, keys.Roles = body["roles"]
	_, keys.Password = body["password"]

	return keys, nil
}

// anyString answers a request value as a *string, nil for a null or an
// absent value.
func anyString(value any) *string {
	switch typed := value.(type) {
	case string:
		return &typed
	case nil:
		return nil
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return nil
		}

		text := string(encoded)

		return &text
	}
}

// anyStrings answers a request value as a []string.
func anyStrings(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		items := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				items = append(items, text)
			}
		}

		return items
	default:
		return nil
	}
}

// anyBool answers a request value as a *bool, nil for a null or an absent
// value.
func anyBool(value any) *bool {
	switch typed := value.(type) {
	case bool:
		return &typed
	case nil:
		return nil
	default:
		return nil
	}
}

// truthy answers the PHP truthiness of a request value: false for nil, the
// empty string, "false", "0", 0 and the empty list; true otherwise.
func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != "" && typed != "false" && typed != "0"
	case float64:
		return typed != 0
	case int:
		return typed != 0
	case []any:
		return len(typed) > 0
	default:
		return true
	}
}