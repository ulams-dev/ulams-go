package core_test

import (
	"testing"

	"app/core"
)

// These tests port api/packages/core/tests/Enums/BasicEnumTest.php. The PHP
// enums come from bensampo/laravel-enum; the Go port replaces the package
// with the EnumSet helper over plain constants (see
// port/packages/core/deviations.md), so the assertions target the EnumSet
// methods that stand in for BasicEnum's. The third PHP method, testStatus,
// covers the Status HTTP resource and is ported as TestStatusResource in
// handlers_test.go.

// TestStatusEnum ports testStatusEnum: the StatusEnum set answers the same
// associations, details and validity checks BasicEnum gives the PHP enum.
func TestStatusEnum(t *testing.T) {
	// getAssoc: each value mapped to its constant name.
	assoc := core.StatusEnum.GetAssoc()
	if len(assoc) != 2 {
		t.Fatalf("GetAssoc has %d members; want 2", len(assoc))
	}
	if assoc[core.StatusInactive] != "INACTIVE" {
		t.Errorf("GetAssoc[INACTIVE] = %q; want INACTIVE", assoc[core.StatusInactive])
	}
	if assoc[core.StatusActive] != "ACTIVE" {
		t.Errorf("GetAssoc[ACTIVE] = %q; want ACTIVE", assoc[core.StatusActive])
	}

	// getDetails: one detail per member.
	details := core.StatusEnum.GetDetails()
	if len(details) != 2 {
		t.Fatalf("GetDetails has %d members; want 2", len(details))
	}

	// isValidName: the constant names are valid, case-insensitively by
	// default; a value is not a name.
	if !core.StatusEnum.IsValidName("INACTIVE", false) {
		t.Error(`IsValidName("INACTIVE") = false; want true`)
	}
	if core.StatusEnum.IsValidName("0", false) {
		t.Error(`IsValidName("0") = true; want false`)
	}

	// isValidValue: the values are valid; a name is not a value.
	if !core.StatusEnum.IsValidValue(core.StatusActive) {
		t.Error("IsValidValue(ACTIVE) = false; want true")
	}
	if core.StatusEnum.IsValidValue(core.Status(9)) {
		t.Error("IsValidValue(9) = true; want false")
	}

	// getName: the constant name of a value.
	if name, ok := core.StatusEnum.GetName(core.StatusActive); !ok || name != "ACTIVE" {
		t.Errorf("GetName(ACTIVE) = %q, %t; want ACTIVE, true", name, ok)
	}
	if _, ok := core.StatusEnum.GetName(core.Status(9)); ok {
		t.Error("GetName(9) found a name; want none")
	}

	// getValue: the value of a constant name, case-insensitively.
	if value, ok := core.StatusEnum.GetValue("INACTIVE"); !ok || value != core.StatusInactive {
		t.Errorf(`GetValue("INACTIVE") = %v, %t; want 0, true`, value, ok)
	}
	if _, ok := core.StatusEnum.GetValue("missing"); ok {
		t.Error(`GetValue("missing") found a value; want none`)
	}
}

// TestUserRole ports testUserRole: the UserRole set answers the same
// associations, details and validity checks.
func TestUserRole(t *testing.T) {
	// getAssoc: each value mapped to its constant name.
	assoc := core.UserRoleEnum.GetAssoc()
	if len(assoc) != 3 {
		t.Fatalf("GetAssoc has %d members; want 3", len(assoc))
	}
	if assoc[core.UserRoleStudent] != "STUDENT" {
		t.Errorf("GetAssoc[student] = %q; want STUDENT", assoc[core.UserRoleStudent])
	}
	if assoc[core.UserRoleTutor] != "TUTOR" {
		t.Errorf("GetAssoc[tutor] = %q; want TUTOR", assoc[core.UserRoleTutor])
	}
	if assoc[core.UserRoleAdmin] != "ADMIN" {
		t.Errorf("GetAssoc[admin] = %q; want ADMIN", assoc[core.UserRoleAdmin])
	}

	// getDetails: one detail per member.
	if details := core.UserRoleEnum.GetDetails(); len(details) != 3 {
		t.Fatalf("GetDetails has %d members; want 3", len(details))
	}

	// isValidName.
	if !core.UserRoleEnum.IsValidName("STUDENT", false) {
		t.Error(`IsValidName("STUDENT") = false; want true`)
	}
	if core.UserRoleEnum.IsValidName("abc", false) {
		t.Error(`IsValidName("abc") = true; want false`)
	}

	// isValidValue.
	if !core.UserRoleEnum.IsValidValue(core.UserRoleTutor) {
		t.Error("IsValidValue(tutor) = false; want true")
	}
	if core.UserRoleEnum.IsValidValue(core.UserRole("SuperAdmin")) {
		t.Error(`IsValidValue("SuperAdmin") = true; want false`)
	}

	// getName: the PHP test calls getName("admin") and expects "ADMIN"; the
	// Go port's getName takes a value, so the admin value answers ADMIN.
	if name, ok := core.UserRoleEnum.GetName(core.UserRoleAdmin); !ok || name != "ADMIN" {
		t.Errorf("GetName(admin) = %q, %t; want ADMIN, true", name, ok)
	}

	// getValue: the PHP test calls getValue("STUDENT") and expects "student";
	// the lookup is case-insensitive.
	if value, ok := core.UserRoleEnum.GetValue("STUDENT"); !ok || value != core.UserRoleStudent {
		t.Errorf(`GetValue("STUDENT") = %q, %t; want student, true`, value, ok)
	}
}

// TestGetSelectAssoc covers the pretty form of getAssoc, the name → value
// map bensampo's asSelectArray builds and BasicEnum::getAssoc(true) answers.
func TestGetSelectAssoc(t *testing.T) {
	assoc := core.UserRoleEnum.GetSelectAssoc()
	if len(assoc) != 3 {
		t.Fatalf("GetSelectAssoc has %d members; want 3", len(assoc))
	}
	if assoc["STUDENT"] != core.UserRoleStudent {
		t.Errorf(`GetSelectAssoc["STUDENT"] = %q; want student`, assoc["STUDENT"])
	}
	if assoc["TUTOR"] != core.UserRoleTutor {
		t.Errorf(`GetSelectAssoc["TUTOR"] = %q; want tutor`, assoc["TUTOR"])
	}
	if assoc["ADMIN"] != core.UserRoleAdmin {
		t.Errorf(`GetSelectAssoc["ADMIN"] = %q; want admin`, assoc["ADMIN"])
	}
}