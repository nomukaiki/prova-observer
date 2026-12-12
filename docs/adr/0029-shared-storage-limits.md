# 0029. Storage limits shared beyond one team

Status: Proposed (2026-12-12)

## Context
ADR 0019 lets a distribution show a team's storage limit (`api.Options.StorageQuota`) and
compares it with the team's own storage. A hosted service may give the limit to a person's
account instead, shared by every team that account pays for, and made of several parts (a
free amount plus credits). The Usage page then showed the wrong "used" figure and could not
say what the limit covers.

## Decision
- `api.StorageQuota` gains `UsedBytes` (what counts against the limit when it is shared
  beyond this team; 0 means the team's own storage, as before) and `Detail` (one line on how
  the limit is made up and what it covers).
- `StorageQuota` in `usage.proto` gains `used_bytes` and `detail`; `team_bytes` stays the
  team's own total.
- The Usage page measures the meter against `used_bytes` when set, drops "whole team" then,
  and shows `detail` under it.
- The engine still sets no limit and enforces none.

## Consequences
- Additive and wire-compatible: distributions that set neither field see no change.
