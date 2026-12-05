# 0004. tus uploads stored as parts

Status: Accepted (2026-12-05)

## Context
Agents upload videos and large logs over unreliable connections. The proposal named tusd as
a library; tusd's storage backends assume S3-style multipart or local files and bring a
large dependency tree.

## Decision
Implement the tus 1.0 core protocol (HEAD, PATCH, OPTIONS) in `pkg/api`, with uploads
created by the `CreateUpload` RPC (so they are authorised and tied to evidence) and a
single-purpose upload token. Each PATCH is written as one part through `blob.Store`
(`WritePart`, `Complete`, `Abort`), whole or not at all. GCS joins parts with compose in
rounds of 32; local disk concatenates.

## Consequences
Any tus client works for the data transfer, but creation goes through the API instead of
the tus creation extension. The storage interface stays small enough for new adapters.
