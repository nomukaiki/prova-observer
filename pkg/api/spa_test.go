package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSPAFillsOrigin(t *testing.T) {
	web := fstest.MapFS{
		"index.html":  {Data: []byte(`<meta property="og:image" content="__PROVA_ORIGIN__/og-image.png">`)},
		"favicon.ico": {Data: []byte("ico")},
	}
	h := spa(web, func(context.Context) string { return "https://acme.prova.observer" }, nil)
	for _, p := range []string{"/", "/proofs/123"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		body := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(body, `content="https://acme.prova.observer/og-image.png"`) {
			t.Errorf("%s: %d %q", p, rec.Code, body)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("%s: content type %q", p, ct)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))
	if rec.Code != 200 || rec.Body.String() != "ico" {
		t.Errorf("favicon: %d %q", rec.Code, rec.Body.String())
	}
}

func TestSPALupa(t *testing.T) {
	web := fstest.MapFS{"index.html": {Data: []byte(`<head><script type="module" src="/assets/index.js"></script></head>`)}}
	origin := func(context.Context) string { return "https://acme.prova.observer" }
	get := func(l *Lupa) (string, http.Header) {
		rec := httptest.NewRecorder()
		securityHeaders(spa(web, origin, l)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/proofs/123", nil))
		return rec.Body.String(), rec.Header()
	}

	// Off by default: people who host Prova themselves report to nobody.
	body, h := get(nil)
	if strings.Contains(body, "lupa") || strings.Contains(h.Get("Content-Security-Policy"), "script-src") {
		t.Errorf("without Lupa: %q %q", body, h.Get("Content-Security-Policy"))
	}

	body, h = get(&Lupa{Origin: "https://lupa.observer", WriteKey: "lw_test"})
	for _, want := range []string{
		`src="https://lupa.observer/lupa.js"`, `data-write-key="lw_test"`, `data-clicks`,
		`data-persistence="memory"`,    // nothing is stored in the browser
		`data-auto-page-views="false"`, // or Lupa would get addresses, with ids in them
	} {
		if !strings.Contains(body, want) {
			t.Errorf("tag lacks %s: %q", want, body)
		}
	}
	if strings.Index(body, "lupa.js") < strings.Index(body, "/assets/index.js") {
		t.Error("Lupa must come after the web UI's script, or a slow Lupa holds it up")
	}
	csp := h.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self';", "script-src 'self' https://lupa.observer;", "connect-src 'self' https://lupa.observer"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP lacks %q: %q", want, csp)
		}
	}
	if got := h.Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("Referrer-Policy %q would tell the next site the team's address", got)
	}
}

func TestLupaValidate(t *testing.T) {
	if err := (&Lupa{Origin: "https://lupa.observer", WriteKey: "lw_e9cf"}).validate(); err != nil {
		t.Error(err)
	}
	for _, l := range []Lupa{{}, {Origin: "https://lupa.observer/", WriteKey: "lw_a"}, {Origin: "lupa.observer", WriteKey: "lw_a"},
		{Origin: "https://lupa.observer; script-src *", WriteKey: "lw_a"}, {Origin: "https://lupa.observer", WriteKey: "lp_secret"}, {Origin: "https://lupa.observer", WriteKey: `lw_"`}} {
		if l.validate() == nil {
			t.Errorf("%+v is accepted", l)
		}
	}
}
