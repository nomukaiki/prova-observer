package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAddRule(t *testing.T) {
	block := RuleBlock()
	for name, tc := range map[string]struct{ in, want string }{
		"empty":            {"", block},
		"no newline":       {"# Repo", "# Repo\n\n" + block},
		"one newline":      {"# Repo\n", "# Repo\n\n" + block},
		"blank line":       {"# Repo\n\n", "# Repo\n\n" + block},
		"already there":    {"# Repo\n\n" + block, "# Repo\n\n" + block},
		"old text updated": {"# Repo\n\n" + RuleStart + "\nold rule\n" + RuleEnd + "\n\n## After\n", "# Repo\n\n" + block + "\n## After\n"},
	} {
		got, changed := AddRule(tc.in)
		if got != tc.want {
			t.Errorf("%s: got\n%q\nwant\n%q", name, got, tc.want)
		}
		if changed != (tc.in != tc.want) {
			t.Errorf("%s: changed = %v", name, changed)
		}
		if again, ch := AddRule(got); again != got || ch {
			t.Errorf("%s: not idempotent", name)
		}
	}
	if !strings.Contains(block, Rule) || strings.Count(block, RuleStart) != 1 {
		t.Errorf("block: %q", block)
	}
}

func TestWriteRule(t *testing.T) {
	write := func(dir, name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return string(b)
	}

	// No files: CLAUDE.md is created; AGENTS.md is not.
	dir := t.TempDir()
	wrote, err := WriteRule(dir)
	if err != nil || !reflect.DeepEqual(wrote, []string{"CLAUDE.md"}) {
		t.Fatalf("wrote %v, %v", wrote, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "AGENTS.md")); !os.IsNotExist(err) {
		t.Error("AGENTS.md created")
	}
	if wrote, _ := WriteRule(dir); len(wrote) != 0 {
		t.Errorf("second run wrote %v", wrote)
	}

	// Both files: both get the rule, once.
	dir = t.TempDir()
	write(dir, "CLAUDE.md", "# Notes\n")
	write(dir, "AGENTS.md", "# Agents\n\nBe kind.\n")
	if wrote, _ := WriteRule(dir); !reflect.DeepEqual(wrote, []string{"CLAUDE.md", "AGENTS.md"}) {
		t.Errorf("wrote %v", wrote)
	}
	if wrote, _ := WriteRule(dir); len(wrote) != 0 {
		t.Errorf("second run wrote %v", wrote)
	}
	for _, f := range []string{"CLAUDE.md", "AGENTS.md"} {
		if c := read(dir, f); strings.Count(c, Rule) != 1 {
			t.Errorf("%s:\n%s", f, c)
		}
	}
	if c := read(dir, "AGENTS.md"); !strings.HasPrefix(c, "# Agents\n\nBe kind.\n\n") {
		t.Errorf("AGENTS.md lost its content:\n%s", c)
	}

	// CLAUDE.md that imports AGENTS.md is left alone.
	dir = t.TempDir()
	write(dir, "CLAUDE.md", "@AGENTS.md\n")
	write(dir, "AGENTS.md", "# Agents\n")
	if wrote, _ := WriteRule(dir); !reflect.DeepEqual(wrote, []string{"AGENTS.md"}) {
		t.Errorf("wrote %v", wrote)
	}
	if read(dir, "CLAUDE.md") != "@AGENTS.md\n" {
		t.Error("CLAUDE.md changed")
	}
}
