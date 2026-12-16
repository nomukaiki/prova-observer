// Package experts reads review expert packages (ADR 0044): a directory with expert.yaml
// (what the expert checks) and SKILL.md (how it reviews), plus optional references/*.md,
// that installs into an application as a review lane.
package experts

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// APIVersion is the only manifest version this package reads.
const APIVersion = "prova.observer/expert/v1"

// Limits on a package.
const (
	MaxInstructions = 200_000 // characters of instructions, references included
	MaxCriteria     = 50
	MaxFiles        = 200
	MaxFileSize     = 1 << 20
)

// Severities and categories a criterion may name (the comment ones, ADR 0043).
var (
	Severities = []string{"blocker", "major", "minor"}
	Categories = []string{"flow", "visual", "copy", "accessibility", "other"}
	Evidence   = []string{"screenshot", "video", "http", "log"}
)

// Criterion is one thing the expert checks.
type Criterion struct {
	ID          string `yaml:"id" json:"id"`
	Title       string `yaml:"title" json:"title"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Severity    string `yaml:"severity,omitempty" json:"severity,omitempty"`
	Category    string `yaml:"category,omitempty" json:"category,omitempty"`
}

// LaneDefaults is how the expert suggests its lane is set up.
type LaneDefaults struct {
	Required *bool  `yaml:"required,omitempty"`
	SignOff  string `yaml:"sign_off,omitempty"`
}

// Manifest is expert.yaml.
type Manifest struct {
	APIVersion   string       `yaml:"apiVersion"`
	Name         string       `yaml:"name"`
	Title        string       `yaml:"title"`
	Version      string       `yaml:"version"`
	Description  string       `yaml:"description"`
	Authors      []string     `yaml:"authors,omitempty"`
	License      string       `yaml:"license,omitempty"`
	Homepage     string       `yaml:"homepage,omitempty"`
	Evidence     []string     `yaml:"evidence,omitempty"`
	Criteria     []Criterion  `yaml:"criteria"`
	Instructions string       `yaml:"instructions,omitempty"`
	Lane         LaneDefaults `yaml:"lane,omitempty"`
}

// Package is a loaded, checked expert.
type Package struct {
	Manifest Manifest
	// Instructions is SKILL.md without its front matter, followed by the references.
	Instructions string
	// Digest is "sha256:" and the hash of every file's path and content, in path order.
	Digest string
}

var (
	nameRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	criterionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	versionRe   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$`)
)

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

// Load reads and checks the package at the root of fsys.
func Load(fsys fs.FS) (Package, error) {
	var pkg Package
	raw, err := fs.ReadFile(fsys, "expert.yaml")
	if err != nil {
		return pkg, errors.New("expert.yaml not found at the package root")
	}
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&pkg.Manifest); err != nil {
		return pkg, fmt.Errorf("expert.yaml: %w", err)
	}
	m := &pkg.Manifest
	if err := m.check(); err != nil {
		return pkg, fmt.Errorf("expert.yaml: %w", err)
	}
	if m.Instructions == "" {
		m.Instructions = "SKILL.md"
	}
	if !fs.ValidPath(m.Instructions) || path.Ext(m.Instructions) != ".md" {
		return pkg, errors.New("expert.yaml: instructions must be a .md file inside the package")
	}
	skill, err := fs.ReadFile(fsys, m.Instructions)
	if err != nil {
		return pkg, fmt.Errorf("%s not found", m.Instructions)
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(stripFrontMatter(string(skill))))
	refs, _ := fs.Glob(fsys, "references/*.md")
	sort.Strings(refs)
	for _, r := range refs {
		body, err := fs.ReadFile(fsys, r)
		if err != nil {
			return pkg, err
		}
		fmt.Fprintf(&b, "\n\n## Reference: %s\n\n%s", path.Base(r), strings.TrimSpace(string(body)))
	}
	pkg.Instructions = b.String()
	if pkg.Instructions == "" {
		return pkg, fmt.Errorf("%s is empty", m.Instructions)
	}
	if n := len([]rune(pkg.Instructions)); n > MaxInstructions {
		return pkg, fmt.Errorf("instructions and references are %d characters; at most %d", n, MaxInstructions)
	}
	pkg.Digest, err = Digest(fsys)
	return pkg, err
}

