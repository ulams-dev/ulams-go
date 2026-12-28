package identity_test

import (
	"errors"
	"reflect"
	"testing"

	"app/identity"
)

// This file ports tests/Unit/ScimPatchApplierTest.php: the RFC 7644 PATCH
// operations (add/replace/remove, with and without a path, schema URN
// prefixes, sub-attributes and value paths) plus the Entra ID and Okta
// quirks. The feature tests (ScimUsersTest, ScimGroupsTest) land with task
// 101428.

// scimPatchUserDoc builds the user document the PHP test's user() helper
// returns.
func scimPatchUserDoc() map[string]any {
	return map[string]any{
		"schemas":  []any{identity.ScimUserSchema},
		"id":       "7",
		"userName": "ada@example.com",
		"name":     map[string]any{"givenName": "Ada", "familyName": "Lovelace"},
		"emails":   []any{map[string]any{"value": "ada@example.com", "type": "work", "primary": true}},
		"active":   true,
	}
}

// scimPatchUser applies the operations to the user with the user patcher, the
// PHP test's patch() helper. It fails the test when the patch errors.
func scimPatchUser(t *testing.T, user map[string]any, operations []any) map[string]any {
	t.Helper()

	out, err := identity.ScimUserPatchApplier().Apply(user, map[string]any{
		"schemas":    []any{identity.ScimPatchOpSchema},
		"Operations": operations,
	})
	if err != nil {
		t.Fatalf("patch: %v", err)
	}

	return out
}

// scimMembersApplier is the PHP test's members() helper: a group patcher over
// a members list.
func scimMembersApplier() *identity.ScimPatchApplier {
	return identity.NewScimPatchApplier(
		[]string{"members"},
		[]string{"displayName", "members", "value"},
		[]string{identity.ScimGroupSchema},
	)
}

// scimMembersApply applies the operations to a group with the members patcher.
func scimMembersApply(t *testing.T, group map[string]any, operations []any) map[string]any {
	t.Helper()

	out, err := scimMembersApplier().Apply(group, map[string]any{
		"schemas":    []any{identity.ScimPatchOpSchema},
		"Operations": operations,
	})
	if err != nil {
		t.Fatalf("members patch: %v", err)
	}

	return out
}

// scimScimType returns the scimType of a ScimError, failing the test for any
// other error.
func scimScimType(t *testing.T, err error) string {
	t.Helper()

	var scimErr *identity.ScimError
	if !errors.As(err, &scimErr) {
		t.Fatalf("expected a ScimError, got %T: %v", err, err)
	}

	return scimErr.ScimType
}

func TestScimPatchReplaceASimpleAttribute(t *testing.T) {
	out := scimPatchUser(t, scimPatchUserDoc(), []any{
		map[string]any{"op": "replace", "path": "userName", "value": "ada.l@example.com"},
	})
	if out["userName"] != "ada.l@example.com" {
		t.Errorf("expected the replaced userName, got %v", out["userName"])
	}
}

func TestScimPatchTheOpIsCaseInsensitiveAsEntraSendsIt(t *testing.T) {
	out := scimPatchUser(t, scimPatchUserDoc(), []any{
		map[string]any{"op": "Replace", "path": "active", "value": "False"},
		map[string]any{"op": "Add", "path": "title", "value": "Nurse"},
	})
	// normalised to a boolean by the mapper, not here
	if out["active"] != "False" {
		t.Errorf("expected the string \"False\", got %#v", out["active"])
	}
	if out["title"] != "Nurse" {
		t.Errorf("expected \"Nurse\", got %v", out["title"])
	}
}

func TestScimPatchReplaceWithoutAPathTakesAnObjectOfAttributes(t *testing.T) {
	out := scimPatchUser(t, scimPatchUserDoc(), []any{
		map[string]any{"op": "replace", "value": map[string]any{
			"active": false,
			"name":   map[string]any{"givenName": "Augusta", "familyName": "King"},
		}},
	})
	if out["active"] != false {
		t.Errorf("expected active false, got %#v", out["active"])
	}
	if !reflect.DeepEqual(out["name"], map[string]any{"givenName": "Augusta", "familyName": "King"}) {
		t.Errorf("expected the replaced name, got %#v", out["name"])
	}
}

