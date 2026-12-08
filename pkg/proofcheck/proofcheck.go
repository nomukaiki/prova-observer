// Package proofcheck decides whether a change needs a Prova proof: it matches the files a
// change touches against a repository's UI paths. The GitHub App's pull request check and
// the Claude Code plugin's hook (plugins/prova/hooks/proof-check.sh) apply the same rules
// and read the same configuration file, .prova.yml at the repository root.
package proofcheck

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"
)

// ConfigFile is the repository configuration file, at the repository root.
const ConfigFile = ".prova.yml"

// Modes say what happens when UI paths changed and no proof is linked.
const (
	ModeRemind = "remind" // remind the agent; the pull request check is neutral (default)
	ModeBlock  = "block"  // stop the agent's pull request; the pull request check fails
	ModeOff    = "off"    // no hook reminder and no pull request check
)

//go:embed default-ui-paths.txt
var defaultsSrc string

// DefaultUIPaths returns the globs used when .prova.yml sets no ui_paths. They cover the
// common web, server-rendered and mobile frameworks and exclude tests and generated code.
func DefaultUIPaths() []string { return lines(defaultsSrc) }

func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

// Config is a repository's .prova.yml.
type Config struct {
	// UIPaths are globs, relative to the repository root. Empty means DefaultUIPaths.
	UIPaths []string
	// ExtraUIPaths are added to the defaults (extra_ui_paths), when UIPaths is empty.
	ExtraUIPaths []string
	// Mode is remind, block or off. Empty means remind.
	Mode string
}

// ParseConfig reads .prova.yml. It accepts the small YAML subset the file documents (and
// the plugin's hook can read without a YAML library): top-level "key: value" pairs and
// lists of "- item" under ui_paths or extra_ui_paths. Comments start with #.
//
//	proof_check: remind      # remind | block | off
//	ui_paths:                # replaces the defaults
//	  - "web/src/**"
//	  - "!web/src/gen/**"
func ParseConfig(b []byte) (Config, error) {
	var c Config
	var list *[]string
	for i, raw := range strings.Split(string(b), "\n") {
		line := stripComment(raw)
		if strings.TrimSpace(line) == "" {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
			if list == nil {
				return c, fmt.Errorf("%s line %d: list item outside ui_paths or extra_ui_paths", ConfigFile, i+1)
			}
			if v := unquote(strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))); v != "" {
				*list = append(*list, v)
			}
			continue
		}
		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			return c, fmt.Errorf("%s line %d: expected \"key: value\"", ConfigFile, i+1)
		}
		list = nil
		val = unquote(strings.TrimSpace(val))
		switch strings.TrimSpace(key) {
		case "ui_paths":
			list = &c.UIPaths
		case "extra_ui_paths":
			list = &c.ExtraUIPaths
		case "proof_check":
			switch val {
			case ModeRemind, ModeBlock, ModeOff:
				c.Mode = val
			default:
				return c, fmt.Errorf("%s line %d: proof_check must be remind, block or off", ConfigFile, i+1)
			}
		}
		// Other keys are ignored so the file can grow.
	}
	return c, nil
}

func stripComment(s string) string {
	inQuote := byte(0)
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case inQuote != 0 && ch == inQuote:
			inQuote = 0
		case inQuote == 0 && (ch == '"' || ch == '\''):
			inQuote = ch
		case inQuote == 0 && ch == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return s[:i]
		}
	}
	return s
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// EffectiveMode returns the mode, defaulting to remind.
func (c Config) EffectiveMode() string {
	if c.Mode == "" {
		return ModeRemind
	}
	return c.Mode
}

// Patterns returns the globs in force.
func (c Config) Patterns() []string {
	if len(c.UIPaths) > 0 {
		return c.UIPaths
	}
	return append(DefaultUIPaths(), c.ExtraUIPaths...)
}

// Match returns the files that are UI paths: they match an including glob and no
// excluding (!) glob.
func (c Config) Match(files []string) []string {
	var inc, exc []*regexp.Regexp
	for _, p := range c.Patterns() {
		if strings.HasPrefix(p, "!") {
			exc = append(exc, GlobRegexp(p[1:]))
		} else {
			inc = append(inc, GlobRegexp(p))
		}
	}
	var out []string
	for _, f := range files {
		if matchAny(inc, f) && !matchAny(exc, f) {
			out = append(out, f)
		}
	}
	return out
}

func matchAny(rs []*regexp.Regexp, s string) bool {
	for _, r := range rs {
		if r.MatchString(s) {
			return true
		}
	}
	return false
}

// GlobRegexp compiles a glob: "**/" matches any number of folders (including none), "**"
// anything, "*" anything within one folder, "?" one character other than "/". The glob is
// anchored at the repository root. The hook script converts globs the same way.
func GlobRegexp(glob string) *regexp.Regexp {
	glob = strings.TrimPrefix(glob, "/")
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		switch {
		case strings.HasPrefix(glob[i:], "**/"):
			b.WriteString("(.*/)?")
			i += 2
		case strings.HasPrefix(glob[i:], "**"):
			b.WriteString(".*")
			i++
		case glob[i] == '*':
			b.WriteString("[^/]*")
		case glob[i] == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}
