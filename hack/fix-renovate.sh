#!/usr/bin/env bash
# Finish a Renovate PR whose gomodTidy left sibling go.mod/go.sum out of sync
# under go.work (validate / go-mod fails until make tidy is committed).
#
# Usage:
#   ./hack/fix-renovate.sh <pr-url-or-number>
#
# Examples:
#   ./hack/fix-renovate.sh 1429
#   ./hack/fix-renovate.sh https://github.com/podman-container-tools/container-libs/pull/1429
#
# Requires a clean worktree and an "upstream" remote. Fetches the PR head,
# checks it out detached (no local branch), runs make tidy, amends only
# **/go.mod and **/go.sum onto the Renovate commit, then force-with-lease
# pushes to upstream.
set -euo pipefail

n=${1:?usage: $0 <pr-url-or-number>}
n=${n##*/}

git fetch upstream "pull/$n/head"
sha=$(git rev-parse FETCH_HEAD)
branch=$(git ls-remote --heads upstream | awk -v s="$sha" '$1==s{print substr($2,12); exit}')
git switch --detach "$sha"

[[ -z $(git status --porcelain) ]] || {
	echo "dirty tree; aborting"
	exit 1
}

make tidy

git add -- $(git diff --name-only -- ':(glob)**/go.mod' ':(glob)**/go.sum')
git diff --cached --quiet && {
	echo "already tidy"
	exit 0
}

git commit -s --amend --no-edit
git push --force-with-lease="refs/heads/$branch:$sha" upstream "HEAD:refs/heads/$branch"
