package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Local stores objects under a directory: objects/<key> and uploads/<key>/<part>.
// Content types are kept in a sidecar file objects/<key>.type.
type Local struct {
	dir string
}

// NewLocal creates dir if needed.
func NewLocal(dir string) (*Local, error) {
	if dir == "" {
		return nil, errors.New("blob: local storage needs a directory (PROVA_STORAGE_DIR)")
	}
	for _, d := range []string{"objects", "uploads", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o750); err != nil {
			return nil, err
		}
	}
	return &Local{dir: dir}, nil
}

func (l *Local) object(key string) string {
	return filepath.Join(l.dir, "objects", filepath.FromSlash(key))
}
func (l *Local) part(key string, n int) string {
	return filepath.Join(l.dir, "uploads", filepath.FromSlash(key), strconv.Itoa(n))
}

// writeAtomic streams r into a temp file and renames it to dst.
func (l *Local) writeAtomic(dst string, r io.Reader) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Join(l.dir, "tmp"), "w-*")
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(tmp, r)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return n, err
	}
	return n, os.Rename(tmp.Name(), dst)
}

func (l *Local) Put(_ context.Context, key string, r io.Reader, contentType string) (Info, error) {
	if err := ValidKey(key); err != nil {
		return Info{}, err
	}
	hr := newHashingReader(r)
	if _, err := l.writeAtomic(l.object(key), hr); err != nil {
		return Info{}, err
	}
	if err := os.WriteFile(l.object(key)+".type", []byte(contentType), 0o640); err != nil {
		return Info{}, err
	}
	return Info{Size: hr.n, SHA256: hr.sum(), ContentType: contentType}, nil
}

func (l *Local) WritePart(_ context.Context, key string, n int, r io.Reader) (int64, error) {
	if err := ValidKey(key); err != nil {
		return 0, err
	}
	return l.writeAtomic(l.part(key, n), r)
}

func (l *Local) Complete(ctx context.Context, key string, parts int, contentType string) (Info, error) {
	if err := ValidKey(key); err != nil {
		return Info{}, err
	}
	readers := make([]io.Reader, 0, parts)
	files := make([]*os.File, 0, parts)
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	for i := 0; i < parts; i++ {
		f, err := os.Open(l.part(key, i))
		if err != nil {
			return Info{}, fmt.Errorf("blob: open part %d: %w", i, err)
		}
		files = append(files, f)
		readers = append(readers, f)
	}
	info, err := l.Put(ctx, key, io.MultiReader(readers...), contentType)
	if err != nil {
		return Info{}, err
	}
	_ = os.RemoveAll(filepath.Join(l.dir, "uploads", filepath.FromSlash(key)))
	return info, nil
}

func (l *Local) Abort(_ context.Context, key string, _ int) error {
	if err := ValidKey(key); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(l.dir, "uploads", filepath.FromSlash(key)))
}

type sectionCloser struct {
	io.Reader
	f *os.File
}

func (s sectionCloser) Close() error { return s.f.Close() }

func (l *Local) Open(_ context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	if err := ValidKey(key); err != nil {
		return nil, err
	}
	f, err := os.Open(l.object(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, err
	}
	var r io.Reader = f
	if length >= 0 {
		r = io.LimitReader(f, length)
	}
	return sectionCloser{Reader: r, f: f}, nil
}

func (l *Local) Stat(_ context.Context, key string) (Info, error) {
	if err := ValidKey(key); err != nil {
		return Info{}, err
	}
	st, err := os.Stat(l.object(key))
	if errors.Is(err, fs.ErrNotExist) {
		return Info{}, ErrNotFound
	}
	if err != nil {
		return Info{}, err
	}
	ct, _ := os.ReadFile(l.object(key) + ".type")
	return Info{Size: st.Size(), ContentType: string(ct)}, nil
}

func (l *Local) Delete(_ context.Context, key string) error {
	if err := ValidKey(key); err != nil {
		return err
	}
	for _, p := range []string{l.object(key), l.object(key) + ".type"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// DeletePrefix removes every object and unfinished upload under prefix ("<segment>/...").
func (l *Local) DeletePrefix(_ context.Context, prefix string) error {
	if err := validPrefix(prefix); err != nil {
		return err
	}
	for _, d := range []string{"objects", "uploads"} {
		if err := os.RemoveAll(filepath.Join(l.dir, d, filepath.FromSlash(strings.TrimSuffix(prefix, "/")))); err != nil {
			return err
		}
	}
	return nil
}