func TestScimPatchReadOnlyKeysEchoedWithoutAPathAreIgnoredButNotWithOne(t *testing.T) {
	out := scimPatchUser(t, scimPatchUserDoc(), []any{
		map[string]any{"op": "replace", "value": map[string]any{
			"id":    "999",
			"meta":  map[string]any{"x": 1},
			"title": "T",
		}},
	})
	if out["id"] != "7" {
		t.Errorf("expected the read-only id to stay \"7\", got %v", out["id"])
	}
	if out["title"] != "T" {
		t.Errorf("expected \"T\", got %v", out["title"])
	}

	_, err := identity.ScimUserPatchApplier().Apply(scimPatchUserDoc(), map[string]any{
		"schemas":    []any{identity.ScimPatchOpSchema},
		"Operations": []any{map[string]any{"op": "replace", "path": "id", "value": "9"}},
	})
	if err == nil {
		t.Fatal("expected a mutability error for a path replace on id")
	}
}

func TestScimPatchASubAttributePath(t *testing.T) {
	out := scimPatchUser(t, scimPatchUserDoc(), []any{
		map[string]any{"op": "replace", "path": "name.givenName", "value": "Augusta"},
		map[string]any{"op": "add", "path": "name.formatted", "value": "x"},
	})
	name, ok := out["name"].(map[string]any)
	if !ok {
		t.Fatalf("expected a name object, got %#v", out["name"])
	}
	if name["givenName"] != "Augusta" {
		t.Errorf("expected \"Augusta\", got %v", name["givenName"])
	}
	if name["familyName"] != "Lovelace" {
		t.Errorf("expected \"Lovelace\", got %v", name["familyName"])
	}
}

func TestScimPatchAValuePathReplacesTheMatchingElementsSubAttribute(t *testing.T) {
	out := scimPatchUser(t, scimPatchUserDoc(), []any{
		map[string]any{"op": "replace", "path": `emails[type eq "work"].value`, "value": "new@example.com"},
	})
	emails, ok := out["emails"].([]any)
	if !ok || len(emails) == 0 {
		t.Fatalf("expected emails, got %#v", out["emails"])
	}
	email, ok := emails[0].(map[string]any)
	if !ok {
		t.Fatalf("expected an email object, got %#v", emails[0])
	}
	if email["value"] != "new@example.com" {
		t.Errorf("expected \"new@example.com\", got %v", email["value"])
	}
}

func TestScimPatchAValuePathWithNoMatchIsNoTarget(t *testing.T) {
	_, err := identity.ScimUserPatchApplier().Apply(scimPatchUserDoc(), map[string]any{
		"schemas": []any{identity.ScimPatchOpSchema},
		"Operations": []any{
			map[string]any{"op": "replace", "path": `emails[type eq "home"].value`, "value": "x@example.com"},
		},
	})
	if err == nil {
		t.Fatal("expected noTarget")
	}
	if got := scimScimType(t, err); got != "noTarget" {
		t.Errorf("expected noTarget, got %q", got)
	}
}

func TestScimPatchRemoveNeedsAPath(t *testing.T) {
	_, err := identity.ScimUserPatchApplier().Apply(scimPatchUserDoc(), map[string]any{
		"schemas":    []any{identity.ScimPatchOpSchema},
		"Operations": []any{map[string]any{"op": "remove"}},
	})
	if err == nil {
		t.Fatal("expected noTarget")
	}
	if got := scimScimType(t, err); got != "noTarget" {
		t.Errorf("expected noTarget, got %q", got)
	}
}

func TestScimPatchRemoveAnAttributeAndAFilteredValue(t *testing.T) {
	user := scimPatchUserDoc()
	user["title"] = "Nurse"
	user["emails"] = append(user["emails"].([]any), map[string]any{"value": "home@example.com", "type": "home"})

	out := scimPatchUser(t, user, []any{
		map[string]any{"op": "remove", "path": "title"},
		map[string]any{"op": "remove", "path": `emails[type eq "home"]`},
	})
	if _, ok := out["title"]; ok {
		t.Errorf("expected title to be removed, got %v", out["title"])
	}
	emails, ok := out["emails"].([]any)
	if !ok {
		t.Fatalf("expected emails, got %#v", out["emails"])
	}
	if len(emails) != 1 {
		t.Errorf("expected 1 email, got %d", len(emails))
	}
}

