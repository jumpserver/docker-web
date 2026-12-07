#!/usr/bin/env bash
set -euo pipefail

version=${RELEASE_TAG#tinker-}
stable_version='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
if [[ "$RELEASE_TAG" != "tinker-$version" || ! "$version" =~ $stable_version ]]; then
    echo "Skipping unsupported Tinker release tag: $RELEASE_TAG"
    exit 0
fi

asset="Tinker_Installer_${version}.exe"
gh api "repos/{owner}/{repo}/releases/tags/$RELEASE_TAG" | jq -e --arg asset "$asset" '
    .draft == false and .prerelease == false and
    any(.assets[]; .name == $asset and .state == "uploaded" and .size > 0)
' > /dev/null || { echo "Expected a published release with $asset" >&2; exit 1; }

branch=pr@dev@upgrade_tinker
ref="refs/heads/$branch"
# Another release or the image build can push to this branch between fetch and push.
for attempt in 1 2 3; do
    git fetch --quiet --no-tags --depth=1 origin '+refs/heads/dev:refs/remotes/origin/dev'
    pending=$(git ls-remote --heads origin "$ref" | cut -f1)
    refs=(origin/dev)
    if [[ -n "$pending" ]]; then
        git fetch --quiet --no-tags --depth=1 origin "$pending"
        refs+=("$pending")
    fi

    for revision in "${refs[@]}"; do
        pinned=$(git show "$revision:versions.txt" | sed -n 's/^TINKER_VERSION=//p')
        if [[ ! "$pinned" =~ $stable_version ]]; then
            echo "Invalid TINKER_VERSION at $revision: $pinned" >&2
            exit 1
        fi
        if [[ "$version" == "$pinned" ]] || ! printf '%s\n' "$pinned" "$version" | sort -V -C; then
            echo "Keeping $pinned at $revision for release $RELEASE_TAG"
            exit 0
        fi
    done

    git checkout --quiet --detach origin/dev
    git show origin/dev:versions.txt | sed "s/^TINKER_VERSION=.*/TINKER_VERSION=$version/" > versions.txt
    git -c user.name='github-actions[bot]' -c user.email='41898282+github-actions[bot]@users.noreply.github.com' \
        commit -m "chore: update bundled Tinker from docker-web releases" -- versions.txt
    if git push --force-with-lease="$ref:$pending" origin "HEAD:$ref"; then
        exit 0
    fi
    echo "Upgrade push failed on attempt $attempt" >&2
done
exit 1
