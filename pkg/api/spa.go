package api

import (
	"bytes"
	"context"
	"html"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// originPlaceholder in index.html is replaced with the team's origin, so Open Graph tags
// carry absolute URLs (link previews need them).
const originPlaceholder = "__PROVA_ORIGIN__"

const placeholder = `<!doctype html><meta charset="utf-8"><title>Prova</title>
<body style="font-family:system-ui;max-width:40rem;margin:4rem auto">
<h1>Prova API is running</h1>
<p>The web UI is not built into this binary. Run <code>make web</code> and restart, or use the dev server (<code>npm run dev</code> in <code>web/</code>).</p>`

// spa serves the built web UI: files when they exist, otherwise index.html so client-side
// routes such as /proofs/{id} work on reload. origin gives the team's public origin; lupa, when
// not nil, adds usage analytics.
func spa(web fs.FS, origin func(context.Context) string, lupa *Lupa) http.Handler {
	if web == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(placeholder))
		})
	}
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p != "" {
			if st, err := fs.Stat(web, p); err == nil && !st.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			if path.Ext(p) != "" {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		csp := "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'"
		if lupa != nil {
			csp += lupa.CSP()
			// Lupa records which site a visitor came from. From one team's address to another
			// site of the host that would be the team's name, so it is not sent on.
			w.Header().Set("Referrer-Policy", "same-origin")
		}
		w.Header().Set("Content-Security-Policy", csp)
		page, err := fs.ReadFile(web, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		page = bytes.ReplaceAll(page, []byte(originPlaceholder), []byte(html.EscapeString(origin(r.Context()))))
		if lupa != nil {
			page = bytes.Replace(page, []byte("</head>"), []byte(lupa.ScriptTag()+"</head>"), 1)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(page))
	})
}