func TestScimPatchEnterpriseExtensionByPathWithTheUrnPrefix(t *testing.T) {
	out := scimPatchUser(t, scimPatchUserDoc(), []any{
		map[string]any{"op": "add", "path": identity.ScimEnterpriseUserSchema + ":department", "value": "ICU"},
		map[string]any{"op": "replace", "path": identity.ScimEnterpriseUserSchema + ":manager", "value": map[string]any{"value": "3"}},
	})
	ext, ok := out[identity.ScimEnterpriseUserSchema].(map[string]any)
	if !ok {
		t.Fatalf("expected an enterprise extension, got %#v", out[identity.ScimEnterpriseUserSchema])
	}
	if ext["department"] != "ICU" {
		t.Errorf("expected \"ICU\", got %v", ext["department"])
	}
	if !reflect.DeepEqual(ext["manager"], map[string]any{"value": "3"}) {
		t.Errorf("expected {value: 3}, got %#v", ext["manager"])
	}

	out = scimPatchUser(t, out, []any{
		map[string]any{"op": "remove", "path": identity.ScimEnterpriseUserSchema + ":department"},
	})
	ext, ok = out[identity.ScimEnterpriseUserSchema].(map[string]any)
	if !ok {
		t.Fatalf("expected an enterprise extension, got %#v", out[identity.ScimEnterpriseUserSchema])
	}
	if _, ok := ext["department"]; ok {
		t.Errorf("expected department to be removed, got %v", ext["department"])
	}
}

func TestScimPatchEnterpriseExtensionAsAKeyOfAPathlessValue(t *testing.T) {
	out := scimPatchUser(t, scimPatchUserDoc(), []any{
		map[string]any{"op": "add", "value": map[string]any{
			identity.ScimEnterpriseUserSchema: map[string]any{"department": "ICU", "costCenter": "4130"},
		}},
	})
	if !reflect.DeepEqual(out[identity.ScimEnterpriseUserSchema], map[string]any{"department": "ICU", "costCenter": "4130"}) {
		t.Errorf("expected the enterprise extension, got %#v", out[identity.ScimEnterpriseUserSchema])
	}
}

func TestScimPatchDottedKeysInAPathlessValueAreTreatedAsPaths(t *testing.T) {
	out := scimPatchUser(t, scimPatchUserDoc(), []any{
		map[string]any{"op": "replace", "value": map[string]any{"name.givenName": "Augusta"}},
	})
	name, ok := out["name"].(map[string]any)
	if !ok {
		t.Fatalf("expected a name object, got %#v", out["name"])
	}
	if name["givenName"] != "Augusta" {
		t.Errorf("expected \"Augusta\", got %v", name["givenName"])
	}
}

func TestScimPatchAddingMembersAppendsAndDoesNotDuplicate(t *testing.T) {
	group := map[string]any{"id": "1", "displayName": "Nurses", "members": []any{map[string]any{"value": "5"}}}

	out := scimMembersApply(t, group, []any{
		map[string]any{"op": "add", "path": "members", "value": []any{
			map[string]any{"value": "5"},
			map[string]any{"value": "6"},
		}},
	})
	expected := []any{map[string]any{"value": "5"}, map[string]any{"value": "6"}}
	if !reflect.DeepEqual(out["members"], expected) {
		t.Errorf("expected %v, got %#v", expected, out["members"])
	}
}

func TestScimPatchRemovingAMemberByValuePathOktaStyle(t *testing.T) {
	group := map[string]any{"id": "1", "displayName": "Nurses", "members": []any{
		map[string]any{"value": "5"},
		map[string]any{"value": "6"},
	}}

	out := scimMembersApply(t, group, []any{
		map[string]any{"op": "remove", "path": `members[value eq "5"]`},
	})
	expected := []any{map[string]any{"value": "6"}}
	if !reflect.DeepEqual(out["members"], expected) {
		t.Errorf("expected %v, got %#v", expected, out["members"])
	}
}

