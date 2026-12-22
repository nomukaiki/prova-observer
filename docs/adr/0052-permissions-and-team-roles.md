# 0052. Permissions and more team roles

Status: Accepted (2026-12-22)
Extends ADR 0012, 0018, 0024, 0037 and 0043. Part 2 of ADR 0050.

## Context
A person was `owner` or `member`, and both held every scope: a member could do everything a
handler did not explicitly keep for owners. Nobody could be let in only to read, or only to
review. Which role may do what was spread over the handlers, so it was hard to see or test as a
whole.

## Decision
- **Named permissions**, in `pkg/auth/permissions.go`. A team role is a fixed set of them;
  there are no custom roles.

  | Permission | viewer | reviewer | member | owner |
  |---|---|---|---|---|
  | `read` proofs, applications and settings | yes | yes | yes | yes |
  | `comment` | yes | yes | yes | yes |
  | `clients`: their own MCP clients and API tokens | yes | yes | yes | yes |
  | `review`: verdicts, closing, hand-offs | | yes | yes | yes |
  | `publish`: proofs and evidence | | | yes | yes |
  | `apps`: applications, lanes, their workflow and Slack messages | | | yes | yes |
  | `all_clients`: everyone's MCP clients and API tokens | | | | yes |
  | `ci`: CI trust policies | | | | yes |
  | `team`: people, team settings, integrations | | | | yes |

- **Every RPC method has one**, in `permissionOf` (`pkg/api/interceptor.go`), checked before the
  handler runs and besides the scopes. A method without one is closed to people. A test calls
  every method as every role, against its own copy of the table.
- **Handlers keep the checks that need the object**: whose client, comment or token it is, and
  the role on the application. On a restricted application both roles must allow the action,
  and neither raises the other: a team `reviewer` who is a `viewer` of the app does not review
  its proofs, and a team `viewer` who is its `editor` changes nothing.
- **Agents and API tokens never exceed their person.** This was planned for part 3, but without
  it a viewer could publish through an MCP client, and lowering someone's role would leave
  their clients as they were. The person's role is read on every request. The token exchange
  returns only the client roles that have an effect, so `tools/list` follows within two
  minutes. A client keeps its own roles, which apply again when its person's role is raised.
  CI workloads, and credentials the operator made, have no person and are unchanged.
- **Viewers and threads.** Open blocker threads hold an approval back, so viewers resolve and
  delete only what they wrote. Reviewers and members do both for any thread, as before.
- **Where roles come from.** Admins pick any role when they invite someone or in Settings >
  People, and `PROVA_OIDC_ROLE_MAP` accepts them as `team_role`. People who join through an
  allowed domain or a join link are still members.
- `GetMe.permissions` tells the web UI what to hide. The API enforces it.

## Consequences
These change existing teams, with or without an identity provider managing roles:

- Members can no longer create or delete CI trust policies; team admins do. They still see them.
- Members can no longer make a new token for, or revoke, other people's MCP clients, nor revoke
  other people's API tokens. They still see them.
- An API token whose creator is no longer in the team is refused. Removing someone already
  revoked their tokens, so this only matters for rows changed by hand.
- A new MCP client starts as a builder (ADR 0043), so a reviewer who connects one with OAuth
  gives it the reviewer role in Settings before it can review.

Migration 0027 widens two `CHECK` constraints. Going back to an older version while someone is
a viewer or reviewer is not safe: it treats every role but `owner` as a member.
