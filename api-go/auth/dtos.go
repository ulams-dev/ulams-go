package auth

import (
	"context"
	"strconv"
	"time"

	fauth "go.laravel.com/auth"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/schema"
	"go.laravel.com/web"

	"app/contracts"
	"app/core"
	"app/models"
	"app/permissions"
)

// This file ports the auth package's DTOs
// (api/packages/auth/src/Dtos): the request-built payloads the user and
// group services and the user and group list filters work with. Each DTO is
// a Go struct implementing the core DtoContract (ToArray) with a
// package-level constructor reading the request, the Go counterpart of the
// PHP InstantiateFromRequest contract (the core dtos.go pattern: a Go
// interface cannot carry a constructor, so the port keeps constructors as
// functions). See port/packages/auth/deviations.md.

// UserClassType is the PHP class name of the auth User model
// (Ulams\Auth\Models\User): the identifier the model-fields package stores
// in its metadata's class_type column, the Go counterpart of the PHP
// ModelFields::getFieldsMetadata(AuthUser::class) call the user filter
// reads.
const UserClassType = `Ulams\Auth\Models\User`

// The MetaFieldTypeEnum values, the Go ports of
// Ulams\ModelFields\Enum\MetaFieldTypeEnum: the additional-field types the
// model-fields package's metadata carries. The model-fields package is not
// ported yet; its own task ports the enum, and the contracts.ModelFields
// metadata carries these strings until then.
const (
	MetaFieldTypeBoolean = "boolean"
	MetaFieldTypeNumber  = "number"
	MetaFieldTypeVarchar = "varchar"
	MetaFieldTypeText    = "text"
	MetaFieldTypeJSON    = "json"
)

// UserSaveDto is the Go port of Ulams\Auth\Dtos\UserSaveDto: the payload
// the admin user create and update carry — the user's names, contact
// details, password, active flag, roles and verified flag. The PHP class
// keeps its fields private behind getters; the Go port exports them.
type UserSaveDto struct {
	FirstName string
	LastName  string
	Email     *string
	Phone     *string
	// Password is the plain-text password; UserAttributes hashes it, the
	// PHP getPassword()'s Hash::make.
	Password *string
	IsActive bool
	Roles    []string
	Verified bool
}

var _ core.DtoContract = UserSaveDto{}

// userSaveInput is the request body UserSaveFromRequest binds: the PHP
// instantiateFromRequest reads the same keys with $request->input. A
// pointer field tells an absent key from a present one, the way the PHP
// input() default and the has() check do.
type userSaveInput struct {
	FirstName string    `json:"first_name"`
	LastName  string    `json:"last_name"`
	IsActive  *bool     `json:"is_active"`
	Roles     *[]string `json:"roles"`
	Email     *string   `json:"email"`
	Phone     *string   `json:"phone"`
	Password  *string   `json:"password"`
	Verified  *bool     `json:"verified"`
}

// UserSaveFromRequest builds the DTO from the request, the Go port of
// UserSaveDto::instantiateFromRequest: the first and last name, the active
// flag (default true), the roles (default the student role), the email,
// the phone, the password and the verified flag (default false). The PHP
// version never fails; the Go port answers the body binding's error (see
// port/packages/auth/deviations.md).
func UserSaveFromRequest(r *web.Request) (UserSaveDto, error) {
	input, err := r.Bind[userSaveInput]()
	if err != nil {
		return UserSaveDto{}, err
	}

	dto := UserSaveDto{
		FirstName: input.FirstName,
		LastName:  input.LastName,
		Email:     input.Email,
		Phone:     input.Phone,
		Password:  input.Password,
		IsActive:  true,
		Roles:     []string{string(core.UserRoleStudent)},
		Verified:  false,
	}

	if input.IsActive != nil {
		dto.IsActive = *input.IsActive
	}

	if input.Roles != nil {
		dto.Roles = *input.Roles
	}

	if input.Verified != nil {
		dto.Verified = *input.Verified
	}

	return dto, nil
}

