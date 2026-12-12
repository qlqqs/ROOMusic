#!/usr/bin/env bash
set -euo pipefail

package="$(cd "$(dirname "$0")/.." && pwd)"
temp="$package/../../../temp"
mkdir -p "$temp"
work="$(mktemp -d "$temp/taglib.XXXXXXXX")"
trap 'rm -rf "$work"' EXIT

fetch() {
  local repo="$1" commit="$2" digest="$3" target="$4"
  curl -fsSL --retry 3 "https://codeload.github.com/$repo/tar.gz/$commit" -o "$work/source.tar.gz"
  printf '%s  %s\n' "$digest" "$work/source.tar.gz" | sha256sum -c -
  mkdir -p "$target"
  tar -xzf "$work/source.tar.gz" --strip-components=1 -C "$target"
}

fetch taglib/taglib 7d86716194777e0294453bfdc9dd170bd033e1f4 \
  4e8ecdd894854441465784869d4d0092f32c98455c51e9b21102fdda2dbe5081 "$work/taglib"
fetch nemtrif/utfcpp df857efc5bbc2aa84012d865f7d7e9cccdc08562 \
  911ff4f13cc7bfece2b5f65e7468b962db19c9727f89d560b2617360af08f538 "$work/taglib/3rdparty/utfcpp"
cp -R "$package"/{CMakeLists.txt,taglib.cpp,utf8-nothrow,build} "$work/"
image="$(docker build -q --platform linux/amd64 "$package/build")"
docker run --rm --network none --platform linux/amd64 --user "$(id -u):$(id -g)" \
  -v "$work:/pwd" -w /pwd --entrypoint bash "$image" ./build/build.sh /opt/wasi-sdk
mv "$work/taglib.wasm" "$package/taglib.wasm"
sha256sum "$package/taglib.wasm"
