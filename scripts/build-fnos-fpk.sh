#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

prepare_package() {
  local version=$1 platform=$2 package=$3 notes=$4
  cp -R "$root/deploy/fnos/." "$package/"
  mkdir -p "$package/wizard" "$package/app/ui/images"
  python3 - "$package" "$notes" "$version" "$platform" <<'PY'
from pathlib import Path
import sys

package, notes = map(Path, sys.argv[1:3])
version, platform = sys.argv[3:]
lines = notes.read_text(encoding="utf-8").splitlines()
if "---" not in lines:
    sys.exit(f"更新说明缺少中英文分隔行：{notes}")
changelog = "\n".join(lines[:lines.index("---")]).strip()
if not changelog:
    sys.exit(f"中文更新说明为空：{notes}")
changelog = changelog.replace("\\", "\\\\").replace("\n", "\\n")
manifest = package / "manifest"
manifest.write_text(manifest.read_text().replace("@VERSION@", version)
                    .replace("@PLATFORM@", platform).replace("@CHANGELOG@", changelog))
template = package / "app/docker/docker-compose.yaml.tpl"
compose = template.read_text().replace("@VERSION@", version)
template.write_text(compose)
# 首次安装时，飞牛会在 install_callback 前读取这份文件并替换 TRIM 变量。
template.with_suffix("").write_text(compose.replace("      # @ACCESSIBLE_VOLUMES@\n", ""))
PY
}

main() {
  umask 022
  if (( $# < 3 || $# > 4 )) || { (( $# == 4 )) && [[ $4 != --nosign ]]; }; then
    echo '用法：build-fnos-fpk.sh <version> <x86|arm> <outdir> [--nosign]' >&2
    return 2
  fi
  local version=$1 arch=$2 outdir=$3 platform
  [[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || { echo '版本须为 X.Y.Z' >&2; return 2; }
  case "$arch" in
    x86) platform=linux/amd64 ;;
    arm) platform=linux/arm64 ;;
    *) echo '平台须为 x86 或 arm' >&2; return 2 ;;
  esac

  local -a signing=(--nosign)
  if (( $# == 3 )); then
    if [[ ! -f ${FNOS_DEVELOPER_KEY_FILE:-} || ! -s ${FNOS_DEVELOPER_KEY_FILE:-} ||
          ! -f ${FNOS_DEVELOPER_CRT_FILE:-} || ! -s ${FNOS_DEVELOPER_CRT_FILE:-} ]]; then
      echo '签名需要非空的 FNOS_DEVELOPER_KEY_FILE 和 FNOS_DEVELOPER_CRT_FILE' >&2
      return 1
    fi
    signing=(--key "$(realpath "$FNOS_DEVELOPER_KEY_FILE")" --cert "$(realpath "$FNOS_DEVELOPER_CRT_FILE")")
  fi

  local cache=${RUNNER_TEMP:-$root/temp}/fnpack
  local binary=fnpack-1.3.4-linux-amd64
  local digest=f1c8579c161b4dea79cbe193343a32a52b238a77312c73ade7672880408a0269
  mkdir -p "$cache" "$root/temp" "$outdir"
  outdir=$(realpath "$outdir")
  work=$(mktemp -d "$root/temp/fnos-package.XXXXXX")
  trap 'rm -rf -- "$work"' EXIT
  if [[ ! -f $cache/$binary ]]; then
    curl -fsSL --retry 3 "https://static2.fnnas.com/fnpack/$binary" -o "$work/$binary"
    printf '%s  %s\n' "$digest" "$work/$binary" | sha256sum -c -
    install -m 0755 "$work/$binary" "$cache/$binary"
  fi
  printf '%s  %s\n' "$digest" "$cache/$binary" | sha256sum -c -

  local package=$work/org.roomusic.app
  prepare_package "$version" "$arch" "$package" "$root/docs/releases/v$version.md"
  local icon=$root/frontend/public/icons/icon-512.png size ffmpeg
  if ! command -v convert >/dev/null; then
    ffmpeg=$(command -v ffmpeg || "$root/scripts/ffmpeg-pinned.sh")
  fi
  for size in 64 256; do
    if [[ -n ${ffmpeg:-} ]]; then
      "$ffmpeg" -loglevel error -i "$icon" -vf "scale=$size:$size:flags=lanczos" -frames:v 1 "$package/app/ui/images/icon_$size.png"
    else
      convert "$icon" -resize "${size}x${size}" "$package/app/ui/images/icon_$size.png"
    fi
  done
  cp "$package/app/ui/images/icon_64.png" "$package/ICON.PNG"
  cp "$package/app/ui/images/icon_256.png" "$package/ICON_256.PNG"

  local app_image="qlqqs/roomusic:$version" postgres_ref postgres_image
  postgres_ref=$(sed -n 's/^x-postgres-image: &postgres-image //p' "$root/compose.prod.yaml")
  if [[ ! $postgres_ref =~ ^[^[:space:]@]+:[^[:space:]@]+@sha256:[0-9a-f]{64}$ ]]; then
    echo 'compose.prod.yaml 的 x-postgres-image 必须包含镜像标签和 SHA-256 摘要' >&2
    return 1
  fi
  postgres_image=${postgres_ref%@*}
  docker pull --platform "$platform" "$app_image"
  docker pull --platform "$platform" "$postgres_ref"
  docker tag "$postgres_ref" "$postgres_image"
  docker save --platform "$platform" -o "$package/app/docker/images.tar" "$app_image" "$postgres_image"
  (cd "$work" && "$cache/$binary" build --directory "$package" "${signing[@]}")
  mv "$work/org.roomusic.app.fpk" "$outdir/roomusic_${version}_${arch}.fpk"
  printf '%s\n' "$outdir/roomusic_${version}_${arch}.fpk"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  main "$@"
fi