// UserAttributes is the Go port of UserSaveDto::getUserAttributes: the
// user's columns the repository's create and update write. The email, the
// phone and the password join the map only when the DTO carries them, the
// way the PHP truthiness checks do; the password is hashed, the PHP
// getPassword()'s Hash::make.
func (d UserSaveDto) UserAttributes(ctx context.Context) (map[string]any, error) {
	attributes := map[string]any{
		"first_name": d.FirstName,
		"last_name":  d.LastName,
		"is_active":  d.IsActive,
	}

	if d.Email != nil && *d.Email != "" {
		attributes["email"] = *d.Email
	}

	if d.Phone != nil && *d.Phone != "" {
		attributes["phone"] = *d.Phone
	}

	if d.Password != nil && *d.Password != "" {
		hashed, err := hash.Make(ctx, *d.Password)
		if err != nil {
			return nil, err
		}

		attributes["password"] = hashed
	}

	return attributes, nil
}

// ToArray is the Go port of UserSaveDto::toArray: the first and the last
// name.
func (d UserSaveDto) ToArray() any {
	return map[string]any{
		"first_name": d.FirstName,
		"last_name":  d.LastName,
	}
}

// SetRoles is the Go port of UserSaveDto::setRoles.
func (d *UserSaveDto) SetRoles(roles []string) *UserSaveDto {
	d.Roles = roles

	return d
}

// SetIsActive is the Go port of UserSaveDto::setIsActive.
func (d *UserSaveDto) SetIsActive(isActive bool) {
	d.IsActive = isActive
}

// ExtendableDto is the Go port of Ulams\Auth\Dtos\ExtendableDto: a DTO
// whose fields are declared by extending constructor and toArray callables
// instead of by struct fields. The PHP class keeps the callables in static
// arrays every subclass shares (self::$constructorTypes += $types); the Go
// port keeps them on the instance — the behaviour of a single DTO is the
// same (see port/packages/auth/deviations.md).
type ExtendableDto struct {
	// ConstructorTypes maps a DTO field name to the request reader that
	// fills it, the PHP $constructorTypes.
	ConstructorTypes map[string]func(r *web.Request) any

	// ReturnTypes maps an output key to the reader that answers the field's
	// value, the PHP $returnTypes.
	ReturnTypes map[string]func(dto *ExtendableDto) any

	// Keys is the set of the request's input keys, the PHP $keys the
	// instantiateFromRequest stores; ToArray keeps only the entries whose
	// key is in it.
	Keys map[string]bool

	// Values holds the field values the constructor callables read, keyed
	// by the field name, the PHP dynamic properties $value->$key.
	Values map[string]any
}

// ExtendConstructor is the Go port of ExtendableDto::extendConstructor: it
// adds constructor callables to the DTO.
func (d *ExtendableDto) ExtendConstructor(types map[string]func(r *web.Request) any) {
	if d.ConstructorTypes == nil {
		d.ConstructorTypes = map[string]func(r *web.Request) any{}
	}

	for name, fn := range types {
		d.ConstructorTypes[name] = fn
	}
}

// ExtendToArray is the Go port of ExtendableDto::extendToArray: it adds
// toArray callables to the DTO.
func (d *ExtendableDto) ExtendToArray(types map[string]func(dto *ExtendableDto) any) {
	if d.ReturnTypes == nil {
		d.ReturnTypes = map[string]func(*ExtendableDto) any{}
	}

	for key, fn := range types {
		d.ReturnTypes[key] = fn
	}
}

// InstantiateFromRequest is the Go port of
// ExtendableDto::instantiateFromRequest: it stores the request's input keys
// in Keys and fills Values by running the constructor callables. The PHP
// version never fails; the Go port answers the body binding's error (see
// port/packages/auth/deviations.md).
func (d *ExtendableDto) InstantiateFromRequest(r *web.Request) error {
	body, err := r.Bind[map[string]any]()
	if err != nil {
		return err
	}

	d.Keys = make(map[string]bool, len(body))
	for key := range body {
		d.Keys[key] = true
	}

	d.Values = make(map[string]any, len(d.ConstructorTypes))
	for name, fn := range d.ConstructorTypes {
		d.Values[name] = fn(r)
	}

	return nil
}

// ToArray is the Go port of ExtendableDto::toArray: the returnTypes'
// values, filtered to the keys the request carried — the PHP maps the
// returnTypes over the DTO and filters by in_array($key, self::$keys).
func (d ExtendableDto) ToArray() any {
	attributes := map[string]any{}

	for key, fn := range d.ReturnTypes {
		if d.Keys[key] {
			attributes[key] = fn(&d)
		}
	}

	return attributes
}

