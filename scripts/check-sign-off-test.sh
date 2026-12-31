#!/usr/bin/env bash
# What scripts/check-sign-off.sh lets through and what it refuses, on a repository made for the test.
set -euo pipefail

check=$(cd "$(dirname "$0")" && pwd)/check-sign-off.sh
repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
cd "$repo"
git init -q
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null

app='tranibor-app[bot]' bot='tranibor-bot@graal.systems' person='person@example.org'

# commit <author> <committer> <message>
commit() {
  GIT_AUTHOR_NAME=a GIT_AUTHOR_EMAIL=$1 GIT_COMMITTER_NAME=c GIT_COMMITTER_EMAIL=$2 \
    git commit -q --allow-empty -m "$3"
}
# expect <accepted|refused> <who opened the pull request> <case>
expect() {
  local got=accepted
  "$check" HEAD~1 HEAD "$2" >/dev/null 2>&1 || got=refused
  if [ "$got" != "$1" ]; then
    echo "FAIL: $3: $got, expected $1"
    exit 1
  fi
  echo "ok: $3: $1"
}

commit "$person" "$person" root
commit "$person" "$person" $'signed\n\nSigned-off-by: P <person@example.org>'
expect accepted someone "a signed commit"
commit "$person" "$person" unsigned
expect refused someone "an unsigned commit"
expect refused "$app" "a person's unsigned commit in the App's pull request"
commit "$bot" "$bot" agents
expect accepted "$app" "the agents' commit in the App's pull request"
expect refused someone "the agents' address in somebody else's pull request"
expect refused "" "the agents' address and no known author"
commit "$bot" "$person" mixed
expect refused "$app" "the agents' commit rewritten by a person"
