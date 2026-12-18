#!/usr/bin/env bash
# Finish a Renovate PR whose gomodTidy left sibling go.mod/go.sum (and vendor/)
# out of sync under go.work (validate / go-mod fails until make vendor is committed).
#
# Usage:
#   ./hack/fix-renovate.sh [--manual] <pr-url-or-number>
#
# Examples:
#   ./hack/fix-renovate.sh 1429
#   ./hack/fix-renovate.sh https://github.com/podman-container-tools/container-libs/pull/1429
#   ./hack/fix-renovate.sh --manual 1443   # fetch + switch to branch; finish by hand
#
# Requires a clean worktree and an "upstream" remote. Fetches the PR head.
# By default checks it out detached, runs make vendor, amends **/go.mod,
# **/go.sum, go.work.sum, and vendor/ onto the Renovate commit, then
# force-with-lease pushes to upstream. With --manual, switches to a local
# branch tracking upstream and stops (no vendor / amend / push).
set -euo pipefail

manual=0
if [[ ${1-} == --manual ]]; then
	manual=1
	shift
fi

n=${1:?usage: $0 [--manual] <pr-url-or-number>}
n=${n##*/}

git fetch upstream "pull/$n/head"
sha=$(git rev-parse FETCH_HEAD)
branch=$(git ls-remote --heads upstream | awk -v s="$sha" '$1==s{print substr($2,12); exit}')
if [[ -z $branch ]]; then
	echo "no remote branch found for $sha; aborting"
	exit 1
fi

if [[ $manual -eq 1 ]]; then
	git fetch upstream "refs/heads/$branch:refs/remotes/upstream/$branch"
	git switch -C "$branch" --track "upstream/$branch"
else
	git switch --detach "$sha"
fi

if [[ -n $(git status --porcelain --untracked-files=no) ]]; then
	echo "dirty tree; aborting"
	exit 1
fi

if [[ $manual -eq 1 ]]; then
	echo "on $branch ($sha); stopped before vendor — finish manually"
	exit 0
fi

make vendor

git add -- $(git diff --name-only -- ':(glob)**/go.mod' ':(glob)**/go.sum' go.work.sum) vendor
if git diff --cached --quiet; then
	echo "already tidy"
	exit 0
fi

git commit -s --amend --no-edit
git push --force-with-lease="$branch:$sha" upstream "HEAD:$branch"