// UserUpdateDto is the Go port of Ulams\Auth\Dtos\UserUpdateDto: the
// profile-update payload, an ExtendableDto whose fields are the user's
// profile columns. The PHP class extends ExtendableDto's constructor and
// toArray callables at the bottom of its file; the Go port registers the
// same callables in UserUpdateFromRequest.
type UserUpdateDto struct {
	ExtendableDto
}

var _ core.DtoContract = UserUpdateDto{}

// UserUpdateFromRequest builds the DTO from the request, the Go port of
// UserUpdateDto::instantiateFromRequest: it registers the profile columns'
// constructor and toArray callables and fills the DTO from the request
// body. ToArray answers only the columns the request carried, the PATCH
// semantics the ExtendableDto keys filter gives.
func UserUpdateFromRequest(r *web.Request) (UserUpdateDto, error) {
	dto := UserUpdateDto{}

	dto.ExtendConstructor(map[string]func(r *web.Request) any{
		"firstName": func(r *web.Request) any { return requestInput(r, "first_name") },
		"lastName":  func(r *web.Request) any { return requestInput(r, "last_name") },
		"age":       func(r *web.Request) any { return requestInput(r, "age") },
		"gender":    func(r *web.Request) any { return requestInput(r, "gender") },
		"country":   func(r *web.Request) any { return requestInput(r, "country") },
		"city":      func(r *web.Request) any { return requestInput(r, "city") },
		"street":    func(r *web.Request) any { return requestInput(r, "street") },
		"postcode":  func(r *web.Request) any { return requestInput(r, "postcode") },
		"phone":     func(r *web.Request) any { return requestInput(r, "phone") },
	})

	dto.ExtendToArray(map[string]func(dto *ExtendableDto) any{
		"first_name": func(d *ExtendableDto) any { return d.Values["firstName"] },
		"last_name":  func(d *ExtendableDto) any { return d.Values["lastName"] },
		"age":        func(d *ExtendableDto) any { return d.Values["age"] },
		"gender":     func(d *ExtendableDto) any { return d.Values["gender"] },
		"country":    func(d *ExtendableDto) any { return d.Values["country"] },
		"city":       func(d *ExtendableDto) any { return d.Values["city"] },
		"street":     func(d *ExtendableDto) any { return d.Values["street"] },
		"postcode":   func(d *ExtendableDto) any { return d.Values["postcode"] },
		"phone":      func(d *ExtendableDto) any { return d.Values["phone"] },
	})

	if err := dto.InstantiateFromRequest(r); err != nil {
		return UserUpdateDto{}, err
	}

	return dto, nil
}

// requestInput reads a top-level request input value the way PHP's
// $request->input($key) does: the request body's value for the key, or nil
// when the request carries none. The framework buffers the body, so the
// repeated reads the constructor callables perform are cheap.
func requestInput(r *web.Request, key string) any {
	body, err := r.Bind[map[string]any]()
	if err != nil {
		return nil
	}

	return body[key]
}

// ModelKeysDtoContract is the Go port of
// Ulams\Auth\Dtos\Contracts\ModelKeysDtoContract: a DTO that answers the
// list of the keys it marks as present.
type ModelKeysDtoContract interface {
	// KeyList answers the keys the DTO marks true, the PHP keyList: the
	// array keys of the toArray filtered to the true values.
	KeyList() []string
}

// UserUpdateKeysDto is the Go port of
// Ulams\Auth\Dtos\UserUpdateKeysDto: which profile columns the request
// carried, one bool per column — the PHP $request->has() per column.
type UserUpdateKeysDto struct {
	FirstName bool
	LastName  bool
	Age       bool
	Gender    bool
	Country   bool
	City      bool
	Street    bool
	Postcode  bool
}

var _ ModelKeysDtoContract = UserUpdateKeysDto{}

