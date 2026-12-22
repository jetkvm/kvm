#!/usr/bin/env bash
set -euo pipefail

baseline=9c03c410106cd674f5a2e888b8ba83d9af1d3163

usage="usage: GH_REPO=<owner>/<name> scripts/release_notify.sh [--dry-run] <version>"
dry_run=false
if [[ "${1:-}" == "--dry-run" ]]; then
    dry_run=true
    shift
fi
if [[ $# -ne 1 ]]; then
    echo "$usage" >&2
    exit 2
fi
version="${1#release/}"
repo="${GH_REPO:?set GH_REPO to <owner>/<name>}"
version_pattern='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-dev[0-9]{12})?$'
if ! [[ "$version" =~ $version_pattern ]]; then
    echo "not a release version: $version" >&2
    exit 2
fi
tag="release/$version"
if ! git rev-parse --quiet --verify "refs/tags/$tag^{commit}" >/dev/null; then
    echo "no tag $tag in this checkout" >&2
    exit 2
fi
if ! git rev-parse --quiet --verify "$baseline^{commit}" >/dev/null; then
    echo "no baseline commit $baseline in this checkout" >&2
    exit 2
fi
stable=true
[[ "$version" == *-* ]] && stable=false

if ! release_url=$(gh release view "$tag" --repo "$repo" --json isDraft,url \
        --jq 'if .isDraft then "" else .url end'); then
    echo "could not read the GitHub release of $tag" >&2
    exit 1
fi
if [[ -z "$release_url" ]]; then
    echo "the GitHub release of $tag is a draft; publish it, and the comments follow" >&2
    exit 1
fi

version_before() {
    local core_a="${1%%-*}" core_b="${2%%-*}"
    if [[ "$core_a" != "$core_b" ]]; then
        [[ "$(printf '%s\n%s\n' "$core_a" "$core_b" | sort -V | sed -n 1p)" == "$core_a" ]]
        return
    fi
    [[ "$1" == *-* ]] || return 1
    [[ "$2" != *-* || "$1" < "$2" ]]
}

commit=$(git rev-parse "$tag^{commit}")
earlier=()
while read -r other; do
    [[ "$other" == "$tag" ]] && continue
    [[ "${other#release/}" =~ $version_pattern ]] || continue
    if [[ "$stable" == true && "$other" == *-* ]]; then continue; fi
    if [[ "$(git rev-parse "$other^{commit}")" == "$commit" ]]; then
        version_before "${other#release/}" "$version" && earlier+=("$other")
        continue
    fi
    git merge-base --is-ancestor "$other" "$tag" && earlier+=("$other")
done < <(git tag -l 'release/*')
if [[ ${#earlier[@]} -eq 0 ]]; then
    echo "$tag has no earlier release in its history; nothing to compare it with"
    exit 0
fi

mapfile -t pulls < <(git log --reverse --format=%s "$tag" --not "${earlier[@]}" "$baseline" \
    | sed -n 's/.*(#\([0-9]\{1,\}\))$/\1/p' | awk '!seen[$0]++')

errors=$(mktemp)
trap 'rm -f "$errors"' EXIT

declare -A fixed_by=()
order=()
for pull in "${pulls[@]}"; do
    if ! linked=$(gh pr view "$pull" --repo "$repo" --json closingIssuesReferences 2>"$errors"); then
        if grep -q 'Could not resolve to a PullRequest' "$errors"; then
            echo "#$pull is not a pull request of $repo; skipped"
            continue
        fi
        cat "$errors" >&2
        echo "could not read pull request #$pull" >&2
        exit 1
    fi
    while read -r issue; do
        [[ -n "$issue" ]] || continue
        if [[ -z "${fixed_by[$issue]:-}" ]]; then
            order+=("$issue")
            fixed_by[$issue]="#$pull"
        else
            fixed_by[$issue]+=", #$pull"
        fi
    done < <(jq -r --arg repo "$repo" '.closingIssuesReferences[]
        | select("\(.repository.owner.login)/\(.repository.name)" == $repo) | .number' <<<"$linked")
done

mark="<!-- release-notify $version -->"
posted=0
for issue in "${order[@]}"; do
    if [[ "$stable" == true ]]; then
        text="The fix for this issue (${fixed_by[$issue]}) is in release [\`$version\`]($release_url).

To install it, select **Settings > General > Check for Updates** on the JetKVM."
    else
        text="The fix for this issue (${fixed_by[$issue]}) is in dev release [\`$version\`]($release_url).

To install it, turn on **Settings > Advanced > Dev Channel Updates** on the JetKVM, and then select **Settings > General > Check for Updates**."
    fi
    body="$text
$mark"
    if ! existing=$(gh api --paginate "repos/$repo/issues/$issue/comments" \
        --jq '.[] | select(.user.login == "github-actions[bot]") | .body'); then
        echo "could not read the comments of #$issue" >&2
        exit 1
    fi
    if grep -qF -- "$mark" <<<"$existing"; then
        echo "#$issue already has the comment for $version"
        continue
    fi
    if [[ "$dry_run" == true ]]; then
        printf 'would comment on #%s:\n%s\n\n' "$issue" "$text"
    else
        gh issue comment "$issue" --repo "$repo" --body "$body" >/dev/null
        echo "commented on #$issue (${fixed_by[$issue]})"
    fi
    posted=$((posted + 1))
done
echo "$tag: ${#pulls[@]} pull requests, ${#order[@]} fixed issues, $posted comments$([[ "$dry_run" == true ]] && echo ' (dry run)')"
