package auth

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestClaimValues(t *testing.T) {
	for name, tc := range map[string]struct {
		claims, pointer string
		want            []string
		unreadable      bool
	}{
		"flat array":            {`{"groups":["a","b"]}`, "/groups", []string{"a", "b"}, false},
		"single string":         {`{"role":"a"}`, "/role", []string{"a"}, false},
		"nested":                {`{"resource_access":{"my-client":{"roles":["a"]}}}`, "/resource_access/my-client/roles", []string{"a"}, false},
		"namespaced":            {`{"https://example.com/roles":["a"]}`, "/https:~1~1example.com~1roles", []string{"a"}, false},
		"tilde":                 {`{"a~b":"x"}`, "/a~0b", []string{"x"}, false},
		"escaped escape":        {`{"~1":"x"}`, "/~01", []string{"x"}, false},
		"array index":           {`{"orgs":[{"roles":["a"]}]}`, "/orgs/0/roles", []string{"a"}, false},
		"index past the end":    {`{"orgs":[]}`, "/orgs/0/roles", nil, false},
		"empty":                 {`{"groups":[]}`, "/groups", []string{}, false},
		"missing":               {`{}`, "/groups", nil, false},
		"null":                  {`{"groups":null}`, "/groups", nil, false},
		"missing parent":        {`{}`, "/resource_access/x/roles", nil, false},
		"number":                {`{"groups":1}`, "/groups", nil, true},
		"object":                {`{"groups":{"a":true}}`, "/groups", nil, true},
		"mixed list":            {`{"groups":["a",1]}`, "/groups", nil, true},
		"string on the way":     {`{"groups":"a"}`, "/groups/roles", nil, true},
		"Entra too many groups": {`{"_claim_names":{"groups":"src1"}}`, "/groups", nil, true},
		"Entra hasgroups":       {`{"hasgroups":true}`, "/groups", nil, true},
		"Entra app roles":       {`{"hasgroups":true}`, "/roles", nil, false},
	} {
		var claims map[string]any
		if err := json.Unmarshal([]byte(tc.claims), &claims); err != nil {
			t.Fatal(err)
		}
		got, err := claimValues(claims, tc.pointer)
		if errors.Is(err, errRolesUnreadable) != tc.unreadable || (err != nil) != tc.unreadable || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, %v", name, got, err)
		}
	}
}

func TestParseRoles(t *testing.T) {
	const good = `[{"value":"a","team_role":"owner"}]`
	if o, err := ParseRoles("", "", "", ""); o != nil || err != nil {
		t.Fatalf("nothing set: %v %v", o, err)
	}
	if o, err := ParseRoles("/groups", "", good, ""); err != nil || len(o.Map) != 1 {
		t.Fatalf("minimal: %v %v", o, err)
	}
	if o, err := ParseRoles("/groups", "", good, "12h"); err != nil || o.MaxAge != 12*time.Hour {
		t.Fatalf("max age: %v %v", o, err)
	}
	for name, tc := range map[string]struct{ claim, source, roleMap, want, maxAge string }{
		"map without claim":    {"", "", good, "need PROVA_OIDC_ROLES_CLAIM", ""},
		"source without claim": {"", "userinfo", "", "need PROVA_OIDC_ROLES_CLAIM", ""},
		"claim without map":    {"/groups", "", "", "needs PROVA_OIDC_ROLE_MAP", ""},
		"not a pointer":        {"groups", "", good, "starts with /", ""},
		"bad escape":           {"/a~b", "", good, "~0", ""},
		"source":               {"/groups", "saml", good, "PROVA_OIDC_ROLES_SOURCE", ""},
		"not JSON":             {"/groups", "", "admins=owner", "not a JSON list", ""},
		"trailing":             {"/groups", "", good + "x", "after the JSON list", ""},
		"empty list":           {"/groups", "", "[]", "nobody", ""},
		"typo in a key":        {"/groups", "", `[{"value":"a","teamrole":"owner"}]`, "unknown field", ""},
		"no value":             {"/groups", "", `[{"team_role":"owner"}]`, "entry 1", ""},
		"team role":            {"/groups", "", `[{"value":"a","team_role":"admin"}]`, "owner, member, reviewer or viewer", ""},
		"app without role":     {"/groups", "", `[{"value":"a","team_role":"member","app":"X"}]`, "go together", ""},
		"app role":             {"/groups", "", `[{"value":"a","team_role":"member","app":"X","app_role":"owner"}]`, "viewer or editor", ""},
		"gives nothing":        {"/groups", "", `[{"value":"a"}]`, "give a team_role", ""},
		"age without claim":    {"", "", "", "need PROVA_OIDC_ROLES_CLAIM", "12h"},
		"age not a duration":   {"/groups", "", good, "PROVA_OIDC_ROLES_MAX_AGE", "12"},
		"age too short":        {"/groups", "", good, "at least 5m", "10s"},
		"age negative":         {"/groups", "", good, "at least 5m", "-12h"},
		"only app roles":       {"/groups", "", `[{"value":"a","app":"X","app_role":"viewer"}]`, "nobody a team_role", ""},
	} {
		if _, err := ParseRoles(tc.claim, tc.source, tc.roleMap, tc.maxAge); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestHighestRoleWins(t *testing.T) {
	o := &RolesOptions{Map: []RoleGrant{
		{Value: "admin", TeamRole: "owner"}, {Value: "user", TeamRole: "member"},
		{Value: "team", TeamRole: "member", App: "Checkout", AppRole: "editor"},
		{Value: "guest", App: "Checkout", AppRole: "viewer"}, {Value: "guest", App: "Web", AppRole: "viewer"},
	}}
	for _, vs := range [][]string{{"admin", "user", "team", "guest"}, {"guest", "team", "user", "admin"}} {
		r := o.roles(vs)
		if r.TeamRole != "owner" || !reflect.DeepEqual(r.Apps, map[string]string{"Checkout": "editor", "Web": "viewer"}) {
			t.Errorf("%v: %+v", vs, r)
		}
	}
	o.Map = append(o.Map, RoleGrant{Value: "look", TeamRole: "viewer"}, RoleGrant{Value: "check", TeamRole: "reviewer"})
	for want, vs := range map[string][]string{"viewer": {"look", "guest"}, "reviewer": {"check", "look"}, "member": {"look", "user", "check"}, "owner": {"admin", "look"}} {
		if r := o.roles(vs); r.TeamRole != want {
			t.Errorf("%v: %q, want %s", vs, r.TeamRole, want)
		}
	}
	if r := o.roles([]string{"guest", "Admin"}); r.TeamRole != "" {
		t.Errorf("an app role alone, or a value in another case, admits: %+v", r)
	}
}
