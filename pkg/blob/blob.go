// Package blob stores evidence bytes behind one interface, with a local-disk and a Google
// Cloud Storage (or GCS-compatible) implementation.
//
// Large files arrive in parts (one tus PATCH request each). A part is written whole or
// not at all, so an interrupted request leaves the upload at its previous offset and the
// client resumes from there. Complete joins the parts into the final object.
package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrNotFound is returned for keys that do not exist.
var ErrNotFound = errors.New("blob: not found")

// Info describes a stored object.
type Info struct {
	Size        int64
	SHA256      string // hex
	ContentType string
}

// Store is implemented by storage adapters. Keys are slash-separated paths made of
// [a-zA-Z0-9._-] segments, chosen by Prova (never by users).
type Store interface {
	// Put writes a whole object (inline evidence).
	Put(ctx context.Context, key string, r io.Reader, contentType string) (Info, error)
	// WritePart stores part n (0-based) of an upload to key and returns its size.
	WritePart(ctx context.Context, key string, n int, r io.Reader) (int64, error)
	// Complete joins parts 0..parts-1 into the object at key and removes them.
	Complete(ctx context.Context, key string, parts int, contentType string) (Info, error)
	// Abort removes the parts of an unfinished upload.
	Abort(ctx context.Context, key string, parts int) error
	// Open reads length bytes from offset (length < 0: to the end).
	Open(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error)
	// Stat returns the object's size and content type (SHA256 may be empty).
	Stat(ctx context.Context, key string) (Info, error)
	// Delete removes an object; missing objects are not an error.
	Delete(ctx context.Context, key string) error
}

// PrefixDeleter is a Store that can delete every object (and unfinished upload) whose key
// starts with a prefix, such as all of a deleted team's evidence ("<team id>/").
type PrefixDeleter interface {
	DeletePrefix(ctx context.Context, prefix string) error
}

// validPrefix checks a DeletePrefix argument: one or more whole key segments ending in "/".
func validPrefix(prefix string) error {
	if !strings.HasSuffix(prefix, "/") {
		return fmt.Errorf("blob: prefix %q must end with /", prefix)
	}
	return ValidKey(strings.TrimSuffix(prefix, "/"))
}

// ValidKey reports whether key is a safe relative path.
func ValidKey(key string) error {
	if key == "" || len(key) > 512 || strings.HasPrefix(key, "/") {
		return fmt.Errorf("blob: invalid key %q", key)
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("blob: invalid key %q", key)
		}
		for _, c := range seg {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
				return fmt.Errorf("blob: invalid key %q", key)
			}
		}
	}
	return nil
}

// hashingReader computes size and sha256 of what passes through it.
type hashingReader struct {
	r interface{ Read([]byte) (int, error) }
	h interface {
		Write([]byte) (int, error)
		Sum([]byte) []byte
	}
	n int64
}

func newHashingReader(r io.Reader) *hashingReader { return &hashingReader{r: r, h: sha256.New()} }

func (h *hashingReader) Read(p []byte) (int, error) {
	n, err := h.r.Read(p)
	if n > 0 {
		_, _ = h.h.Write(p[:n])
		h.n += int64(n)
	}
	return n, err
}

func (h *hashingReader) sum() string { return hex.EncodeToString(h.h.Sum(nil)) }
