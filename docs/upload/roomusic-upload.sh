#!/usr/bin/env bash
# 把一个文件夹（或单个文件）上传到 ROOMusic，并等待这一批入库。
#
# 用法：roomusic-upload.sh <文件夹或文件> [音乐目录名称]
#
# 地址和令牌从环境变量读取，也可以写进配置文件（默认 ~/.config/roomusic/upload.env，可用 ROOMUSIC_UPLOAD_CONFIG 指定）：
#   ROOMUSIC_URL=https://music.example.com
#   ROOMUSIC_TOKEN=rmt_...
# 令牌在 ROOMusic 的“设置 › Agent › MCP与访问”里创建，权限选“仅上传”。
#
# 依赖：bash、curl、jq、GNU find（macOS 用 Homebrew 安装 findutils，并把 FIND 设为 gfind）。
# 退出码：0 已入库或文件均已存在；1 参数或配置错误（含令牌无效或无上传权限）；2 上传失败；3 等待入库超时。
set -euo pipefail

config=${ROOMUSIC_UPLOAD_CONFIG:-$HOME/.config/roomusic/upload.env}
if [[ -f $config ]]; then
  # shellcheck disable=SC1090
  source "$config"
fi
: "${ROOMUSIC_URL:?需要设置 ROOMUSIC_URL}"
: "${ROOMUSIC_TOKEN:?需要设置 ROOMUSIC_TOKEN}"
find_cmd=${FIND:-find}
wait_seconds=${ROOMUSIC_WAIT_SECONDS:-1800}

if [[ $# -lt 1 || ! -e $1 ]]; then
  echo "用法：$0 <文件夹或文件> [音乐目录名称]" >&2
  exit 1
fi

api="${ROOMUSIC_URL%/}/api/v1/library/uploads"
chunk=$((32 * 1024 * 1024))
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# 令牌写进 curl 的配置文件，不出现在进程列表里。
printf 'header = "Authorization: Bearer %s"\n' "$ROOMUSIC_TOKEN" >"$work/auth"
chmod 600 "$work/auth"

request() {
  curl --silent --show-error --config "$work/auth" "$@"
}

# 音频、歌词、CUE、抓轨日志和图片、PDF 附件；与网页上传接受的格式一致。
extensions='flac|mp3|ogg|opus|wav|m4a|ape|wv|aif|aiff|dsf|dff|aac|mka|wma|tak|lrc|cue|log|pdf|jpeg|jpg|png|gif|bmp|tif|tiff|webp'

source_path=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
parent=$(dirname "$source_path")
name=$(basename "$source_path")

# 1. 选择音乐目录：指定了名称就按名称找，否则取第一个可写的。
# 地址或令牌不对时在这里报错：401、403 按配置错误退出，并显示服务端的原因。
targets=$(request --write-out '\n%{http_code}' "$api/targets") || {
  echo "无法连接 $ROOMUSIC_URL" >&2
  exit 2
}
case ${targets##*$'\n'} in
  200) targets=${targets%$'\n'*} ;;
  401 | 403)
    echo "$(jq -r '.error.message // empty' <<<"${targets%$'\n'*}" 2>/dev/null || true)（HTTP ${targets##*$'\n'}）" >&2
    exit 1
    ;;
  *)
    echo "读取音乐目录失败（HTTP ${targets##*$'\n'}）" >&2
    exit 2
    ;;
esac
root_id=$(jq -r --arg name "${2:-}" '[.items[] | select(.writable and ($name == "" or .name == $name))][0].root_id // empty' <<<"$targets")
if [[ -z $root_id ]]; then
  echo "没有找到可写的音乐目录。" >&2
  exit 1
fi

# 2. 清单：文件夹上传为一组，路径以文件夹名开头；单个文件作为零散文件。隐藏文件和其他格式不上传。
if [[ -d $source_path ]]; then
  group=$(jq -n --arg name "$name" '$name')
  listing=$(cd "$parent" && "$find_cmd" "$name" -path '*/.*' -prune -o -type f -regextype posix-extended -iregex ".*\\.($extensions)" -printf '%p\t%s\n')