func (m *Manifest) check() error {
	switch {
	case m.APIVersion != APIVersion:
		return fmt.Errorf("apiVersion must be %q", APIVersion)
	case !nameRe.MatchString(m.Name):
		return errors.New("name must be lower-case letters, digits and '-', at most 64")
	case strings.TrimSpace(m.Title) == "" || len(m.Title) > 80:
		return errors.New("title is required (at most 80 characters)")
	case !versionRe.MatchString(m.Version):
		return errors.New("version must be semantic, like 1.2.0")
	case strings.TrimSpace(m.Description) == "" || len(m.Description) > 1000:
		return errors.New("description is required (at most 1000 characters)")
	case len(m.Criteria) == 0 || len(m.Criteria) > MaxCriteria:
		return fmt.Errorf("criteria: between 1 and %d", MaxCriteria)
	case m.Lane.SignOff != "" && m.Lane.SignOff != "any" && m.Lane.SignOff != "person":
		return errors.New("lane.sign_off must be any or person")
	}
	for _, e := range m.Evidence {
		if !oneOf(e, Evidence) {
			return fmt.Errorf("evidence %q: use %s", e, strings.Join(Evidence, ", "))
		}
	}
	seen := map[string]bool{}
	for i, c := range m.Criteria {
		if err := CheckCriterion(c); err != nil {
			return fmt.Errorf("criteria[%d]: %w", i, err)
		}
		if seen[c.ID] {
			return fmt.Errorf("criteria[%d]: id %q twice", i, c.ID)
		}
		seen[c.ID] = true
	}
	return nil
}

// CheckCriterion checks one criterion, from a package or typed in by a person.
func CheckCriterion(c Criterion) error {
	switch {
	case !criterionRe.MatchString(c.ID):
		return errors.New("id must be letters, digits, '-' and '_', at most 64")
	case strings.TrimSpace(c.Title) == "" || len(c.Title) > 120:
		return errors.New("title is required (at most 120 characters)")
	case len(c.Description) > 2000:
		return errors.New("description: at most 2000 characters")
	case c.Severity != "" && !oneOf(c.Severity, Severities):
		return fmt.Errorf("severity must be one of %s", strings.Join(Severities, ", "))
	case c.Category != "" && !oneOf(c.Category, Categories):
		return fmt.Errorf("category must be one of %s", strings.Join(Categories, ", "))
	}
	return nil
}

// stripFrontMatter drops a leading "---" YAML block (Agent Skills front matter).
func stripFrontMatter(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	if !strings.HasPrefix(s, "---\n") && !strings.HasPrefix(s, "---\r\n") {
		return s
	}
	rest := s[strings.Index(s, "\n")+1:]
	for {
		i := strings.Index(rest, "\n")
		line := rest
		if i >= 0 {
			line = rest[:i]
		}
		if strings.TrimRight(line, "\r") == "---" {
			if i < 0 {
				return ""
			}
			return rest[i+1:]
		}
		if i < 0 {
			return s
		}
		rest = rest[i+1:]
	}
}

// Digest hashes every regular file of fsys (path, NUL, length, content), in path order.
func Digest(fsys fs.FS) (string, error) {
	var files []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(files) > MaxFiles {
		return "", fmt.Errorf("the package has %d files; at most %d", len(files), MaxFiles)
	}
	sort.Strings(files)
	h := sha256.New()
	for _, f := range files {
		body, err := fs.ReadFile(fsys, f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", f, len(body))
		h.Write(body)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
