#!/usr/bin/env bash
# Checks that every commit in a range carries a DCO sign-off from its author.
# Usage: scripts/check-dco.sh <base-sha> <head-sha>
set -euo pipefail

base="${1:?usage: check-dco.sh <base-sha> <head-sha>}"
head="${2:?usage: check-dco.sh <base-sha> <head-sha>}"

failed=0
while IFS=$'\t' read -r sha email; do
  # Bot accounts (such as Dependabot) cannot sign the DCO.
  if [[ "$email" == *"[bot]@users.noreply.github.com" ]]; then
    continue
  fi
  if ! git log -1 --format=%B "$sha" | grep -qiF "Signed-off-by:" ||
     ! git log -1 --format=%B "$sha" | grep -iF "Signed-off-by:" | grep -qiF "<$email>"; then
    echo "::error::Commit ${sha:0:12} ($(git log -1 --format=%s "$sha")) has no Signed-off-by line for its author <$email>."
    failed=1
  fi
done < <(git log --no-merges --format='%H%x09%ae' "$base..$head")

if (( failed )); then
  cat <<'MSG'

Every commit must be signed off to certify the Developer Certificate of
Origin (https://developercertificate.org/). To fix this, sign off your
commits and force-push the branch:

    git rebase --signoff <base-branch>
    git push --force-with-lease

See CONTRIBUTING.md for details.
MSG
  exit 1
fi
echo "All commits are signed off."
