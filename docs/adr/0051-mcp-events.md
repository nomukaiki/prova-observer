# 0051. Events for MCP clients

Status: Accepted (2026-12-22)

## Context
An agent that publishes a proof has to call `wait_for_review` again and again to learn the
verdict, and stops when its turn ends. MCP now has an events extension
(`io.modelcontextprotocol/events`, SEP-3415, stage Beta): a client subscribes to a server's
events and wakes its agent when one happens. ChatGPT supports its webhook mode; Claude Code has
support behind a flag and does not document which mode it uses. The Go SDK we pin (v1.9.0) has
no support for the extension.

This is about waking agents. Alerts on a person's phone are a different feature.

## Decision
- **Three events**: `proof.reviewed`, `comment.created`, `proof.ready_for_review`. The first two
  default to the agent's own proofs. An agent never gets events about its own actions.
- **Ids, not text.** Events carry ids and states, never titles, notes, comment text or names.
  Text written by others would reach an agent as an unasked-for prompt, and would leave Prova
  without the access check of a read.
- **Off by default, per team.** Team admins turn it on in Settings > MCP clients. While off,
  nothing is recorded and the MCP server does not mention events (`-32601`).
- **All three delivery modes** (stream, poll, webhook), as clients differ.
- **Event log in Postgres.** Triggers record events, so every path that changes a proof counts.
  Events are numbered per team from a row whose lock orders the commits: a cursor can never
  skip an event that commits later. Kept for 7 days; a cursor older than that is answered with
  `truncated`.
- **Access is checked when an event is sent**, not only when subscribing: events on, agent not
  revoked, same credential, its person still in the team, the application still visible, the
  proof not in the trash. A stream checks the client's token again on every round.
- **Answered in front of the SDK.** `mcpserver` handles `events/*` itself after the bearer
  check, because the SDK's custom methods cannot stream. A middleware adds the capability,
  also as a top-level `events` for ChatGPT. When the SDK gains support this can move there.
- **Webhooks**: signed as Standard Webhooks with the subscriber's secret, stored sealed under a
  key derived from `PROVA_SIGNING_KEY`. Public https addresses only, checked on connect; no
  redirects; the address must echo a challenge before it gets events; checks per host are
  limited. Failures report a category, never what the address answered.
- **Always an expiry**: 5 minutes to 24 hours, also when a client asks for none.
- **The dispatcher runs in the api process** (`api.Options.Events`), which has the signing key.
  Several replicas share the work through leases. A distribution that passes no dispatcher
  offers no events: the setting is hidden and cannot be turned on.

Where the extension leaves room or clients differ:
- Unsubscribing from something that does not exist succeeds, as ChatGPT expects.
- `webhook-id` equals `eventId`, as ChatGPT expects; it differs per subscription, as the
  extension asks.
- Callback failures use the extension's code (`-32027`), not the `-32015` in ChatGPT's docs.
- A stream whose token expired or was revoked ends without `terminated`: the two cannot be told
  apart there, and the client's next request gets the 401 that says so.

## Consequences
Agents answer reviews without polling, on clients that support the extension. Prova now makes
requests to addresses that agents choose, which is why the address rules are strict; the same
stricter address check now also guards teams' Sancho endpoints (ADR 0042). Every change that
counts as an event takes a short lock on one row per team while events are on. Calls to
`events/*` are not reported to Sancho. The extension is in beta, so its wire format may change
under us.
