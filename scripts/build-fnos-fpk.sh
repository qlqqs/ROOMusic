#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
pg_version=18.7.0
debian=debian:12-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

prepare_package() {
  local version=$1 platform=$2 package=$3 notes=$4
  cp -R "$root/deploy/fnos/." "$package/"
  mkdir -p "$package/wizard" "$package/app/ui/images"
  python3 - "$package" "$notes" "$version" "$platform" <<'PY'
from pathlib import Path
import re
import sys

package, notes = map(Path, sys.argv[1:3])
version, platform = sys.argv[3:]
lines = notes.read_text(encoding="utf-8").splitlines()
if "---" not in lines:
    sys.exit(f"更新说明缺少中英文分隔行：{notes}")
changelog = "\n".join(lines[:lines.index("---")]).strip()
if not changelog:
    sys.exit(f"中文更新说明为空：{notes}")
plain_lines = []
for line in changelog.split("\n"):
    line = re.sub(r"^#{1,6}\s+(.*)", r"【\1】", line)
    # 飞牛应用中心把每行显示成一条列表，列表符号去掉不再补圆点。
    line = re.sub(r"^\s*[-*]\s+", "", line)
    line = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", line)
    line = line.replace("**", "").replace("`", "")
    # 加粗小标题去掉标记后，中文标点后面不留空格。
    plain_lines.append(re.sub(r"([。！？；：，）])\s+", r"\1", line))
changelog = "\n".join(plain_lines)
manifest = package / "manifest"
manifest.write_text(manifest.read_text().replace("@VERSION@", version)
                    .replace("@PLATFORM@", platform).replace("@CHANGELOG@", changelog))
PY
}

copy_release() (
  local version=$1 platform=$2 app=$3 container
  container=$(docker create --platform "$platform" "${FNOS_SOURCE_IMAGE:-ghcr.io/qlqqs/roomusic:$version}")
  trap 'docker rm -v "$container" >/dev/null' EXIT
  mkdir -p "$app/lib" "$app/share/licenses" "$app/postgres"
  docker cp "$container:/app/roomusic" - | tar -xO > "$app/bin/roomusic"
  chmod 0755 "$app/bin/roomusic"
  docker cp "$container:/usr/local/bin/ffmpeg" "$app/bin/ffmpeg"
  if [[ $platform == linux/amd64 ]]; then
    docker cp "$container:/usr/local/bin/fpcalc" "$app/bin/fpcalc"
  else
    docker cp "$container:/opt/fpcalc" "$app/lib/fpcalc"
  fi
  docker cp "$container:/opt/roomusic-embed" "$app/lib/embed"
  docker cp "$container:/usr/share/doc/roomusic/." "$app/share/licenses/"
  cp "$root/deploy/production/postgres/pg_hba.conf" "$app/postgres/"
)

