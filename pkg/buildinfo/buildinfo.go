// Package buildinfo holds the version a binary was built as. Builds set it with
//
//	go build -ldflags "-X github.com/nomukaiki/prova-observer/pkg/buildinfo.Version=<version>"
//
// (deploy/docker/Dockerfile passes its VERSION build argument; `make build` passes
// `git describe`). Distributions that import the engine set the same variable.
package buildinfo

// Version is a release tag, a commit or both, e.g. v0.3.0, 8be4b86 or
// 8be4b8665253-672b4cc0a1b2. "dev" when the build did not set it.
var Version = "dev"