// UserUpdateKeysFromRequest builds the DTO from the request, the Go port of
// UserUpdateKeysDto::instantiateFromRequest: each column's $request->has()
// — whether the request body carries the key, a null value included.
func UserUpdateKeysFromRequest(r *web.Request) (UserUpdateKeysDto, error) {
	body, err := r.Bind[map[string]any]()
	if err != nil {
		return UserUpdateKeysDto{}, err
	}

	_, firstName := body["first_name"]
	_, lastName := body["last_name"]
	_, age := body["age"]
	_, gender := body["gender"]
	_, country := body["country"]
	_, city := body["city"]
	_, street := body["street"]
	_, postcode := body["postcode"]

	return UserUpdateKeysDto{
		FirstName: firstName,
		LastName:  lastName,
		Age:       age,
		Gender:    gender,
		Country:   country,
		City:      city,
		Street:    street,
		Postcode:  postcode,
	}, nil
}

// ToArray is the Go port of UserUpdateKeysDto::toArray: each column's
// presence flag under the PHP keys.
func (d UserUpdateKeysDto) ToArray() any {
	return map[string]any{
		"first_name": d.FirstName,
		"last_name":  d.LastName,
		"age":        d.Age,
		"gender":     d.Gender,
		"country":    d.Country,
		"city":       d.City,
		"street":     d.Street,
		"postcode":   d.Postcode,
	}
}

// KeyList is the Go port of UserUpdateKeysDto::keyList: the keys the DTO
// marks true, in the toArray order.
func (d UserUpdateKeysDto) KeyList() []string {
	keys := make([]string, 0, 8)

	for _, entry := range []struct {
		key    string
		marked bool
	}{
		{"first_name", d.FirstName},
		{"last_name", d.LastName},
		{"age", d.Age},
		{"gender", d.Gender},
		{"country", d.Country},
		{"city", d.City},
		{"street", d.Street},
		{"postcode", d.Postcode},
	} {
		if entry.marked {
			keys = append(keys, entry.key)
		}
	}

	return keys
}

// userSettingPair is one entry of the request's settings list: the
// UserUpdateSettingsDto plucks the value out of each by its key.
type userSettingPair struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

// UserUpdateSettingsDto is the Go port of
// Ulams\Auth\Dtos\UserUpdateSettingsDto: the user's settings as a key →
// value map. The PHP class wraps a Ramsey TypedMap with string keys and
// rejects any other key type; the Go port's map[string]any carries the
// same shape and the type enforces the check.
type UserUpdateSettingsDto struct {
	// Settings maps each setting's key to its value.
	Settings map[string]any
}

var _ core.DtoContract = UserUpdateSettingsDto{}

// UserUpdateSettingsFromRequest builds the DTO from the request, the Go
// port of UserUpdateSettingsDto::instantiateFromRequest: it plucks the
// value out of each entry of the request's settings list by its key, the
// PHP Arr::pluck($request->input('settings'), 'value', 'key'). A request
// that carries no settings answers the empty map.
func UserUpdateSettingsFromRequest(r *web.Request) (UserUpdateSettingsDto, error) {
	input, err := r.Bind[struct {
		Settings []userSettingPair `json:"settings"`
	}]()
	if err != nil {
		return UserUpdateSettingsDto{}, err
	}

	settings := make(map[string]any, len(input.Settings))
	for _, pair := range input.Settings {
		settings[pair.Key] = pair.Value
	}

	return UserUpdateSettingsDto{Settings: settings}, nil
}

// ToArray is the Go port of UserUpdateSettingsDto::toArray: the settings
// map.
func (d UserUpdateSettingsDto) ToArray() any {
	return d.Settings
}

// UserUpdateInterestsDto is the Go port of
// Ulams\Auth\Dtos\UserUpdateInterestsDto: the interests (category ids) a
// user update sets. The PHP class wraps a Ramsey Set of integers, which
// deduplicates; the Go port carries the deduplicated id list.
type UserUpdateInterestsDto struct {
	// Interests is the list of category ids, deduplicated the way the PHP
	// Set does.
	Interests []int64
}

var _ core.DtoContract = UserUpdateInterestsDto{}

// UserUpdateInterestsFromRequest builds the DTO from the request, the Go
// port of UserUpdateInterestsDto::instantiateFromRequest: the request's
// interests list, deduplicated. A request that carries no interests
// answers the empty list, the PHP input('interests', []) default.
func UserUpdateInterestsFromRequest(r *web.Request) (UserUpdateInterestsDto, error) {
	input, err := r.Bind[struct {
		Interests []int64 `json:"interests"`
	}]()
	if err != nil {
		return UserUpdateInterestsDto{}, err
	}

	seen := make(map[int64]bool, len(input.Interests))
	interests := make([]int64, 0, len(input.Interests))
	for _, id := range input.Interests {
		if !seen[id] {
			seen[id] = true
			interests = append(interests, id)
		}
	}

	return UserUpdateInterestsDto{Interests: interests}, nil
}

