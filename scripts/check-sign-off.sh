#!/usr/bin/env bash
# Every commit of a pull request is certified by a person (the DCO, docs/CONTRIBUTING.md).
#
#   scripts/check-sign-off.sh <base> <head> [<login of the pull request's author>]
#
# A person's commit carries Signed-off-by. A commit written by the agents of the platform carries
# none: a program cannot certify where a change comes from, the person who approves its pull
# request does. Such a commit passes on two conditions that hold together: GitHub says the
# platform's App opened the pull request, and the App is the commit's author and committer. The
# address alone proves nothing, since anyone can write it.
set -euo pipefail

app='tranibor-app[bot]'
address='tranibor-bot@graal.systems'

base=$1 head=$2 opened_by=${3:-}
missing=0
while read -r sha; do
  [ -z "$sha" ] && continue
  if git show -s --format=%B "$sha" | grep -qiE '^Signed-off-by: .+ <.+@.+>'; then
    continue
  fi
  if [ "$opened_by" = "$app" ] && [ "$(git show -s --format='%ae %ce' "$sha")" = "$address $address" ]; then
    continue
  fi
  echo "::error::commit without Signed-off-by: $sha $(git show -s --format=%s "$sha")"
  missing=$((missing + 1))
done <<<"$(git rev-list "$base..$head")"

if [ "$missing" -gt 0 ]; then
  echo "$missing unsigned commit(s). Use 'git commit --amend -s' or 'git rebase --signoff $base'." \
    "See DCO and docs/CONTRIBUTING.md."
  exit 1
fi
