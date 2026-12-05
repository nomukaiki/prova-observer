# 0005. Data-source flag and "possibly sensitive" proofs

Status: Accepted (2026-12-05)

## Context
Evidence may contain real customer data. v1 has no redaction or retention policies.

## Decision
Every evidence item carries `data_source`: `synthetic`, `production` or unspecified. A
proof is *non-production* only if it has evidence and all of it is synthetic; otherwise it
is *possibly sensitive*. The flag is computed on read and shown in the UI, API, MCP tools
and PR comment, and can be filtered on.

## Consequences
Agents must state the source of each item; leaving it out errs on the side of caution.
Later redaction and retention features can key off the same field.
