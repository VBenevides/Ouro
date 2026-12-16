#!/usr/bin/env bash
# Build the Linux x86-64 release and create its local Git tag.
# With --publish, also push the tag and create the GitHub release.
set -euo pipefail

fail() { printf 'error: %s\n' "$*" >&2; exit 1; }

usage() {
    printf 'Usage: %s [--publish]\n' "$0" >&2
    exit 2
}

publish=0
case "${1-}" in
    '') [[ $# == 0 ]] || usage ;;
    --publish) publish=1; [[ $# == 1 ]] || usage ;;
    *) usage ;;
esac

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

for tool in git go readelf sha256sum; do
    command -v "$tool" >/dev/null 2>&1 || fail "$tool is required on PATH."
done

[[ -f VERSION ]] || fail 'VERSION is required.'
version=$(tr -d '\r\n' < VERSION)
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$ ]] || fail 'VERSION must contain one semantic version.'
[[ -f CHANGELOG.md ]] || fail 'CHANGELOG.md is required.'

# Match a release heading, not a version mentioned in another entry.
awk -v version="$version" '$1 == "##" && ($2 == "[" version "]" || $2 == version) { found=1 } END { exit !found }' CHANGELOG.md \
    || fail "CHANGELOG.md has no release heading for $version."

tag="v$version"
git rev-parse --verify HEAD >/dev/null
[[ -z $(git status --porcelain --untracked-files=normal) ]] || fail 'Commit or remove pending changes before generating a release.'
head=$(git rev-parse HEAD)

name="ouro-v$version-linux-amd64"
output="$root/dist/releases"
binary="$output/$name"
checksum="$binary.sha256"

# Release notes are the changelog entry for this version.
notes=$(awk -v version="$version" '
    $1 == "##" { if (on) exit; on = ($2 == "[" version "]" || $2 == version); next }
    on { print }' CHANGELOG.md)
notes=${notes#"${notes%%[![:space:]]*}"}
notes=${notes%"${notes##*[![:space:]]}"}
[[ -n $notes ]] || fail "The CHANGELOG.md entry for $version has no content for the release notes."

repo=""
if (( publish )); then
    # Check publication prerequisites before the build.
    command -v gh >/dev/null 2>&1 || fail 'GitHub CLI (gh) is required for --publish.'
    gh auth status --hostname github.com >/dev/null 2>&1 || fail 'Authenticate GitHub CLI with gh auth login before publishing.'
    # Use origin explicitly so GH_REPO cannot redirect publication elsewhere.
    remote=$(git config --get remote.origin.url || true)
    [[ $remote =~ ^(git@github\.com:|https://github\.com/)([^/]+/[^/]+)$ ]] || fail 'Publishing requires a GitHub origin using SSH or HTTPS.'
    repo=${BASH_REMATCH[2]%.git}
    if gh release view "$tag" --repo "$repo" >/dev/null 2>&1; then
        fail "GitHub release $tag already exists."
    fi
fi

reuse=0
if git show-ref --verify --quiet "refs/tags/$tag"; then
    # Resume a publication whose local build already succeeded for this commit.
    if (( publish )) && [[ $(git rev-parse "$tag^{commit}") == "$head" && -f $binary && -f $checksum ]]; then
        reuse=1
    else
        fail "Tag $tag already exists."
    fi
fi

# The backticks are Markdown, not command substitution.
# shellcheck disable=SC2016
install_note=$(printf 'Linux x86-64 static binary. Verify the checksum, then install it as `ouro`:\n\n```sh\nsha256sum -c %s.sha256\ninstall -m 0755 %s ~/.local/bin/ouro\n```\n\n%s' "$name" "$name" "$notes")

mkdir -p "$output"
if (( reuse )); then
    printf 'Reusing local tag %s and existing release files.\n' "$tag"
else
    [[ ! -e $binary && ! -e $checksum ]] || fail "Release output for $version already exists in $output."
    work=$(mktemp -d "$output/.release.XXXXXX")
    trap 'rm -rf -- "$work"' EXIT
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
        go build -trimpath -ldflags='-s -w' -o "$work/$name" ./cmd/ouro
    chmod 0755 "$work/$name"
    headers=$(readelf -h "$work/$name")
    [[ $headers == *'X86-64'* ]] || fail "$name is not an x86-64 ELF executable."
    [[ $(readelf -l "$work/$name") != *INTERP* ]] || fail "$name is dynamically linked."
    [[ $(readelf -d "$work/$name" 2>/dev/null) != *NEEDED* ]] || fail "$name has shared-library dependencies."
    (cd "$work" && sha256sum "$name" > "$name.sha256")
    [[ $(git rev-parse HEAD) == "$head" && -z $(git status --porcelain --untracked-files=normal) ]] \
        || fail 'The repository changed during the build. No tag was created.'
    # No force flag: a concurrent tag creation must fail rather than replace a tag.
    git tag -a "$tag" "$head" -m "Release $version"
    mv -- "$work/$name" "$binary"
    mv -- "$work/$name.sha256" "$checksum"
    rm -rf -- "$work"
    trap - EXIT
    printf 'Created local tag: %s\nBinary: %s\nChecksum: %s\n' "$tag" "$binary" "$checksum"
fi

if (( ! publish )); then
    printf 'No tag or artifact was pushed.\n'
    exit 0
fi

# Verify the files that will be uploaded.
expected=$(awk -v file="$name" '$2 == file || $2 == "*" file { print $1 }' "$checksum")
[[ $expected =~ ^[0-9a-fA-F]{64}$ ]] || fail 'The release checksum entry is invalid.'
actual=$(sha256sum -- "$binary")
[[ ${actual%% *} == "${expected,,}" ]] || fail 'Release binary checksum mismatch. Publication stopped.'

# Push only this tag, without force. Git rejects a different tag already on the remote.
git push origin "refs/tags/$tag:refs/tags/$tag"
gh release create "$tag" "$binary" "$checksum" \
    --repo "$repo" --verify-tag --title "Version $version" \
    --notes "$install_note"
printf 'Published %s to %s. The branch was not pushed.\n' "$tag" "$repo"
