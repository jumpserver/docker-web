#!/bin/sh
set -eu
here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
. "$here/../client-version.txt"
dir=/opt/download/public
# Only explicitly tested private-access builds are eligible. A generic
# JumpServer installer of the same architecture is not necessarily compatible.
set --
for platform in ${PRIVATE_ACCESS_CLIENTS:-}; do
    case "$platform" in
        macos-arm64) file="${CLIENT_NAME}Client_${CLIENT_VERSION}_aarch64.dmg";;
        windows-x64) file="${CLIENT_NAME}Client_${CLIENT_VERSION}_x64-setup.exe";;
        *) echo 'Private client is not bundled by client.sh' >&2; exit 1;;
    esac
    set -- "$@" "$platform=$dir/$file"
done
exec sh "$here/stage.sh" /opt/private-access "$CLIENT_VERSION" release "$@"
