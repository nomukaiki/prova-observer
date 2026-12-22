# Events for MCP clients

An agent connected to Prova can subscribe to events and be woken when one happens, instead of
asking again and again. Prova implements the MCP
[events extension](https://github.com/modelcontextprotocol/modelcontextprotocol/blob/main/seps/3415-events-extension.md)
(`io.modelcontextprotocol/events`), which is in beta: it, and the clients that support it, may
still change.

Events are off until a team admin turns them on in **Settings > MCP clients > Events**. Only
events from then on are recorded. A client that is already connected sees the change within
two minutes, or when it reconnects.

## Events

| Event | When | By default |
|---|---|---|
| `proof.reviewed` | A proof is approved, sent back with changes requested, or rejected | the client's own proofs |
| `comment.created` | Someone comments on a proof or replies to a comment | the client's own proofs |
| `proof.ready_for_review` | A proof leaves draft | every proof the client may read |

A client never gets events about what it did itself. Filters, all optional: `app` (id or name),
`repository` (`OWNER/REPO`), `pull_request_number` (with `repository`), `proof_id` and
`created_by_me`.

An event carries ids and states: the proof and its address, status, application, pull requests,
the verdict, the comment's id and severity, and whether a person or an agent caused it. It never
carries titles, notes, comment text or names. The agent reads those with `get_proof` and
`list_comments`, which check its access again.

## Use it from a client

Support in clients is new. Prova is tested against the extension's specification, not yet with
these clients:

- **Claude Code**: add Prova with `claude mcp add` (not as a claude.ai connector), start it with
  `CLAUDE_CODE_EXPERIMENTAL_MCP_EVENTS=1 claude`, and ask it to subscribe, for example
  "Subscribe to proof.reviewed for this proof". See
  [Claude Code's requirements](https://code.claude.com/docs/en/mcp).
- **ChatGPT**: receives events through webhooks, so your Prova must be able to reach the
  internet.

## Delivery

Clients choose how events reach them: `events/stream` (an open connection), `events/poll`, or
`events/subscribe` (a webhook). Events are kept for 7 days, so a client that was away continues
from its last cursor.

For webhooks:

- The address must be public and use https. Prova checks this on every connection, follows no
  redirects, and first asks the address to echo a challenge.
- Requests are signed as [Standard Webhooks](https://www.standardwebhooks.com) with the secret
  the client chose. After the client changes it, the old one signs too for 10 minutes.
- A subscription lasts an hour unless the client asks for more or less (5 minutes to 24 hours),
  and must be refreshed.
- A failed delivery is tried again after 5 seconds, 30 seconds, 2 minutes and 8 minutes. After an
  hour of failures delivery stops until the client refreshes the subscription.
- Limits: 50 webhook subscriptions and 50 open streams per MCP client, 500 webhook
  subscriptions per team.

Subscriptions end when events are turned off, the client is revoked or gets a new token, or the
person it belongs to leaves the team.

While that person is paused (`PROVA_OIDC_ROLES_MAX_AGE`, see [auth.md](auth.md)), webhooks wait and
are sent after the next sign-in, if the subscription has not expired by then.

## Self-hosting

There is nothing to configure. The api process delivers webhooks, so it needs outbound https; it
connects directly and does not use `HTTPS_PROXY`. Changing `PROVA_SIGNING_KEY` makes stored
webhook secrets unreadable until clients refresh. A proxy in front of Prova must not buffer
`text/event-stream` responses from `/mcp`. `PROVA_EVENTS_ALLOW_PRIVATE_CALLBACKS=true` allows
`http://` and private webhook addresses and is for local development only.