install_postgres() {
  local arch=$1 app=$2 cache=$3 target digest archive
  local pgsql=$app/pgsql repo=theseus-rs/postgresql-binaries
  case "$arch" in
    x86)
      target=x86_64-unknown-linux-gnu
      digest=53ca01952cb581145e4fb16b6b3b675da345a82879f350707b9f65863a0642f4 ;;
    arm)
      target=aarch64-unknown-linux-gnu
      digest=6fcf45163aa044fe58597885b0e27c4b1614c53ad088d4d0ebbbfdf5df510eaf ;;
  esac
  archive=postgresql-$pg_version-$target.tar.gz
  if [[ ! -f $cache/$archive ]]; then
    curl -fsSL --retry 3 "https://github.com/$repo/releases/download/$pg_version/$archive" -o "$work/$archive"
    printf '%s  %s\n' "$digest" "$work/$archive" | sha256sum -c -
    mv "$work/$archive" "$cache/"
  fi
  printf '%s  %s\n' "$digest" "$cache/$archive" | sha256sum -c -
  if [[ ${CI:-} == true ]] || gh auth status >/dev/null 2>&1; then
    gh attestation verify "$cache/$archive" --repo "$repo"
  else
    echo '本机没有 gh 登录凭据，跳过 PostgreSQL 来源证明验证。' >&2
  fi
  mkdir -p "$pgsql" "$app/share/licenses/postgresql"
  tar -xzf "$cache/$archive" -C "$pgsql" --strip-components=1 \
    --exclude='*/include' --exclude='*.a' --exclude='*/pgxs' --exclude='*/share/doc' \
    --exclude='*plpython*' --exclude='*libpython*' --exclude='*ecpg*' --exclude='*libpgtypes*'
  find "$pgsql/bin" -mindepth 1 ! -name initdb ! -name postgres ! -name pg_ctl \
    ! -name pg_dump ! -name pg_restore ! -name psql -delete
  mv "$pgsql"/{COPYRIGHT,LICENSE,dependency-notices} "$app/share/licenses/postgresql/"
  rm -f "$pgsql"/*.json "$pgsql/README.md"
}

build_locale() {
  local platform=$1 app=$2
  mkdir -p "$app/locale"
  docker run --rm --platform "$platform" "$debian" bash -euo pipefail -c '
    apt-get update -qq >&2
    DEBIAN_FRONTEND=noninteractive apt-get install -yqq --no-install-recommends locales >&2
    localedef -i en_US -f UTF-8 /tmp/en_US.utf8
    tar -C /tmp -cf - en_US.utf8
  ' | tar -C "$app/locale" -xf -
}

check_package() {
  local platform=$1 app=$2
  docker run --rm -i --network none --platform "$platform" --user nobody \
    -v "$app:/package:ro" "$debian" bash -s <<'BASH'
set -euo pipefail
export PATH=/package/pgsql/bin:$PATH
export PGHOST=/tmp PGDATA=/tmp/pgdata
test "$(LOCPATH=/package/locale LC_ALL=en_US.utf8 locale charmap)" = UTF-8
initdb --locale-provider=builtin --builtin-locale=C.UTF-8 --locale=C.UTF-8 -A trust
pg_ctl -w start -o "-k /tmp -c listen_addresses="
psql -X -v ON_ERROR_STOP=1 -d postgres -c 'CREATE EXTENSION pg_trgm'
env -i LC_ALL=C /package/pgsql/bin/pg_dump -h /tmp -Fc -f /tmp/db.dump postgres
env -i LC_ALL=C /package/pgsql/bin/pg_restore -l /tmp/db.dump > /dev/null
pg_ctl -w stop
# 脚本经标准输入交给 bash，读标准输入的命令（如 ffmpeg）要加 -nostdin，否则会吞掉后面的脚本。
env -i LC_ALL=C /package/bin/ffmpeg -nostdin -version
env -i LC_ALL=C /package/bin/fpcalc -version
env -i LC_ALL=C /package/bin/ffmpeg -nostdin -v error -f lavfi -i sine=frequency=440:duration=5 -ac 1 -ar 16000 -f f32le - |
  env -i LC_ALL=C /package/bin/roomusic-embed > /tmp/embedding
test "$(wc -c < /tmp/embedding)" -eq 7140
od -An -v -tu4 /tmp/embedding | awk '{for (indexNo=1; indexNo<=NF; indexNo++) if ($indexNo % 2147483648 >= 2139095040) exit 1}'
BASH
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
    # 签名包的程序必须取自核对过的镜像摘要，不用可变标签。
    if [[ ${FNOS_SOURCE_IMAGE:-} != *@sha256:* ]]; then
      echo '签名需要用 FNOS_SOURCE_IMAGE 指定带 @sha256: 摘要的镜像' >&2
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
  copy_release "$version" "$platform" "$package/app"
  install_postgres "$arch" "$package/app" "$cache"
  build_locale "$platform" "$package/app"
  check_package "$platform" "$package/app"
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

  (cd "$work" && "$cache/$binary" build --directory "$package" "${signing[@]}")
  mv "$work/org.roomusic.app.fpk" "$outdir/roomusic_${version}_${arch}.fpk"
  printf '%s\n' "$outdir/roomusic_${version}_${arch}.fpk"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  main "$@"
fi
