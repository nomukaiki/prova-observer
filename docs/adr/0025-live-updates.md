# 0025. Live updates: Postgres notifications to server-sent events

Status: Accepted (2026-12-12)

## Context
Pages showed what they loaded and nothing more. Joao merged a pull request on GitHub and its
Prova page still said "open" until he reloaded it. The same happened to proofs an agent
published, reviews, comments and applications changed in another tab or by someone else.
Changes come from several processes: the api (people, agents, CI), the worker (pull request
sync after a webhook or re-sync) and a distribution's own code, and a deployment may run more
than one api process.

## Decision
- **Postgres is the bus.** Triggers (migration 0011) on `proofs`, `proof_steps`,
  `proof_links`, `evidence`, `proof_comments`, `pull_requests`, `repositories`, `apps`,
  `app_members` and `agents` call `pg_notify('prova_live', {"o": team, "t": topic})` after
  each row change. Topics: `proofs`, `comments`, `pulls`, `apps`, `agents`. Postgres sends
  them only on commit and merges identical payloads within a transaction. Updates that only
  touch `updated_at`, `synced_at` or `last_seen_at` send nothing, so the worker's periodic
  re-sync and agents' last-seen stamps do not wake every page. Triggers catch every writer
  without code in each store method; no new service (Redis, Pub/Sub) is needed, and every
  api process sees every change.
- **One listener per process.** `live.Hub` holds one dedicated connection that `LISTEN`s,
  reconnects with backoff, and fans topics out to subscribers of the same team. After a
  reconnection it sends `*` (reload everything), because notifications are not stored. A
  subscriber that falls behind also gets `*` instead of blocking others.
- **Server-sent events to the browser.** `GET /api/events` (session or bearer, `proofs:read`,
  behind the same authentication as the Connect API) streams `hello` on each connection,
  then `change` events with the topics that changed in the caller's team, batched over
  300 ms, with a comment line every 25 s for proxies. A stream ends after 15 minutes, so a
  revoked session stops receiving topics; `EventSource` reconnects by itself. SSE over plain
  HTTP needs no new dependency, works through HTTP/2 and the existing proxies, and only one
  direction is needed.
- **Events carry no ids or content.** Only the topic and only within the caller's team; the
  page reloads through the regular API, which applies application access (ADR 0018). So a
  restricted application's changes reveal nothing beyond "something changed".
- **The web UI reloads quietly.** `useAsync(fn, deps, topics)` reloads when a topic arrives,
  keeps the current data on screen (no loading state, a failed reload keeps the last result),
  and debounces 250 ms. Hidden tabs reload when shown again. Proof lists reload as many
  proofs as are on screen, so "Load more" pages stay. One `EventSource` per tab; it retries
  with backoff when the server answers with an error (for example a 502 during a deploy).
- **Optional.** `api.Options.Live` is nil-able; without a hub `/api/events` answers 204, which
  tells `EventSource` to stop, and pages behave as before.

## Consequences
- Proxies must not buffer or compress `/api/events` and must allow streams longer than
  25 s idle: the Compose Caddyfile skips compression for it and already streams
  (`flush_interval -1`); the api sends `X-Accel-Buffering: no` for nginx.
- Each open tab holds one HTTP connection to the api (multiplexed over HTTP/2).
- A busy team reloads lists more often; batching and debouncing keep it to a few requests
  per second at most.
- Distributions pass a hub in `api.Options.Live` and run it (`go hub.Run(ctx)`).
