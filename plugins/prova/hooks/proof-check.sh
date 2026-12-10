#!/bin/sh
# Prova proof check: a Claude Code PreToolUse hook for pull request creation.
#
# Runs before `gh pr create`, `gh pr ready` and GitHub MCP create_pull_request calls. When
# the branch changes UI paths and no Prova proof is found for the HEAD commit, it reminds
# the agent to publish one (default) or stops the call (proof_check: block).
#
# A proof counts as found when the pull request body links one (/proofs/<id>), or when
# PROVA_TOKEN is set and the Prova API lists a proof of this repository at HEAD. The token
# is read from the environment only; it is never printed, logged or written to a file.
#
# Configuration, first match wins:
#   .prova.yml in the repository: proof_check (remind | block | off), ui_paths,
#     extra_ui_paths (the GitHub App's pull request check reads the same file)
#   plugin option proof_check (CLAUDE_PLUGIN_OPTION_PROOF_CHECK)
#   PROVA_URL, or the plugin option mcp_url without /mcp; default https://app.prova.observer
#
# Needs only sh, git, sed, awk, grep and (for the API lookup) curl. It never fails the
# tool call because of its own errors: anything unexpected ends with exit 0.

input=$(cat)

json_field() {
	printf '%s' "$input" | sed -n "s/.*\"$1\"[ ]*:[ ]*\"\\([^\"]*\\)\".*/\\1/p" | head -n 1
}

case $(json_field tool_name) in
Bash)
	case $input in
	*'gh pr create'* | *'gh pr ready'*) ;;
	*) exit 0 ;;
	esac
	;;
*create_pull_request*) ;;
*) exit 0 ;;
esac

