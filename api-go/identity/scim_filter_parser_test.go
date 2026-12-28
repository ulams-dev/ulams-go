package identity_test

import (
	"errors"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"app/identity"
)

// This file ports tests/Unit/ScimFilterParserTest.php: the RFC 7644 filter
// grammar, the precedence of and/or/not, the invalid-filter refusals, the
// length and depth caps and the fuzz-style random-input check. The feature
// tests (ScimUsersTest, ScimGroupsTest) land with task 101428.

// scimCmp builds a comparison node, the PHP ['t' => 'cmp', ...] array.
func scimCmp(attr, op string, value any) *identity.ScimFilterNode {
	return &identity.ScimFilterNode{Kind: "cmp", Attr: attr, Op: op, Value: value}
}

func TestScimFilterParserGrammarOfRfc7644(t *testing.T) {
	cases := []struct {
		name     string
		filter   string
		expected *identity.ScimFilterNode
	}{
		{"eq string", `userName eq "bjensen"`, scimCmp("userName", "eq", "bjensen")},
		{"operators are case-insensitive", `userName EQ "x"`, scimCmp("userName", "eq", "x")},
		{"ne", `userName ne "x"`, scimCmp("userName", "ne", "x")},
		{"co", `name.familyName co "O'Malley"`, scimCmp("name.familyName", "co", "O'Malley")},
		{"sw", `userName sw "J"`, scimCmp("userName", "sw", "J")},
		{"ew", `emails.value ew "example.com"`, scimCmp("emails.value", "ew", "example.com")},
		{"pr", `title pr`, &identity.ScimFilterNode{Kind: "pr", Attr: "title"}},
		{"gt date", `meta.lastModified gt "2011-05-13T04:42:34Z"`, scimCmp("meta.lastModified", "gt", "2011-05-13T04:42:34Z")},
		{"ge", `meta.lastModified ge "2011-05-13T04:42:34Z"`, scimCmp("meta.lastModified", "ge", "2011-05-13T04:42:34Z")},
		{"lt", `meta.lastModified lt "2011-05-13T04:42:34Z"`, scimCmp("meta.lastModified", "lt", "2011-05-13T04:42:34Z")},
		{"le", `meta.lastModified le "2011-05-13T04:42:34Z"`, scimCmp("meta.lastModified", "le", "2011-05-13T04:42:34Z")},
		{"true", `active eq true`, scimCmp("active", "eq", true)},
		{"false", `active eq false`, scimCmp("active", "eq", false)},
		{"null", `externalId eq null`, scimCmp("externalId", "eq", nil)},
		{"number", `age gt 21`, scimCmp("age", "gt", int64(21))},
		{"escapes", `userName eq "a\"b\\c\u00e9"`, scimCmp("userName", "eq", "a\"b\\c\u00e9")},
		{"enterprise urn attribute", `urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department eq "ICU"`, scimCmp("urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department", "eq", "ICU")},
		{"value path", `emails[type eq "work"]`, &identity.ScimFilterNode{Kind: "path", Attr: "emails", Filter: scimCmp("type", "eq", "work")}},
		{"value path with and", `emails[type eq "work" and value co "@example.com"]`, &identity.ScimFilterNode{
			Kind: "path", Attr: "emails",
			Filter: &identity.ScimFilterNode{
				Kind: "and",
				L:    scimCmp("type", "eq", "work"),
				R:    scimCmp("value", "co", "@example.com"),
			},
		}},
		{"members value path", `members[value eq "42"]`, &identity.ScimFilterNode{Kind: "path", Attr: "members", Filter: scimCmp("value", "eq", "42")}},
		{"not", `not (userName eq "x")`, &identity.ScimFilterNode{Kind: "not", N: scimCmp("userName", "eq", "x")}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node, err := identity.ScimParseFilter(tc.filter)
			if err != nil {
				t.Fatalf("parsing %q: %v", tc.filter, err)
			}
			if !reflect.DeepEqual(tc.expected, node) {
				t.Errorf("parsing %q:\n expected %#v\n actual   %#v", tc.filter, tc.expected, node)
			}
		})
	}
}

func TestScimFilterParserAndBindsTighterThanOr(t *testing.T) {
	node, err := identity.ScimParseFilter(`a eq "1" or b eq "2" and c eq "3"`)
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	if node.Kind != "or" {
		t.Fatalf("expected an or node, got %q", node.Kind)
	}
	if node.L == nil || node.L.Kind != "cmp" {
		t.Fatalf("expected the left side to be a comparison")
	}
	if node.R == nil || node.R.Kind != "and" {
		t.Fatalf("expected the right side to be an and node")
	}
}