// ToArray is the Go port of UserUpdateInterestsDto::toArray: the interest
// id list.
func (d UserUpdateInterestsDto) ToArray() any {
	return d.Interests
}

// UserUpdateAuthDataDto is the Go port of
// Ulams\Auth\Dtos\UserUpdateAuthDataDto: the email a user update sets.
type UserUpdateAuthDataDto struct {
	// Email is the new email address.
	Email string
}

var _ core.DtoContract = UserUpdateAuthDataDto{}

// UserUpdateAuthDataFromRequest builds the DTO from the request, the Go
// port of UserUpdateAuthDataDto::instantiateFromRequest.
func UserUpdateAuthDataFromRequest(r *web.Request) (UserUpdateAuthDataDto, error) {
	input, err := r.Bind[struct {
		Email string `json:"email"`
	}]()
	if err != nil {
		return UserUpdateAuthDataDto{}, err
	}

	return UserUpdateAuthDataDto{Email: input.Email}, nil
}

// ToArray is the Go port of UserUpdateAuthDataDto::toArray.
func (d UserUpdateAuthDataDto) ToArray() any {
	return map[string]any{"email": d.Email}
}

// UserFilterCriteriaDto is the Go port of
// Ulams\Auth\Dtos\UserFilterCriteriaDto: the criteria the admin user list
// runs with, built from the request's query parameters. It embeds the core
// CriteriaDto, the way the PHP class extends the core CriteriaDto.
type UserFilterCriteriaDto struct {
	core.CriteriaDto[User]
}

var _ core.DtoContract = UserFilterCriteriaDto{}

// UserFilterCriteriaFromRequest builds the DTO from the request, the Go
// port of UserFilterCriteriaDto::instantiateFromRequest: the service users
// are always hidden; the search, role, status, onboarding and period
// parameters add their criteria when the request carries them; the last
// login criteria join when the notifications table exists; and the
// additional-field parameters add a criterion per field the model-fields
// metadata names, typed by the field's type. The PHP version reads the
// additional-field metadata through the ModelFields facade and never fails;
// the Go port reads it through the contracts.ModelFields interface and
// answers the missing-provider error until the model-fields package is
// ported (port/CONTRACTS.md).
func UserFilterCriteriaFromRequest(ctx context.Context, r *web.Request) (UserFilterCriteriaDto, error) {
	criteria := []core.Criterion[User]{NewHideServiceUsersCriterion()}

	q := r.URL.Query()

	if search := q.Get("search"); search != "" {
		criteria = append(criteria, core.NewUserSearchCriterion[User](search))
	}

	if roles, ok := q["role"]; ok && len(roles) > 0 {
		roleCriterion, err := core.NewRoleCriterion[User](ctx, roles[0])
		if err != nil {
			return UserFilterCriteriaDto{}, err
		}

		criteria = append(criteria, roleCriterion)
	}

	if statuses, ok := q["status"]; ok && len(statuses) > 0 {
		criteria = append(criteria, core.NewEqualCriterion[User]("is_active", statuses[0]))
	}

	if onboardings, ok := q["onboarding"]; ok && len(onboardings) > 0 {
		if phpTruthy(onboardings[0]) {
			criteria = append(criteria, core.NewHasCriterion[User, CategoryInterest]("interests", nil))
		} else {
			criteria = append(criteria, core.NewDoesntHasCriterion[User, CategoryInterest]("interests", nil))
		}
	}

	if q.Get("from") != "" || q.Get("to") != "" {
		period := core.PeriodFromRequest(r)

		// The PHP builds the boundaries with new Carbon($from ?? 0) and
		// new Carbon($to ?? null): an absent from is the epoch and an
		// absent to is now.
		from := time.Unix(0, 0)
		if period.From != nil {
			from = *period.From
		}

		to := time.Now()
		if period.To != nil {
			to = *period.To
		}

		criteria = append(criteria, core.NewPeriodCriterion[User](from, to))
	}

	notificationsExist, err := schema.HasTable(ctx, "notifications")
	if err != nil {
		return UserFilterCriteriaDto{}, err
	}

	if notificationsExist {
		if days, ok := phpTruthyInt(q.Get("gt_last_login_day")); ok {
			criteria = append(criteria, NewLastLoginCriterion(days, ">="))
		}

		if days, ok := phpTruthyInt(q.Get("lt_last_login_day")); ok {
			criteria = append(criteria, NewLastLoginCriterion(days, "<="))
		}
	}

	modelFields, err := contracts.Use[contracts.ModelFields](ctx)
	if err != nil {
		return UserFilterCriteriaDto{}, err
	}

	fieldTypes, err := modelFields.FieldTypes(ctx, UserClassType)
	if err != nil {
		return UserFilterCriteriaDto{}, err
	}

	for name, values := range q {
		if len(values) == 0 {
			continue
		}

		meta, ok := fieldTypes[name]
		if !ok {
			continue
		}

		switch meta.Type {
		case MetaFieldTypeBoolean:
			criteria = append(criteria, NewAdditionalFieldBooleanCriterion(name, phpTruthy(values[0])))
		case MetaFieldTypeNumber:
			criteria = append(criteria, NewAdditionalFieldEqualsCriterion(name, values[0]))
		default:
			criteria = append(criteria, NewAdditionalFieldLikeCriterion(name, values[0]))
		}
	}

	return UserFilterCriteriaDto{CriteriaDto: core.NewCriteriaDto[User](criteria)}, nil
}

