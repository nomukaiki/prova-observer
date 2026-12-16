package experts

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

// The packages shipped in experts/ load and pass every check.
func TestShippedExperts(t *testing.T) {
	for _, name := range []string{"accessibility", "ux-copy", "privacy"} {
		pkg, err := Load(os.DirFS("../../experts/" + name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if pkg.Manifest.Name != name || !strings.HasPrefix(pkg.Digest, "sha256:") || strings.HasPrefix(pkg.Instructions, "---") {
			t.Fatalf("%s: %+v", name, pkg.Manifest)
		}
	}
	a, _ := Load(os.DirFS("../../experts/accessibility"))
	if !strings.Contains(a.Instructions, "## Reference: contrast.md") {
		t.Fatal("references not appended")
	}
}

const manifest = `apiVersion: prova.observer/expert/v1
name: brand
title: Brand
version: 0.1.0
description: Brand rules.
criteria:
  - id: logo
    title: Logo has room
`

func TestLoadChecks(t *testing.T) {
	ok := fstest.MapFS{"expert.yaml": {Data: []byte(manifest)}, "SKILL.md": {Data: []byte("---\nname: x\n---\nLook at the logo.\n")}}
	pkg, err := Load(ok)
	if err != nil || pkg.Instructions != "Look at the logo." {
		t.Fatalf("%q %v", pkg.Instructions, err)
	}
	d1 := pkg.Digest
	ok["SKILL.md"] = &fstest.MapFile{Data: []byte("Look again.")}
	if p2, _ := Load(ok); p2.Digest == d1 {
		t.Fatal("digest did not change with the files")
	}
	for name, edit := range map[string]string{
		"unknown field":  manifest + "extra: 1\n",
		"bad version":    strings.Replace(manifest, "0.1.0", "v1", 1),
		"bad apiVersion": strings.Replace(manifest, "expert/v1", "expert/v9", 1),
		"bad severity":   manifest + "    severity: fatal\n",
		"duplicate id":   manifest + "  - id: logo\n    title: Again\n",
		"bad name":       strings.Replace(manifest, "name: brand", "name: Brand!", 1),
	} {
		fs := fstest.MapFS{"expert.yaml": {Data: []byte(edit)}, "SKILL.md": {Data: []byte("x")}}
		if _, err := Load(fs); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	if _, err := Load(fstest.MapFS{"expert.yaml": {Data: []byte(manifest)}}); err == nil {
		t.Error("loaded without SKILL.md")
	}
}

func TestParseLocation(t *testing.T) {
	for in, want := range map[string]Location{
		"github.com/acme/experts":                             {Owner: "acme", Repo: "experts"},
		"https://github.com/acme/experts/a11y@v1.2.0":         {Owner: "acme", Repo: "experts", Dir: "a11y", Ref: "v1.2.0"},
		"https://github.com/acme/experts/tree/main/pkgs/a11y": {Owner: "acme", Repo: "experts", Dir: "pkgs/a11y", Ref: "main"},
		"github.com/acme/experts.git@feature/x":               {Owner: "acme", Repo: "experts", Ref: "feature/x"},
	} {
		got, err := ParseLocation(in)
		if err != nil || got != want {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, in := range []string{"gitlab.com/a/b", "github.com/a", "github.com/a/b/../c", "github.com/a/b@x..y", "http://169.254.169.254/x/y"} {
		if _, err := ParseLocation(in); err == nil {
			t.Errorf("%s: parsed", in)
		}
	}
}

func TestUntar(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": "abc123"}})
	add := func(name, body string) {
		tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: int64(len(body)), Mode: 0o644})
		tw.Write([]byte(body))
	}
	add("experts-abc123/README.md", "root")
	add("experts-abc123/brand/expert.yaml", manifest)
	add("experts-abc123/brand/SKILL.md", "Look.")
	tw.Close()
	gz.Close()
	fsys, commit, err := untar(&buf, "brand")
	if err != nil || commit != "abc123" || len(fsys) != 2 {
		t.Fatalf("%v %q %v", fsys, commit, err)
	}
	if _, err := Load(fsys); err != nil {
		t.Fatal(err)
	}
}
