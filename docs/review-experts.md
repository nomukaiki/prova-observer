# Review experts

A review expert is a package of review knowledge that installs into a Prova application as a
review lane (ADR 0044): what to check (criteria), how to judge it (instructions), and how the
lane is usually set up. Anyone can write one, share it in a public GitHub repository, and
improve someone else's by forking it.

## Layout

```
my-expert/
  expert.yaml        what it checks
  SKILL.md           how to review (an Agent Skills file)
  references/*.md    optional: appended to the instructions, in name order
```

## expert.yaml

```yaml
apiVersion: prova.observer/expert/v1
name: brand-voice              # lower-case letters, digits and '-'
title: Brand voice             # the lane's name when installed
version: 1.0.0                 # semantic version; bump it on every change
description: Checks that copy sounds like us.
authors: [Acme design team]
license: Apache-2.0
homepage: https://github.com/acme/experts/tree/main/brand-voice
evidence: [screenshot, video]  # what it needs to look at: screenshot, video, http, log
criteria:                      # 1 to 50
  - id: tone                   # stable: review items point at it
    title: Friendly, never cute
    description: How to tell it passes.
    severity: major            # blocker, major or minor: what an item about it usually is
    category: copy             # flow, visual, copy, accessibility or other
lane:
  required: true               # every required lane must approve
  sign_off: any                # any (an agent or a person) or person (a person confirms)
instructions: SKILL.md         # default
```

Unknown fields are refused, so a typo does not go unnoticed.

## SKILL.md

Write it for the reviewer agent: what to look at, how to judge each criterion from the
evidence, when to approve and when to send the proof back, and what a good review item says.
Front matter (`name`, `description`) is allowed and dropped when installed, so the same file
works as a skill in Claude Code, Codex and other agents. Instructions and references together
are at most 200,000 characters.

## Check, share, install

- `prova expert check ./my-expert` checks the package and prints its digest.
- Push it to a public GitHub repository; tag releases (`v1.0.0`).
- In Prova: Applications > app > Review lanes > Install expert, with its location:
  `github.com/owner/repo/my-expert@v1.0.0` (or the `/tree/<ref>/<dir>` address GitHub shows).
  Prova previews it, then installs it as a lane and records the location, version, commit and
  digest. The team can edit the lane afterwards; it then shows "changed here".
- Upgrade by installing a newer version onto the lane (Upgrade): criteria and instructions are
  replaced; the lane's name, reviewers and settings stay.

## Run a reviewer anywhere

Give an MCP client the reviewer role (Settings > MCP clients), create an agent token for it,
and run:

```sh
PROVA_URL=https://your-team.prova.observer PROVA_TOKEN=... prova review --lane "Brand voice" --watch
```

It reviews every finished proof waiting in that lane with Claude Code (`claude -p` with Prova's
MCP server; the token stays in the environment). `--agent 'codex exec -'` or any command runs
another agent with the prompt on stdin; `--print-prompt` prints the prompt.

Starter packages live in [`experts/`](../experts): accessibility, UX copy and privacy.