# The repository: a `cd DIR &&` at the start of the command, then the session's cwd, then
# the project directory. Cloud sessions often run from outside the repository.
repo_dir=
for d in "$(printf '%s' "$input" | sed -n 's/.*"command"[ ]*:[ ]*"cd \([^"&;|]*\)[ ]*&&.*/\1/p' | sed 's/[ ]*$//')" \
	"$(json_field cwd)" "${CLAUDE_PROJECT_DIR:-}"; do
	[ -n "$d" ] || continue
	if top=$(git -C "$d" rev-parse --show-toplevel 2>/dev/null); then
		repo_dir=$top
		break
	fi
done
[ -n "$repo_dir" ] || exit 0
cd "$repo_dir" || exit 0

tmp=$(mktemp -d 2>/dev/null) || exit 0
trap 'rm -rf "$tmp"' EXIT

# --- configuration ---------------------------------------------------------------------
mode=
if [ -f .prova.yml ]; then
	awk -v q="'" '
		{ line = $0; sub(/^#.*/, "", line); sub(/[ \t]#.*$/, "", line) }
		line ~ /^[ \t]*$/ { next }
		line ~ /^[ \t]*-/ {
			if (list == "") next
			v = line; sub(/^[ \t]*-[ \t]*/, "", v); sub(/[ \t]+$/, "", v)
			if (v ~ "^[\"" q "]") { v = substr(v, 2, length(v) - 2) }
			if (v != "") print list "\t" v
			next
		}
		{
			k = line; sub(/:.*/, "", k); gsub(/[ \t]/, "", k)
			v = line; sub(/^[^:]*:[ \t]*/, "", v); sub(/[ \t]+$/, "", v)
			if (v ~ "^[\"" q "]") { v = substr(v, 2, length(v) - 2) }
			list = ""
			if (k == "ui_paths" || k == "extra_ui_paths") list = k
			else if (k == "proof_check") print "mode\t" v
		}
	' .prova.yml >"$tmp/config" 2>/dev/null
	mode=$(sed -n 's/^mode	//p' "$tmp/config" | tail -n 1)
	sed -n 's/^ui_paths	//p' "$tmp/config" >"$tmp/patterns"
	sed -n 's/^extra_ui_paths	//p' "$tmp/config" >"$tmp/extra"
fi
[ -n "$mode" ] || mode=${CLAUDE_PLUGIN_OPTION_PROOF_CHECK:-remind}
case $mode in
remind | block) ;;
*) exit 0 ;;
esac

default_ui_paths() {
	cat <<'PATHS'
**/*.tsx
**/*.jsx
**/*.vue
**/*.svelte
**/*.astro
**/*.component.ts
**/*.component.html
**/pages/**
**/app/**/page.*
**/app/**/layout.*
**/routes/**
**/components/**
**/screens/**
**/views/**
**/*.css
**/*.scss
**/*.sass
**/*.less
**/*.html
**/*.erb
**/*.haml
**/*.slim
**/templates/**
**/*.blade.php
**/*.heex
**/*.hbs
**/*.ejs
**/*.pug
**/*View.swift
**/*Screen.kt
**/lib/**/*.dart
**/public/**
**/static/**
**/locales/**
**/i18n/**
!**/*.test.*
!**/*.spec.*
!**/__tests__/**
!**/__snapshots__/**
!**/*.stories.*
!**/gen/**
!**/generated/**
!**/node_modules/**
!**/dist/**
PATHS
}

if [ ! -s "$tmp/patterns" ]; then
	default_ui_paths >"$tmp/patterns"
	[ -f "$tmp/extra" ] && cat "$tmp/extra" >>"$tmp/patterns"
fi

# Globs to anchored extended regular expressions, as pkg/proofcheck.GlobRegexp does.
to_ere() {
	sed -e 's#^/##' -e 's#[].[^$()+{}|\\]#\\&#g' -e 's#\*\*/#@PROVA_DS@#g' -e 's#\*\*#@PROVA_D@#g' \
		-e 's#\*#[^/]*#g' -e 's#?#[^/]#g' -e 's#@PROVA_DS@#(.*/)?#g' -e 's#@PROVA_D@#.*#g' \
		-e 's#^#^#' -e 's#$#$#'
}
grep -v '^!' "$tmp/patterns" | to_ere >"$tmp/include"
sed -n 's/^!//p' "$tmp/patterns" | to_ere >"$tmp/exclude"

# --- what changed ----------------------------------------------------------------------
base=
for ref in "$(git symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null)" origin/main origin/master main master; do
	[ -n "$ref" ] || continue
	if base=$(git merge-base HEAD "$ref" 2>/dev/null); then
		break
	fi
	base=
done
[ -n "$base" ] || exit 0
# Committed changes on the branch plus uncommitted ones.
git diff --name-only "$base" -- 2>/dev/null | sort -u >"$tmp/files"
[ -s "$tmp/include" ] || exit 0
grep -E -f "$tmp/include" "$tmp/files" >"$tmp/ui" 2>/dev/null
if [ -s "$tmp/exclude" ] && [ -s "$tmp/ui" ]; then
	grep -v -E -f "$tmp/exclude" "$tmp/ui" >"$tmp/ui2" 2>/dev/null
	mv "$tmp/ui2" "$tmp/ui"
fi
[ -s "$tmp/ui" ] || exit 0

# --- is there a proof? -----------------------------------------------------------------
case $input in
*/proofs/[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]-*) exit 0 ;;
esac
head=$(git rev-parse HEAD 2>/dev/null) || exit 0
short=$(printf '%s' "$head" | cut -c1-7)
repo=$(git remote get-url origin 2>/dev/null | sed -e 's#^.*github\.com[:/]##' -e 's#\.git$##' -e 's#/$##')
if [ -n "${PROVA_TOKEN:-}" ] && [ -n "$repo" ] && command -v curl >/dev/null 2>&1; then
	url=${PROVA_URL:-}
	if [ -z "$url" ] && [ -n "${CLAUDE_PLUGIN_OPTION_MCP_URL:-}" ]; then
		url=${CLAUDE_PLUGIN_OPTION_MCP_URL%/}
		url=${url%/mcp}
	fi
	url=${url:-https://app.prova.observer}
	url=${url%/}
	# The token goes to curl on stdin (a config line), so it never shows in a process list.
	if printf 'header = "Authorization: Bearer %s"\n' "$PROVA_TOKEN" |
		curl -fsS --max-time 8 -K - -H 'Content-Type: application/json' \
			-d "{\"repository\":\"$repo\",\"pageSize\":200}" \
			"$url/api/prova.v1.ProofService/ListProofs" 2>/dev/null |
		grep -q "\"commitSha\":\"$short"; then
		exit 0
	fi
fi

# --- remind or block -------------------------------------------------------------------
count=$(wc -l <"$tmp/ui" | tr -d ' ')
list=$(head -n 5 "$tmp/ui" | tr -d '"\\' | tr '\n' ',' | sed -e 's/,$//' -e 's/,/, /g')
[ "$count" -gt 5 ] && list="$list and $((count - 5)) more"
what="This branch changes UI paths ($list) and no Prova proof was found for commit $short."
how="Use the prova skill: create_proof, run the scenario against the running app, add_evidence (screenshots), set_proof_status, then put the Proof section it returns (pull_request_section) in the pull request description."

if [ "$mode" = block ]; then
	printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Prova: %s Publish a proof first. %s Then run this again with the proof link in the body."}}\n' "$what" "$how"
else
	printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"Prova: %s Any change that affects UI or user-visible behaviour is not ready until a proof is published and linked. %s"}}\n' "$what" "$how"
fi
exit 0