// phpTruthy answers PHP's string truthiness: the empty string and "0" are
// false, everything else is true.
func phpTruthy(s string) bool {
	return s != "" && s != "0"
}

// phpTruthyInt answers the PHP truthiness check and the string-to-int
// coercion the LastLoginCriterion constructor performs: false for a value
// PHP treats as false, and the parsed number — 0 when it does not parse,
// the PHP string-to-int coercion — otherwise.
func phpTruthyInt(s string) (int, bool) {
	if !phpTruthy(s) {
		return 0, false
	}

	days, err := strconv.Atoi(s)
	if err != nil {
		days = 0
	}

	return days, true
}

// UserGroupDto is the Go port of Ulams\Auth\Dtos\UserGroupDto: the payload
// the group create and update carry — the group's name, the registerable
// flag and the parent id. The PHP class keeps its fields private behind
// getters; the Go port exports them.
type UserGroupDto struct {
	Name         string
	Registerable bool
	ParentID     *int64
}

var _ core.DtoContract = UserGroupDto{}

// NewUserGroupDto builds the DTO, the Go port of the UserGroupDto
// constructor: the name, the registerable flag (the PHP constructor defaults
// it to false) and the parent id (nil for a root group).
func NewUserGroupDto(name string, registerable bool, parentID *int64) UserGroupDto {
	return UserGroupDto{Name: name, Registerable: registerable, ParentID: parentID}
}

// attributes is the typed column map the group repository's create and
// update write; ToArray answers the same map behind the contract's any.
func (d UserGroupDto) attributes() map[string]any {
	return map[string]any{
		"name":         d.Name,
		"registerable": d.Registerable,
		"parent_id":    d.ParentID,
	}
}

// ToArray is the Go port of UserGroupDto::toArray: the name, the
// registerable flag and the parent id under the PHP keys.
func (d UserGroupDto) ToArray() any {
	return d.attributes()
}

// userGroupInput is the request body UserGroupFromRequest binds: the PHP
// instantiateFromRequest reads the same keys with $request->input. A pointer
// field tells an absent key from a present one, the way the PHP input()
// default does.
type userGroupInput struct {
	Name         string `json:"name"`
	Registerable *bool  `json:"registerable"`
	ParentID     *int64 `json:"parent_id"`
}

// UserGroupFromRequest builds the DTO from the request, the Go port of
// UserGroupDto::instantiateFromRequest: the name, the registerable flag
// (default false) and the parent id (nil when the request carries none).
func UserGroupFromRequest(r *web.Request) (UserGroupDto, error) {
	input, err := r.Bind[userGroupInput]()
	if err != nil {
		return UserGroupDto{}, err
	}

	dto := UserGroupDto{Name: input.Name, ParentID: input.ParentID}
	if input.Registerable != nil {
		dto.Registerable = *input.Registerable
	}

	return dto, nil
}

