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
	h := spa(web, func(context.Context) string { return "https://acme.prova.observer" })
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