func TestScimPatchRemovingMembersWithTheListAsValueEntraStyle(t *testing.T) {
	group := map[string]any{"id": "1", "displayName": "Nurses", "members": []any{
		map[string]any{"value": "5"},
		map[string]any{"value": "6"},
		map[string]any{"value": "7"},
	}}

	out := scimMembersApply(t, group, []any{
		map[string]any{"op": "Remove", "path": "members", "value": []any{
			map[string]any{"value": "5"},
			map[string]any{"value": "7"},
		}},
	})
	expected := []any{map[string]any{"value": "6"}}
	if !reflect.DeepEqual(out["members"], expected) {
		t.Errorf("expected %v, got %#v", expected, out["members"])
	}
}

func TestScimPatchRemovingAllMembersAndReplacingThem(t *testing.T) {
	group := map[string]any{"id": "1", "displayName": "Nurses", "members": []any{map[string]any{"value": "5"}}}

	removed := scimMembersApply(t, group, []any{map[string]any{"op": "remove", "path": "members"}})
	if members, ok := removed["members"]; ok {
		if list, isList := members.([]any); isList && len(list) > 0 {
			t.Errorf("expected no members, got %#v", list)
		}
	}

	replaced := scimMembersApply(t, group, []any{
		map[string]any{"op": "replace", "path": "members", "value": []any{map[string]any{"value": "9"}}},
	})
	expected := []any{map[string]any{"value": "9"}}
	if !reflect.DeepEqual(replaced["members"], expected) {
		t.Errorf("expected %v, got %#v", expected, replaced["members"])
	}
}

func TestScimPatchOperationsApplyInOrderAndAFailingOneFailsTheWholeRequest(t *testing.T) {
	user := scimPatchUserDoc()
	_, err := identity.ScimUserPatchApplier().Apply(user, map[string]any{
		"schemas": []any{identity.ScimPatchOpSchema},
		"Operations": []any{
			map[string]any{"op": "replace", "path": "title", "value": "A"},
			map[string]any{"op": "remove", "path": `emails[type eq "home"]`},
			map[string]any{"op": "replace", "path": `emails[type eq "none"].value`, "value": "x"},
		},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if got := scimScimType(t, err); got != "noTarget" {
		t.Errorf("expected noTarget, got %q", got)
	}
	// the failing operation leaves the caller's document untouched
	if _, ok := user["title"]; ok {
		t.Errorf("expected the caller's user to have no title, got %v", user["title"])
	}
}

func TestScimPatchMalformedRequestsAreRefused(t *testing.T) {
	cases := []map[string]any{
		{"schemas": []any{"x"}, "Operations": []any{map[string]any{"op": "add", "path": "title", "value": "x"}}},
		{"schemas": []any{identity.ScimPatchOpSchema}},
		{"schemas": []any{identity.ScimPatchOpSchema}, "Operations": []any{}},
		{"schemas": []any{identity.ScimPatchOpSchema}, "Operations": []any{map[string]any{"op": "move", "path": "title"}}},
		{"schemas": []any{identity.ScimPatchOpSchema}, "Operations": []any{map[string]any{"path": "title"}}},
		{"schemas": []any{identity.ScimPatchOpSchema}, "Operations": []any{map[string]any{"op": "add", "path": "a b c", "value": "x"}}},
		{"schemas": []any{identity.ScimPatchOpSchema}, "Operations": []any{map[string]any{"op": "add", "path": "emails[type eq", "value": "x"}}},
		{"schemas": []any{identity.ScimPatchOpSchema}, "Operations": []any{map[string]any{"op": "add", "value": "not an object"}}},
		{"schemas": []any{identity.ScimPatchOpSchema}, "Operations": []any{map[string]any{"op": "add", "path": "title.x.y", "value": "x"}}},
	}

	for i, body := range cases {
		_, err := identity.ScimUserPatchApplier().Apply(scimPatchUserDoc(), body)
		if err == nil {
			t.Errorf("case %d should fail", i)

			continue
		}
		scimType := scimScimType(t, err)
		if scimType != "invalidSyntax" && scimType != "invalidPath" && scimType != "invalidValue" {
			t.Errorf("case %d: scimType %q not in invalidSyntax/invalidPath/invalidValue", i, scimType)
		}
	}
}