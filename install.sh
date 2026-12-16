#!/bin/sh
# Install the latest Ouro release binary.
#
#   curl -fsSL https://raw.githubusercontent.com/VBenevides/Ouro/main/install.sh | sh
#
# Environment:
#   OURO_VERSION      release version to install (default: latest GitHub release)
#   OURO_INSTALL_DIR  destination directory (default: ~/.local/bin)
#   OURO_REPO         GitHub repository URL (default: https://github.com/VBenevides/Ouro)
#
# Needs curl and sha256sum or shasum. Linux x86-64 only.
set -eu

repo=${OURO_REPO:-https://github.com/VBenevides/Ouro}
repo=${repo%/}
repo=${repo%.git}
repo=${repo%/}
install_dir=${OURO_INSTALL_DIR:-"${HOME:?HOME is required}/.local/bin"}
version=${OURO_VERSION:-}

fail() {
    echo "install: $1" >&2
    exit 1
}

case "$repo" in
    https://*) ;;
    *) fail "OURO_REPO must use https" ;;
esac

command -v curl >/dev/null 2>&1 || fail "curl is required on PATH"
if command -v sha256sum >/dev/null 2>&1; then
    check_sha256() { sha256sum -c "$1"; }
elif command -v shasum >/dev/null 2>&1; then
    check_sha256() { shasum -a 256 -c "$1"; }
else
    fail "sha256sum or shasum is required on PATH"
fi

case "$(uname -s 2>/dev/null || true)" in
    Linux) ;;
    *) fail "release binaries support Linux only; install from source with make install" ;;
esac
case "$(uname -m 2>/dev/null || true)" in
    x86_64 | amd64) ;;
    *) fail "release binaries support x86-64 only; install from source with make install" ;;
esac

tmp=$(mktemp -d "${TMPDIR:-/tmp}/ouro-install.XXXXXX")
trap 'rm -rf "$tmp"; rm -f "$install_dir/.ouro.new.$$"' 0

if [ -z "$version" ]; then
    echo "install: finding the latest release" >&2
    url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$repo/releases/latest") \
        || fail "could not read the latest release from $repo; set OURO_VERSION to a release version"
    url=${url%/}
    tag=${url##*/}
    case "$tag" in
        v[0-9]*) version=${tag#v} ;;
        *) fail "no release found at $repo; install from source with make install" ;;
    esac
fi

case "$version" in
    v[0-9]*) version=${version#v} ;;
esac
case "$version" in
    [0-9]*) ;;
    *) fail "invalid release version: $version" ;;
esac
case "$version" in
    *[!0-9A-Za-z.+-]*) fail "invalid release version: $version" ;;
esac

asset="ouro-v$version-linux-amd64"
base="$repo/releases/download/v$version"
echo "install: downloading ouro $version" >&2
curl -fsSL -o "$tmp/$asset.sha256" "$base/$asset.sha256" \
    || fail "could not download $base/$asset.sha256"
curl -fsSL -o "$tmp/$asset" "$base/$asset" \
    || fail "could not download $base/$asset"
(cd "$tmp" && check_sha256 "$asset.sha256" >/dev/null) || fail "checksum mismatch for $asset"

mkdir -p -- "$install_dir" || fail "could not create $install_dir"
stage="$install_dir/.ouro.new.$$"
if cp "$tmp/$asset" "$stage" && chmod 0755 "$stage" && mv -f "$stage" "$install_dir/ouro"; then
    :
else
    rm -f "$stage" 2>/dev/null || true
    fail "could not write $install_dir/ouro"
fi
echo "install: ouro $version installed to $install_dir/ouro" >&2

found=$(command -v ouro 2>/dev/null || true)
if [ "$found" != "$install_dir/ouro" ]; then
    if [ -n "$found" ]; then
        echo "install: warning: $found is found first on PATH and will run instead" >&2
    else
        echo "install: add $install_dir to PATH" >&2
    fi
fi
echo "install: run 'ouro skill' to print the agent skill, and 'ouro update' to update" >&2
