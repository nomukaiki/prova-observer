#!/bin/sh
# Prova standing rule: a Claude Code SessionStart hook. It adds one sentence to the
# session's context so agents treat proofs as part of "done" without being briefed. It
# reads nothing and sends nothing.
cat <<'JSON'
{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Prova is set up for this work: any change that affects UI or user-visible behaviour is not ready until a Prova proof is published and linked in the PR, with a Proof section (proof links, screenshots, video) in the PR description. Use the prova skill before opening a pull request or reporting one as ready. Before opening a pull request, ask Prova for the PR workflow (get_workflow): under draft modes, open a draft, never mark it ready or merge it yourself, and push feedback rounds to the draft."}}
JSON
