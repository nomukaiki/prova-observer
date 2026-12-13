package oauth

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nomukaiki/prova-observer/pkg/migrations"
)

func TestResolveMetadataDocumentClient(t *testing.T) {
	url := os.Getenv("PROVA_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("PROVA_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	pg, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pg.Close)
	if err := migrations.Postgres(ctx, pg, t.Logf); err != nil {
		t.Fatal(err)
	}

	var fetches atomic.Int32
	var mode atomic.Value // "ok", "down", "gone"
	mode.Store("ok")
	var id string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		switch mode.Load() {
		case "down":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "gone":
			http.NotFound(w, r)
		default:
			w.Header().Set("Cache-Control", "max-age=0")
			fmt.Fprintf(w, claudeDocument, id, `,"logo_uri":"https://claude.ai/logo.png"`)
		}
	}))
	t.Cleanup(ts.Close)
	id = ts.URL + "/oauth/" + strings.ReplaceAll(t.Name(), "/", "-") + fmt.Sprint(time.Now().UnixNano())
	s := &Server{o: Options{Store: NewStore(pg), MetadataClient: ts.Client()}, log: slog.Default()}

	c, reason, err := s.resolveClient(ctx, id)
	if err != nil || c == nil || c.Name != "Claude" || c.LogoURI != "https://claude.ai/logo.png" {
		t.Fatalf("first fetch: %+v %q %v", c, reason, err)
	}
	stored, err := s.o.Store.getClient(ctx, id)
	if err != nil || stored == nil || stored.LogoURI != c.LogoURI || stored.ExpiresAt.IsZero() {
		t.Fatalf("stored: %+v %v", stored, err)
	}

	// max-age=0: every authorization fetches again.
	if c, _, _ := s.resolveClient(ctx, id); c == nil || fetches.Load() != 2 {
		t.Fatalf("refetch: %+v, %d fetches", c, fetches.Load())
	}

	// The client's host is down: the copy fetched a moment ago still works.
	mode.Store("down")
	if c, reason, err := s.resolveClient(ctx, id); c == nil || err != nil {
		t.Fatalf("outage: %+v %q %v", c, reason, err)
	}

	// The document is gone: the client is refused even though a copy is cached.
	mode.Store("gone")
	if c, reason, err := s.resolveClient(ctx, id); c != nil || err != nil || !strings.Contains(reason, "HTTP 404") {
		t.Fatalf("gone: %+v %q %v", c, reason, err)
	}

	// A fresh copy is used without fetching.
	mode.Store("ok")
	future := time.Now().Add(time.Hour)
	stored.ExpiresAt = future
	if err := s.o.Store.saveClient(ctx, stored); err != nil {
		t.Fatal(err)
	}
	before := fetches.Load()
	if c, _, _ := s.resolveClient(ctx, id); c == nil || fetches.Load() != before {
		t.Fatalf("cached: %+v, fetched again", c)
	}

	// A dynamically registered id never resolves as a metadata document and vice versa.
	if c, reason, _ := s.resolveClient(ctx, "sdc_doesnotexist"); c != nil || !strings.Contains(reason, "Unknown application") {
		t.Fatalf("unknown dcr: %+v %q", c, reason)
	}
}
