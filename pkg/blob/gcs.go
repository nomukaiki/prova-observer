package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"cloud.google.com/go/storage"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
)

// GCS stores objects in a Google Cloud Storage bucket, or any server that speaks the GCS
// JSON API (for example fake-gcs-server). Parts are separate objects, joined with compose
// (at most 32 sources per call, so long uploads compose in rounds).
type GCS struct {
	client *storage.Client
	bucket *storage.BucketHandle
	prefix string
}

// GCSOptions configures NewGCS.
type GCSOptions struct {
	Bucket string
	// Prefix is prepended to every key, e.g. "prova/".
	Prefix string
	// Endpoint overrides the API endpoint for GCS-compatible servers, e.g.
	// http://fake-gcs:4443. Requests are then sent without Google credentials.
	Endpoint string
}

// NewGCS connects with Application Default Credentials (workload identity, a service
// account key file in GOOGLE_APPLICATION_CREDENTIALS, or gcloud credentials).
func NewGCS(ctx context.Context, o GCSOptions) (*GCS, error) {
	if o.Bucket == "" {
		return nil, errors.New("blob: GCS storage needs a bucket (PROVA_GCS_BUCKET)")
	}
	var opts []option.ClientOption
	if o.Endpoint != "" {
		opts = append(opts, option.WithEndpoint(strings.TrimSuffix(o.Endpoint, "/")+"/storage/v1/"), option.WithoutAuthentication(), storage.WithJSONReads())
	}
	c, err := storage.NewClient(ctx, opts...)
	if err != nil {
		return nil, err
	}
	g := &GCS{client: c, bucket: c.Bucket(o.Bucket), prefix: o.Prefix}
	if o.Endpoint != "" {
		// Emulators start empty: create the bucket (an existing one is fine).
		_ = g.bucket.Create(ctx, "emulator", nil)
	}
	return g, nil
}

// Close releases the client.
func (g *GCS) Close() error { return g.client.Close() }

func (g *GCS) name(key string) string { return g.prefix + "objects/" + key }
func (g *GCS) partName(key string, n int) string {
	return g.prefix + "uploads/" + key + "/" + strconv.Itoa(n)
}

func (g *GCS) write(ctx context.Context, name string, r io.Reader, contentType string) (int64, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := g.bucket.Object(name).NewWriter(ctx)
	w.ContentType = contentType
	n, err := io.Copy(w, r)
	if err != nil {
		cancel() // abandons the object
		_ = w.Close()
		return n, err
	}
	return n, w.Close()
}

func (g *GCS) Put(ctx context.Context, key string, r io.Reader, contentType string) (Info, error) {
	if err := ValidKey(key); err != nil {
		return Info{}, err
	}
	hr := newHashingReader(r)
	if _, err := g.write(ctx, g.name(key), hr, contentType); err != nil {
		return Info{}, err
	}
	return Info{Size: hr.n, SHA256: hr.sum(), ContentType: contentType}, nil
}

func (g *GCS) WritePart(ctx context.Context, key string, n int, r io.Reader) (int64, error) {
	if err := ValidKey(key); err != nil {
		return 0, err
	}
	return g.write(ctx, g.partName(key, n), r, "application/octet-stream")
}

func (g *GCS) Complete(ctx context.Context, key string, parts int, contentType string) (Info, error) {
	if err := ValidKey(key); err != nil {
		return Info{}, err
	}
	if parts == 0 {
		return g.Put(ctx, key, strings.NewReader(""), contentType)
	}
	srcs := make([]string, parts)
	for i := range srcs {
		srcs[i] = g.partName(key, i)
	}
	var temps []string
	for round := 0; len(srcs) > 32; round++ {
		var next []string
		for i := 0; i < len(srcs); i += 32 {
			end := min(i+32, len(srcs))
			dst := fmt.Sprintf("%suploads/%s/compose-%d-%d", g.prefix, key, round, i/32)
			if err := g.compose(ctx, dst, srcs[i:end], "application/octet-stream"); err != nil {
				return Info{}, err
			}
			next = append(next, dst)
			temps = append(temps, dst)
		}
		srcs = next
	}
	if err := g.compose(ctx, g.name(key), srcs, contentType); err != nil {
		return Info{}, err
	}
	for i := 0; i < parts; i++ {
		_ = g.bucket.Object(g.partName(key, i)).Delete(ctx)
	}
	for _, t := range temps {
		_ = g.bucket.Object(t).Delete(ctx)
	}
	// Hash the final object (one sequential read).
	r, err := g.bucket.Object(g.name(key)).NewReader(ctx)
	if err != nil {
		return Info{}, err
	}
	defer r.Close()
	hr := newHashingReader(r)
	if _, err := io.Copy(io.Discard, hr); err != nil {
		return Info{}, err
	}
	return Info{Size: hr.n, SHA256: hr.sum(), ContentType: contentType}, nil
}

func (g *GCS) compose(ctx context.Context, dst string, srcs []string, contentType string) error {
	handles := make([]*storage.ObjectHandle, len(srcs))
	for i, s := range srcs {
		handles[i] = g.bucket.Object(s)
	}
	c := g.bucket.Object(dst).ComposerFrom(handles...)
	c.ContentType = contentType
	_, err := c.Run(ctx)
	return err
}

func (g *GCS) Abort(ctx context.Context, key string, parts int) error {
	if err := ValidKey(key); err != nil {
		return err
	}
	for i := 0; i < parts; i++ {
		if err := g.bucket.Object(g.partName(key, i)).Delete(ctx); err != nil && !errors.Is(err, storage.ErrObjectNotExist) {
			return err
		}
	}
	return nil
}

func (g *GCS) Open(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	if err := ValidKey(key); err != nil {
		return nil, err
	}
	r, err := g.bucket.Object(g.name(key)).NewRangeReader(ctx, offset, length)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil, ErrNotFound
	}
	return r, err
}

func (g *GCS) Stat(ctx context.Context, key string) (Info, error) {
	if err := ValidKey(key); err != nil {
		return Info{}, err
	}
	a, err := g.bucket.Object(g.name(key)).Attrs(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return Info{}, ErrNotFound
	}
	if err != nil {
		return Info{}, err
	}
	return Info{Size: a.Size, ContentType: a.ContentType}, nil
}

func (g *GCS) Delete(ctx context.Context, key string) error {
	if err := ValidKey(key); err != nil {
		return err
	}
	err := g.bucket.Object(g.name(key)).Delete(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil
	}
	return err
}

// DeletePrefix removes every object and unfinished upload under prefix ("<segment>/...").
func (g *GCS) DeletePrefix(ctx context.Context, prefix string) error {
	if err := validPrefix(prefix); err != nil {
		return err
	}
	for _, p := range []string{g.prefix + "objects/" + prefix, g.prefix + "uploads/" + prefix} {
		it := g.bucket.Objects(ctx, &storage.Query{Prefix: p})
		for {
			a, err := it.Next()
			if errors.Is(err, iterator.Done) {
				break
			}
			if err != nil {
				return err
			}
			if err := g.bucket.Object(a.Name).Delete(ctx); err != nil && !errors.Is(err, storage.ErrObjectNotExist) {
				return err
			}
		}
	}
	return nil
}
