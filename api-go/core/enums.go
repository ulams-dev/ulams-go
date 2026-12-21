package core

import (
	"slices"
	"strings"
)

// Status is a member of the StatusEnum set, the Go port of
// Ulams\Core\Enums\StatusEnum: the two values of the is_active flag. The PHP
// enum comes from bensampo/laravel-enum; the framework has no enum package,
// so the constants are typed Go constants and the BasicEnum helpers are
// methods on the EnumSet below (see port/packages/core/deviations.md).
type Status int

// The StatusEnum members.
const (
	StatusInactive Status = 0
	StatusActive   Status = 1
)

// UserRole is a member of the UserRole set, the Go port of
// Ulams\Core\Enums\UserRole: the three roles the RoleTableSeeder creates.
type UserRole string

// The UserRole members. The RoleTableSeeder creates the roles under these
// names on the api guard.
const (
	UserRoleStudent UserRole = "student"
	UserRoleTutor   UserRole = "tutor"
	UserRoleAdmin   UserRole = "admin"
)

// EnumMember is one member of an enum set: the constant's name, its value
// and its optional description, the data BenSampo\Enum\Enum reflects over.
type EnumMember[V comparable] struct {
	Name        string
	Value       V
	Description *string
}

// EnumSet is the Go counterpart of Ulams\Core\Enums\BasicEnum: an ordered
// set of named members with the helper methods BasicEnum gives every enum.
// The framework has no enum package and no Go dependency replaces
// bensampo/laravel-enum, so the sets are plain data and the helpers are a
// few lines over them.
type EnumSet[V comparable] struct {
	members []EnumMember[V]
}

// NewEnumSet returns the enum set with the given members, in order.
func NewEnumSet[V comparable](members ...EnumMember[V]) *EnumSet[V] {
	return &EnumSet[V]{members: slices.Clone(members)}
}

// StatusEnum is the Go counterpart of Ulams\Core\Enums\StatusEnum.
var StatusEnum = NewEnumSet[Status](
	EnumMember[Status]{Name: "INACTIVE", Value: StatusInactive},
	EnumMember[Status]{Name: "ACTIVE", Value: StatusActive},
)

// UserRoleEnum is the Go counterpart of Ulams\Core\Enums\UserRole.
var UserRoleEnum = NewEnumSet[UserRole](
	EnumMember[UserRole]{Name: "STUDENT", Value: UserRoleStudent},
	EnumMember[UserRole]{Name: "TUTOR", Value: UserRoleTutor},
	EnumMember[UserRole]{Name: "ADMIN", Value: UserRoleAdmin},
)

// GetAssoc answers the map BasicEnum::getAssoc builds: each member's value
// mapped to its constant name with underscores replaced by spaces. PHP's
// getAssoc takes a $pretty flag answering the name → value map instead
// (bensampo's asSelectArray); Go has no mixed-shape return, so the pretty
// form is GetSelectAssoc.
func (s *EnumSet[V]) GetAssoc() map[V]string {
	assoc := make(map[V]string, len(s.members))
	for _, member := range s.members {
		assoc[member.Value] = strings.ReplaceAll(member.Name, "_", " ")
	}

	return assoc
}

// GetSelectAssoc answers the name → value map BasicEnum::getAssoc(true)
// builds (bensampo's asSelectArray): each member's constant name mapped to
// its value.
func (s *EnumSet[V]) GetSelectAssoc() map[string]V {
	assoc := make(map[string]V, len(s.members))
	for _, member := range s.members {
		assoc[member.Name] = member.Value
	}

	return assoc
}

// EnumDetail is the Go counterpart of the stdClass BasicEnum::singleDetail
// builds: the constant's name, its value and its description.
type EnumDetail[V comparable] struct {
	Const string  `json:"const"`
	Value V       `json:"value"`
	Label *string `json:"label"`
}

// GetDetails answers the collection BasicEnum::getDetails builds: one detail
// per member, in declaration order. The PHP version reads each member's
// description through bensampo's getDescription; the Go version carries the
// description on the member.
func (s *EnumSet[V]) GetDetails() []EnumDetail[V] {
	details := make([]EnumDetail[V], 0, len(s.members))
	for _, member := range s.members {
		details = append(details, EnumDetail[V]{
			Const: member.Name,
			Value: member.Value,
			Label: member.Description,
		})
	}

	return details
}

// IsValidName reports whether name is one of the set's constant names, the
// Go port of BasicEnum::isValidName. The non-strict form (the default)
// matches case-insensitively; the strict form matches exactly.
func (s *EnumSet[V]) IsValidName(name string, strict bool) bool {
	for _, member := range s.members {
		if strict {
			if member.Name == name {
				return true
			}
		} else if strings.EqualFold(member.Name, name) {
			return true
		}
	}

	return false
}

// IsValidValue reports whether value is one of the set's values, the Go port
// of BasicEnum::isValidValue.
func (s *EnumSet[V]) IsValidValue(value V) bool {
	for _, member := range s.members {
		if member.Value == value {
			return true
		}
	}

	return false
}

// GetName answers the constant name of value, the Go port of
// BasicEnum::getName: the name and true when the value is in the set, the
// empty string and false when it is not (PHP answers null). The PHP version
// takes an optional filter callback over the name; the port drops it — no
// ported caller uses it.
func (s *EnumSet[V]) GetName(value V) (string, bool) {
	for _, member := range s.members {
		if member.Value == value {
			return member.Name, true
		}
	}

	return "", false
}

// GetValue answers the value of the constant named name, the Go port of
// BasicEnum::getValue, which upper-cases the name first: the lookup is
// case-insensitive. The zero value and false answer an unknown name (PHP
// answers null).
func (s *EnumSet[V]) GetValue(name string) (V, bool) {
	var zero V
	for _, member := range s.members {
		if strings.EqualFold(member.Name, name) {
			return member.Value, true
		}
	}

	return zero, false
}