else
  group=null
  listing=$(cd "$parent" && "$find_cmd" "$name" -maxdepth 0 -type f -regextype posix-extended -iregex ".*\\.($extensions)" -printf '%p\t%s\n')
fi
if [[ -z $listing ]]; then
  echo "没有可以上传的文件。" >&2
  exit 1
fi
manifest=$(jq -R -s --arg root "$root_id" --argjson group "$group" '
  {root_id: $root, folders: [{name: $group, files: [split("\n")[] | select(. != "") | split("\t") | {relative_path: .[0], size: (.[1] | tonumber)}]}]}' <<<"$listing")

# 3. 建批次。
batch=$(request --header 'Content-Type: application/json' --data-binary "$manifest" --write-out '\n%{http_code}' "$api")
if [[ ${batch##*$'\n'} != 201 ]]; then
  echo "建立上传失败：${batch%$'\n'*}" >&2
  exit 2
fi
batch=${batch%$'\n'*}
batch_id=$(jq -r .id <<<"$batch")
echo "上传批次 $batch_id"

# 4. 逐个文件分块上传。偏移不一致（409 offset_conflict）时从服务端已接收的位置继续；网络或服务端错误重试三次。
upload_file() {
  local file_id=$1 path=$2 size=$3 offset=0 length status failures=0
  while :; do
    length=$((size - offset < chunk ? size - offset : chunk))
    # head 读够后 tail 会收到 SIGPIPE，不算失败。
    status=$({ tail -c +$((offset + 1)) "$parent/$path" || true; } | head -c "$length" |
      request --request PUT --header 'Content-Type: application/octet-stream' --data-binary @- \
        --output "$work/response" --write-out '%{http_code}' "$api/$batch_id/files/$file_id?offset=$offset") || status=000
    case $status in
      200)
        offset=$((offset + length))
        failures=0
        if ((offset >= size)); then
          return 0
        fi
        ;;
      409)
        if [[ $(jq -r '.error.code' "$work/response") != offset_conflict ]]; then
          echo "$path：$(jq -r '.error.message' "$work/response")" >&2
          return 1
        fi
        offset=$(jq -r '.error.details.offset' "$work/response")
        ;;
      000 | 5??)
        failures=$((failures + 1))
        if ((failures > 3)); then
          echo "$path：上传失败（HTTP $status）" >&2
          return 1
        fi
        sleep $((failures * 5))
        ;;
      *)
        echo "$path：$(jq -r '.error.message // empty' "$work/response" 2>/dev/null || true)（HTTP $status）" >&2
        return 1
        ;;
    esac
  done
}

while IFS=$'\t' read -r file_id path size; do
  echo "上传 $path"
  upload_file "$file_id" "$path" "$size" || exit 2
done < <(jq -r '.folders[].files[] | [.id, .relative_path, .size] | @tsv' <<<"$batch")

# 5. 等待入库：批次结束且扫描结束；文件都已存在（没有新文件发布）时不会扫描。
deadline=$((SECONDS + wait_seconds))
while ((SECONDS < deadline)); do
  if ! state=$(request --fail "$api/$batch_id"); then
    sleep 5
    continue
  fi
  status=$(jq -r .status <<<"$state")
  scan=$(jq -r '.scan_status // empty' <<<"$state")
  published=$(jq '[.folders[].files[] | select(.state == "published")] | length' <<<"$state")
  existing=$(jq '[.folders[].files[] | select(.state == "same" or .state == "skipped")] | length' <<<"$state")
  failed=$(jq '[.folders[].files[] | select(.state == "failed")] | length' <<<"$state")
  if [[ $status != uploading ]] && { [[ -n $scan && $scan != running ]] || ((published == 0)); }; then
    echo "完成：新增 $published 个文件，已存在 $existing 个，失败 $failed 个；扫描：${scan:-无}"
    [[ $status == finished && $failed == 0 ]] && exit 0
    exit 2
  fi
  sleep 5
done
echo "等待入库超时，批次 $batch_id 仍在处理，可以稍后在“最近上传”里查看。" >&2
exit 3