func TestScimFilterParserParenthesesOverridePrecedence(t *testing.T) {
	node, err := identity.ScimParseFilter(`(a eq "1" or b eq "2") and c eq "3"`)
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	if node.Kind != "and" {
		t.Fatalf("expected an and node, got %q", node.Kind)
	}
	if node.L == nil || node.L.Kind != "or" {
		t.Fatalf("expected the left side to be an or node")
	}
}

func TestScimFilterParserNotAppliesToTheParenthesisedFilter(t *testing.T) {
	node, err := identity.ScimParseFilter(`not (a eq "1" and b eq "2") or c pr`)
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	if node.Kind != "or" {
		t.Fatalf("expected an or node, got %q", node.Kind)
	}
	if node.L == nil || node.L.Kind != "not" {
		t.Fatalf("expected the left side to be a not node")
	}
	if node.L.N == nil || node.L.N.Kind != "and" {
		t.Fatalf("expected the not to wrap an and node")
	}
}

func TestScimFilterParserInvalidFiltersAreAnInvalidFilterError(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"userName",
		"userName eq",
		`userName like "x"`,
		`userName eq "x`,
		`(userName eq "x"`,
		`userName eq "x")`,
		`userName eq "x" and`,
		`emails[type eq "work"`,
		`not userName eq "x"`,
		`"x" eq "y"`,
		`userName eq "x" "y"`,
		`userName eq "x"; DROP TABLE users`,
		`userName eq "\x"`,
		`title pr "x"`,
		`userName eq eq`,
		"userName eq \"x\"\x01",
		`emails[]`,
		"userName eq \"\xff\"",
	}

	for _, filter := range cases {
		_, err := identity.ScimParseFilter(filter)
		if err == nil {
			t.Errorf("expected a ScimError for %q", filter)

			continue
		}
		var scimErr *identity.ScimError
		if !errors.As(err, &scimErr) {
			t.Errorf("expected a ScimError for %q, got %T", filter, err)

			continue
		}
		if scimErr.StatusCode() != 400 || scimErr.ScimType != "invalidFilter" {
			t.Errorf("for %q: expected 400 invalidFilter, got %d %q", filter, scimErr.StatusCode(), scimErr.ScimType)
		}
	}
}

func TestScimFilterParserALongFilterIsRefused(t *testing.T) {
	_, err := identity.ScimParseFilter(`userName eq "` + strings.Repeat("a", 1000) + `"`)
	if err == nil {
		t.Fatal("expected a ScimError for the over-long filter")
	}
	var scimErr *identity.ScimError
	if !errors.As(err, &scimErr) || scimErr.ScimType != "invalidFilter" {
		t.Fatalf("expected invalidFilter, got %v", err)
	}
}

func TestScimFilterParserDeepNestingIsRefused(t *testing.T) {
	_, err := identity.ScimParseFilter(strings.Repeat("(", 40) + "a pr" + strings.Repeat(")", 40))
	if err == nil {
		t.Fatal("expected a ScimError for the deeply nested filter")
	}
	var scimErr *identity.ScimError
	if !errors.As(err, &scimErr) || scimErr.ScimType != "invalidFilter" {
		t.Fatalf("expected invalidFilter, got %v", err)
	}
}

func TestScimFilterParserRandomInputNeverThrowsAnythingButInvalidFilter(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	pieces := []string{
		"userName", "eq", "ne", "co", "sw", "ew", "pr", "gt", "and", "or", "not",
		"(", ")", "[", "]", `"x"`, `"`, `\`, "true", "null", "1", "-", ".", ":",
		" ", "emails", "\t", "$", "%", "'", ";", "\x00", "\xc3",
	}

	for i := 0; i < 3000; i++ {
		var input strings.Builder
		for n := 1 + rng.Intn(12); n > 0; n-- {
			input.WriteString(pieces[rng.Intn(len(pieces))])
			if rng.Intn(3) != 0 {
				input.WriteString(" ")
			}
		}
		scimAssertOnlyInvalidFilter(t, input.String())
	}

	for i := 0; i < 500; i++ {
		buf := make([]byte, 1+rng.Intn(60))
		rng.Read(buf)
		scimAssertOnlyInvalidFilter(t, string(buf))
	}
}

// scimAssertOnlyInvalidFilter parses the input and asserts that any error is an
// invalidFilter ScimError.
func scimAssertOnlyInvalidFilter(t *testing.T, input string) {
	t.Helper()

	_, err := identity.ScimParseFilter(input)
	if err == nil {
		return
	}
	var scimErr *identity.ScimError
	if !errors.As(err, &scimErr) {
		t.Fatalf("expected a ScimError for %q, got %T", input, err)
	}
	if scimErr.ScimType != "invalidFilter" {
		t.Fatalf("expected invalidFilter for %q, got %q", input, scimErr.ScimType)
	}
}