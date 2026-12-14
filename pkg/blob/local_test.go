package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLocalPartsAndRanges(t *testing.T) {
	s, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exerciseStore(t, s)
	exercisePrefix(t, s)
}

// TestGCSPartsAndRanges runs against a GCS emulator when PROVA_TEST_GCS_ENDPOINT is set
// (e.g. fake-gcs-server -scheme http -port 4443 -backend memory).
func TestGCSPartsAndRanges(t *testing.T) {
	ep := os.Getenv("PROVA_TEST_GCS_ENDPOINT")
	if ep == "" {
		t.Skip("PROVA_TEST_GCS_ENDPOINT not set")
	}
	s, err := NewGCS(context.Background(), GCSOptions{Bucket: "prova-test", Prefix: "t" + strconv.FormatInt(time.Now().UnixNano(), 36) + "/", Endpoint: ep})
	if err != nil {
		t.Fatal(err)
	}
	exerciseStore(t, s)
	exercisePrefix(t, s)
}

// exerciseStore checks the Store contract: parts joined in order (more than one compose
// round), ranged reads, stat, abort and delete.
func exerciseStore(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	var many strings.Builder
	for i := range 40 {
		p := strconv.Itoa(i) + ","
		many.WriteString(p)
		if _, err := s.WritePart(ctx, "org/ev/many", i, strings.NewReader(p)); err != nil {
			t.Fatal(err)
		}
	}
	if info, err := s.Complete(ctx, "org/ev/many", 40, "text/plain"); err != nil || info.Size != int64(many.Len()) {
		t.Fatalf("complete 40 parts: %+v %v", info, err)
	}
	r, err := s.Open(ctx, "org/ev/many", 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(r); string(b) != many.String() {
		t.Fatalf("joined = %q", b)
	}
	_ = r.Close()
	if _, err := s.WritePart(ctx, "org/ev/aborted", 0, strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if err := s.Abort(ctx, "org/ev/aborted", 1); err != nil {
		t.Fatal(err)
	}
	key := "org/ev/video.mp4"
	for i, p := range []string{"hello ", "range ", "world"} {
		n, err := s.WritePart(ctx, key, i, strings.NewReader(p))
		if err != nil || n != int64(len(p)) {
			t.Fatalf("part %d: n=%d err=%v", i, n, err)
		}
	}
	info, err := s.Complete(ctx, key, 3, "video/mp4")
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte("hello range world"))
	if info.Size != 17 || info.SHA256 != hex.EncodeToString(want[:]) {
		t.Fatalf("info = %+v", info)
	}
	r, err = s.Open(ctx, key, 6, 5)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	_ = r.Close()
	if string(b) != "range" {
		t.Fatalf("range read = %q", b)
	}
	st, err := s.Stat(ctx, key)
	if err != nil || st.ContentType != "video/mp4" || st.Size != 17 {
		t.Fatalf("stat = %+v, %v", st, err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(ctx, key, 0, -1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open after delete: %v", err)
	}
}

func TestValidKey(t *testing.T) {
	for _, k := range []string{"", "/abs", "a/../b", "a//b", "a/b c", "a/\x00"} {
		if ValidKey(k) == nil {
			t.Errorf("ValidKey(%q) accepted", k)
		}
	}
	if err := ValidKey("org-1/ev_2/file.png"); err != nil {
		t.Error(err)
	}
}

// exercisePrefix checks DeletePrefix: one team's objects and unfinished uploads go, another
// team's whose id starts the same stay.
func exercisePrefix(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	pd, ok := s.(PrefixDeleter)
	if !ok {
		t.Fatal("store cannot delete by prefix")
	}
	for _, k := range []string{"team1/p1/e1", "team1/p2/e2", "team10/p1/e1"} {
		if _, err := s.Put(ctx, k, strings.NewReader("x"), "text/plain"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.WritePart(ctx, "team1/p3/e3", 0, strings.NewReader("part")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "team1", "../", "/"} {
		if err := pd.DeletePrefix(ctx, bad); err == nil {
			t.Fatalf("DeletePrefix(%q) accepted", bad)
		}
	}
	if err := pd.DeletePrefix(ctx, "team1/"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"team1/p1/e1", "team1/p2/e2"} {
		if _, err := s.Stat(ctx, k); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s after DeletePrefix: %v", k, err)
		}
	}
	if _, err := s.Complete(ctx, "team1/p3/e3", 1, "text/plain"); err == nil {
		t.Fatal("unfinished upload survived DeletePrefix")
	}
	if _, err := s.Stat(ctx, "team10/p1/e1"); err != nil {
		t.Fatalf("other team's object: %v", err)
	}
	if err := pd.DeletePrefix(ctx, "team1/"); err != nil {
		t.Fatalf("second DeletePrefix: %v", err)
	}
}
