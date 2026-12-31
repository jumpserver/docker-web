#!/bin/sh
# Publish a closed set of files for the pre-login listener. Never grant that
# listener the general /opt/download directory (also contains unrelated tools).
set -eu
export LC_ALL=C
umask 022
here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
out=$1
version=$2
channel=$3
shift 3
case "$version" in ''|*[!a-zA-Z0-9._+-]*) echo 'Invalid client version' >&2; exit 1;; esac
[ "${#version}" -le 80 ] || exit 1
case "$channel" in release|preview) ;; *) exit 1;; esac
# Run once per image build. A stale or partially populated tree must not leak.
mkdir "$out"
mkdir "$out/guide" "$out/download" "$out/download/client"
cp "$here/page/index.html" "$out/guide/"
cp "$here/page/guide.css" "$here/page/guide.js" "$here/page/languages.js" "$here/page/mark.svg" "$here/page/network.svg" "$out/download/"
manifest="$out/download/manifest.json"
printf '{"schema":1,"version":"%s","channel":"%s","clients":[' "$version" "$channel" > "$manifest"
sep=''
seen=' '
for entry in "$@"; do
    platform=${entry%%=*}
    file=${entry#*=}
    name=${file##*/}
    case "$name" in ''|.*|*[!A-Za-z0-9._+-]*) echo 'Invalid package filename' >&2;exit 1;; esac
    case "$platform:$name" in
        macos-arm64:*.dmg|macos-arm64:*.pkg|macos-x64:*.dmg|windows-x64:*.exe|linux-x64:*.deb|linux-arm64:*.deb) ;;
        *) echo 'Unexpected platform or package extension' >&2; exit 1;;
    esac
    case "$seen" in *" $platform "*) echo 'Duplicate client platform' >&2;exit 1;; esac
    seen="$seen$platform "
    if [ ! -f "$file" ] || [ -L "$file" ] || [ ! -s "$file" ]; then
        echo 'Missing or invalid private access client' >&2;exit 1
    fi
    # Keep the large installers in the same image layer as client.sh.
    target="$out/download/client/$name"
    ln "$file" "$target"
    chmod 644 "$target"
    bytes=$(wc -c < "$target" | tr -d '[:space:]')
    digest=$(sha256sum < "$target")
    printf '%s{"platform":"%s","file":"%s","bytes":%s,"sha256":"%s"}' \
        "$sep" "$platform" "$name" "$bytes" "${digest%% *}" >> "$manifest"
    sep=,
done
printf ']}\n' >> "$manifest"
chmod 644 "$out/guide/index.html" "$out/download/"*.css "$out/download/"*.js "$out/download/"*.svg "$manifest"
