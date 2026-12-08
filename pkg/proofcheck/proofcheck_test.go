package proofcheck

import (
	"reflect"
	"testing"
)

// globCases are shared with the hook test, which checks the script matches the same way.
var globCases = []struct {
	glob, file string
	want       bool
}{
	{"**/*.tsx", "App.tsx", true},
	{"**/*.tsx", "web/src/pages/Home.tsx", true},
	{"**/*.tsx", "web/src/main.ts", false},
	{"web/src/**", "web/src/a/b.ts", true},
	{"web/src/**", "web/srcx/a.ts", false},
	{"web/*.css", "web/a.css", true},
	{"web/*.css", "web/a/b.css", false},
	{"**/pages/**", "pages/index.js", true},
	{"**/pages/**", "app/pages/x/y.rb", true},
	{"**/app/**/page.*", "src/app/settings/page.tsx", true},
	{"**/app/**/page.*", "src/app/page.tsx", true},
	{"templates/?.html", "templates/a.html", true},
	{"templates/?.html", "templates/ab.html", false},
	{"/README.md", "README.md", true},
	{"a.b", "axb", false},
	{"**/*View.swift", "App/Sources/ProfileView.swift", true},
}

func TestGlobRegexp(t *testing.T) {
	for _, c := range globCases {
		if got := GlobRegexp(c.glob).MatchString(c.file); got != c.want {
			t.Errorf("%q vs %q = %v, want %v", c.glob, c.file, got, c.want)
		}
	}
}

func TestDefaults(t *testing.T) {
	c := Config{}
	got := c.Match([]string{
		"web/src/pages/Proofs.tsx", "web/src/styles.css", "app/views/users/show.html.erb",
		"src/app/settings/page.tsx", "lib/screens/home.dart",
		"pkg/api/proofs.go", "go.mod", "README.md",
		"web/src/pages/Proofs.test.tsx", "web/src/gen/prova/v1/proof_pb.ts", "src/Button.stories.tsx",
		"node_modules/x/index.html",
	})
	want := []string{"web/src/pages/Proofs.tsx", "web/src/styles.css", "app/views/users/show.html.erb", "src/app/settings/page.tsx", "lib/screens/home.dart"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Match = %v\nwant %v", got, want)
	}
	if c.EffectiveMode() != ModeRemind {
		t.Error("default mode")
	}
}

func TestParseConfig(t *testing.T) {
	c, err := ParseConfig([]byte(`# Prova
proof_check: block   # stop PRs without a proof
ui_paths:
  - "web/src/**"
  - '!web/src/gen/**'
  - docs/site/*.md # comment
other: ignored
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModeBlock || !reflect.DeepEqual(c.UIPaths, []string{"web/src/**", "!web/src/gen/**", "docs/site/*.md"}) {
		t.Fatalf("%+v", c)
	}
	if got := c.Match([]string{"web/src/App.tsx", "web/src/gen/x.ts", "docs/site/a.md", "app/x.tsx"}); !reflect.DeepEqual(got, []string{"web/src/App.tsx", "docs/site/a.md"}) {
		t.Errorf("Match = %v", got)
	}

	extra, err := ParseConfig([]byte("extra_ui_paths:\n  - \"emails/**\"\n"))
	if err != nil || len(extra.Match([]string{"emails/welcome.txt", "web/a.tsx"})) != 2 {
		t.Errorf("extra_ui_paths: %+v %v", extra, err)
	}

	for _, bad := range []string{"proof_check: maybe\n", "- orphan\n", "just text\n"} {
		if _, err := ParseConfig([]byte(bad)); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}