// UserGroupFilterCriteriaDto is the Go port of
// Ulams\Auth\Dtos\UserGroupFilterCriteriaDto: the criteria the admin group
// list runs with, built from the request's query parameters. It embeds the
// core CriteriaDto, the way the PHP class extends the core CriteriaDto.
type UserGroupFilterCriteriaDto struct {
	core.CriteriaDto[Group]
}

var _ core.DtoContract = UserGroupFilterCriteriaDto{}

// UserGroupFilterCriteriaFromRequest builds the DTO from the request, the Go
// port of UserGroupFilterCriteriaDto::instantiateFromRequest: a user holding
// the user-group_list_self permission but not the user-group_list one sees
// only the groups they belong to (the HasCriterion on the users relation);
// the search, parent_id, user_id and id parameters add their criteria when
// the request carries them; and an empty criteria list with tree set adds
// the root criterion, the PHP $tree branch. The PHP closures filter the
// pivot's user_id column; the Go port filters the related user's id — the
// framework validates a HasWhere closure's columns against the related
// model, which carries no user_id, and the has subquery joins the pivot on
// users.id = group_user.user_id, so the two match the same rows (see
// port/packages/auth/deviations.md). The PHP version calls
// $request->user()->can and would fail for a guest; the Go port skips the
// permission branch when the context carries no user.
func UserGroupFilterCriteriaFromRequest(ctx context.Context, r *web.Request, tree bool) (UserGroupFilterCriteriaDto, error) {
	criteria := []core.Criterion[Group]{}

	// The PHP version calls $request->user()->can(...) — the route is
	// authenticated, so a user is always there. The Go port asks the context
	// for the user: fauth.ID answers "" for a guest and for a context
	// without an authentication guard, and models.CurrentUser panics on the
	// latter, so the permission branch runs only when a user is actually
	// authenticated (see port/packages/auth/deviations.md).
	if fauth.ID(ctx) != "" {
		if user := models.CurrentUser(ctx); user != nil {
			listSelf, err := permissions.Can(ctx, user, string(PermissionUserGroupListSelf))
			if err != nil {
				return UserGroupFilterCriteriaDto{}, err
			}

			list, err := permissions.Can(ctx, user, string(PermissionUserGroupList))
			if err != nil {
				return UserGroupFilterCriteriaDto{}, err
			}

			if listSelf && !list {
				userID := user.ID
				criteria = append(criteria, core.NewHasCriterion[Group, User]("users", func(q *model.Builder[User]) *model.Builder[User] {
					return q.WhereEq("id", userID)
				}))
			}
		}
	}

	q := r.URL.Query()

	if search := q.Get("search"); search != "" {
		criteria = append(criteria, NewUserGroupSearchCriterion(search))
	}

	if parentID := q.Get("parent_id"); parentID != "" {
		if id, err := strconv.ParseInt(parentID, 10, 64); err == nil {
			criteria = append(criteria, core.NewEqualCriterion[Group]("parent_id", id))
		}
	}

	if userID := q.Get("user_id"); userID != "" {
		if id, err := strconv.ParseInt(userID, 10, 64); err == nil {
			criteria = append(criteria, core.NewHasCriterion[Group, User]("users", func(q *model.Builder[User]) *model.Builder[User] {
				return q.WhereEq("id", id)
			}))
		}
	}

	// The id parameter arrives as ?id=1&id=2 or as ?id[]=1&id[]=2; Laravel's
	// query parser folds both into the id array, so the port reads both keys.
	ids := append(append([]string{}, q["id"]...), q["id[]"]...)
	if len(ids) > 0 {
		groupIDs := make([]int64, 0, len(ids))
		for _, raw := range ids {
			if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
				groupIDs = append(groupIDs, id)
			}
		}

		if len(groupIDs) > 0 {
			criteria = append(criteria, core.NewInCriterion[Group]("id", groupIDs))
		}
	}

	if len(criteria) == 0 && tree {
		criteria = append(criteria, NewUserGroupRootCriterion())
	}

	return UserGroupFilterCriteriaDto{CriteriaDto: core.NewCriteriaDto[Group](criteria)}, nil
}