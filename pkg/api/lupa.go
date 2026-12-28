package api

import (
	"errors"
	"html"
	"net/url"
	"regexp"
	"strings"

	"github.com/nomukaiki/prova-observer/pkg/buildinfo"
)

// Lupa turns on usage analytics with Lupa (https://github.com/nomukaiki/lupa-observer) in the
// web UI (ADR 0059). The web UI names every page itself (web/src/analytics.ts), so addresses,
// which hold team names and ids, are never sent, and nothing is stored in the browser. A
// distribution can put ScriptTag and CSP in pages of its own; they have to call lupa.page with
// a fixed name as well.
type Lupa struct {
	// Origin is where Lupa runs, e.g. https://lupa.observer.
	Origin string
	// WriteKey says which app the events belong to. It is in the page, so not a secret.
	WriteKey string
}

var lupaKey = regexp.MustCompile(`^lw_[0-9a-zA-Z]+$`)

func (l *Lupa) validate() error {
	u, err := url.Parse(l.Origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || l.Origin != u.Scheme+"://"+u.Host || strings.ContainsAny(u.Host, " ;,'\"*@") {
		return errors.New("api: Lupa.Origin must be an origin such as https://lupa.observer")
	}
	if !lupaKey.MatchString(l.WriteKey) {
		return errors.New("api: Lupa.WriteKey must be a write key (lw_...)")
	}
	return nil
}

// ScriptTag is Lupa's script tag. It goes after the page's own scripts: deferred scripts run in
// order, so a slow Lupa cannot hold the page up.
func (l *Lupa) ScriptTag() string {
	return `<script defer src="` + html.EscapeString(l.Origin) + `/lupa.js" data-write-key="` + html.EscapeString(l.WriteKey) +
		`" data-persistence="memory" data-clicks data-auto-page-views="false" data-app-version="` + html.EscapeString(buildinfo.Version) + `"></script>`
}

// CSP is what to add to the Content-Security-Policy of a page with the tag, after its default-src.
func (l *Lupa) CSP() string {
	return "; script-src 'self' " + l.Origin + "; connect-src 'self' " + l.Origin
}
