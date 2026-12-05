# 0001. Go backend with Connect, Postgres and a React UI

Status: Accepted (2026-12-05)

## Context
Prova follows the structure of the Sancho engine (Go services, protobuf API, React UI) so
both projects share tooling, deployment patterns and people. The MCP server should use the
official MCP Go SDK.

## Decision
- Go module with `cmd/<binary>` and importable `pkg/` packages.
- API defined in protobuf (`proto/`), served with connect-go (gRPC, gRPC-Web and JSON);
  TypeScript clients generated with protoc-gen-es.
- Postgres via pgx with numbered, append-only SQL migrations.
- MCP server with the official MCP Go SDK, stateless streamable HTTP.
- Web UI in React + TypeScript (Vite), embedded in the api binary.

## Consequences
One language for every service; the UI, CLI and MCP server use the same generated API.
