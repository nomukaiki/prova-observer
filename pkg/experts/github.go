package experts

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"testing/fstest"
	"time"
)

// Location is where a package lives on GitHub: github.com/owner/repo[/dir][@ref].
type Location struct {
	Owner, Repo, Dir, Ref string
}

func (l Location) String() string {
	s := "github.com/" + l.Owner + "/" + l.Repo
	if l.Dir != "" {
		s += "/" + l.Dir
	}
	if l.Ref != "" {
		s += "@" + l.Ref
	}
	return s
}

var (
	ownerRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	repoRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	refRe   = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
	dirRe   = regexp.MustCompile(`^[A-Za-z0-9._ -]+$`)
)

// ParseLocation reads github.com/owner/repo[/dir][@ref], with or without https:// and with
// GitHub's /tree/<ref>/<dir> form.
func ParseLocation(s string) (Location, error) {
	var l Location
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s = strings.TrimSuffix(s, "/")
	if !strings.HasPrefix(s, "github.com/") {
		return l, errors.New("use a GitHub location: github.com/owner/repo[/dir][@ref]")
	}
	s = strings.TrimPrefix(s, "github.com/")
	if i := strings.LastIndex(s, "@"); i >= 0 {
		l.Ref, s = s[i+1:], s[:i]
	}
	parts := strings.Split(s, "/")
	if len(parts) < 2 {
		return l, errors.New("use github.com/owner/repo[/dir][@ref]")
	}
	l.Owner, l.Repo = parts[0], strings.TrimSuffix(parts[1], ".git")
	rest := parts[2:]
	if len(rest) >= 2 && rest[0] == "tree" && l.Ref == "" {
		l.Ref, rest = rest[1], rest[2:]
	}
	for _, d := range rest {
		if d == "" || d == "." || d == ".." || !dirRe.MatchString(d) {
			return l, fmt.Errorf("directory %q is not allowed", strings.Join(rest, "/"))
		}
	}
	l.Dir = strings.Join(rest, "/")
	switch {
	case !ownerRe.MatchString(l.Owner):
		return l, errors.New("owner is not a GitHub account name")
	case !repoRe.MatchString(l.Repo):
		return l, errors.New("repository name is not valid")
	case l.Ref != "" && (!refRe.MatchString(l.Ref) || strings.Contains(l.Ref, "..")):
		return l, errors.New("ref is not a valid branch, tag or commit")
	}
	return l, nil
}

// MaxArchive is the most a package's repository tarball may weigh.
const MaxArchive = 5 << 20

// Fetched is a package read from GitHub, with the commit it came from when GitHub said.
type Fetched struct {
	Package
	Location Location
	Commit   string
}

// FetchGitHub downloads the repository's tarball from codeload.github.com (the only host it
// talks to) and loads the package in l.Dir. client may be nil.
func FetchGitHub(ctx context.Context, client *http.Client, l Location) (Fetched, error) {
	out := Fetched{Location: l}
	ref := l.Ref
	if ref == "" {
		ref = "HEAD"
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	c := *client
	c.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.Host != "codeload.github.com" {
			return errors.New("redirect away from codeload.github.com")
		}
		return nil
	}
	u := "https://codeload.github.com/" + l.Owner + "/" + l.Repo + "/tar.gz/" + ref
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return out, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return out, fmt.Errorf("fetch %s: %w", l, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return out, fmt.Errorf("%s not found: the repository must be public and the ref must exist", l)
	}
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("fetch %s: GitHub answered %s", l, resp.Status)
	}
	fsys, commit, err := untar(io.LimitReader(resp.Body, MaxArchive+1), l.Dir)
	if err != nil {
		return out, err
	}
	out.Commit = commit
	out.Package, err = Load(fsys)
	return out, err
}

// untar reads a GitHub tarball (one top directory) and keeps the files under dir.
func untar(r io.Reader, dir string) (fstest.MapFS, string, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, "", errors.New("GitHub did not send a tarball")
	}
	tr := tar.NewReader(gz)
	fsys := fstest.MapFS{}
	commit, files := "", 0
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			if strings.Contains(err.Error(), "unexpected EOF") {
				return nil, "", fmt.Errorf("the repository is larger than %d MiB", MaxArchive>>20)
			}
			return nil, "", fmt.Errorf("read tarball: %w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			commit = h.PAXRecords["comment"]
			continue
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Clean(h.Name)
		i := strings.Index(name, "/")
		if i < 0 {
			continue
		}
		rel := name[i+1:]
		if !strings.HasPrefix(rel, prefix) {
			continue
		}
		rel = strings.TrimPrefix(rel, prefix)
		if strings.HasPrefix(rel, ".git/") || rel == "" {
			continue
		}
		if h.Size > MaxFileSize {
			return nil, "", fmt.Errorf("%s is larger than %d KiB", rel, MaxFileSize>>10)
		}
		if files++; files > MaxFiles {
			return nil, "", fmt.Errorf("the package has more than %d files", MaxFiles)
		}
		body, err := io.ReadAll(io.LimitReader(tr, MaxFileSize))
		if err != nil {
			return nil, "", fmt.Errorf("the repository is larger than %d MiB", MaxArchive>>20)
		}
		fsys[rel] = &fstest.MapFile{Data: body, Mode: 0o644}
	}
	if len(fsys) == 0 {
		where := "the repository root"
		if dir != "" {
			where = dir
		}
		return nil, "", fmt.Errorf("no files in %s", where)
	}
	return fsys, commit, nil
}
