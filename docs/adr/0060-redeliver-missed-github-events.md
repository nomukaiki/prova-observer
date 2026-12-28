# 0060. Have GitHub send missed events again

Status: Proposed (2026-12-28)

## Context
GitHub sends an App event once. When the webhook does not accept it, GitHub lists the
delivery as failed and does nothing more. Every upgrade of a single-server deployment stops
the api, and then the proxy, for some seconds, and events in that gap were lost. The worker's
regular sync (ADR 0015) repairs the state of pull requests that have proofs, but nothing redid
the proof check of a new push or a missed installation.

Having the proxy hold requests until the api is back does not help: the proxy itself is
replaced in the same upgrade, and GitHub gives up after 10 seconds.

## Decision
- One minute after it starts, then every 10 minutes, the worker lists the App's deliveries
  and asks GitHub to send again the events that were never accepted: at most three more times
  each, oldest first. The first look goes back three days, so it also covers a longer outage.
- Only events Prova acts on are sent again: `pull_request`, `installation` and
  `installation_repositories`. An `installation` event is left out when a later one of the
  same installation got through, because replaying an old `suspend` would disconnect it.
- A `pull_request` event more than two minutes older than its arrival says only which pull
  request changed. Prova then reads the current state and head commit from GitHub, so an old
  event never reopens a merged pull request in Prova. This also holds for events someone
  redelivers by hand.

## Consequences
- Events missed in an upgrade arrive within about two minutes of the worker starting.
- It needs no new permission or setting: the App lists its own deliveries with its key.
- Behind a firewall that blocks GitHub (ADR 0048), each event is tried three more times and
  then left.
- The attempts are counted from GitHub's list, not stored. A restart counts them again over
  three days.
