#!/usr/bin/env bash
# 发布前只读门禁：只更新远端引用，不修改工作树、不创建标签、不推送。
set -euo pipefail
export LC_ALL=C
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"
fail() { printf '发布检查失败：%s\n' "$1" >&2; exit 1; }
[[ $# == 1 ]] || fail '用法：scripts/release-check.sh vX.Y.Z'
version="$1"
[[ "$version" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || fail '版本必须是 vX.Y.Z（不含前导零或预发布后缀）'
[[ "$(git branch --show-current)" == main ]] || fail '当前分支必须是 main'
[[ -z "$(git status --porcelain --untracked-files=all)" ]] || fail '工作区必须干净'
git fetch origin main:refs/remotes/origin/main --tags
git merge-base --is-ancestor origin/main HEAD || fail '远端 main 不是本地 HEAD 的祖先，请先同步'
if git show-ref --verify --quiet "refs/tags/$version"; then fail '版本标签已存在'; fi
latest="$(git tag --list 'v*' | sort -V | tail -n 1)"
if [[ -n "$latest" && "$(printf '%s\n%s\n' "$latest" "$version" | sort -V | tail -n 1)" != "$version" ]]; then
  fail '新版本必须大于所有已有 v* 标签'
fi
notes="docs/releases/$version.md"
git cat-file -e "HEAD:$notes" 2>/dev/null || fail "缺少更新说明：先提交 $notes"
[[ -n "$(git show "HEAD:$notes" | tr -d '[:space:]')" ]] || fail "更新说明为空：$notes"
# 格式见 docs/development-environment.md 的“发布”一节。
python3 - "$notes" <<'PY'
import subprocess
import sys

notes = sys.argv[1]
text = subprocess.check_output(["git", "show", f"HEAD:{notes}"], text=True)


def fail(message):
    print(f"发布检查失败：{message}：{notes}", file=sys.stderr)
    sys.exit(1)


# 中英双语：中文在前，单独一行 --- 分隔，英文在后，两段都不能为空。
halves = [[]]
for line in text.splitlines():
    if line == "---":
        halves.append([])
    else:
        halves[-1].append(line)
if len(halves) != 2 or not all(any(line.strip() for line in half) for half in halves):
    fail("更新说明须为中英双语：中文、单独一行 ---、英文")

# 两段都是一句概括加按固定顺序排列的分组，分组可省略，但中英两段须一一对应。
SECTIONS = {
    "中文": ["⚠️ 升级注意", "安全", "新功能", "改进", "修复"],
    "英文": ["⚠️ Upgrade notes", "Security", "New features", "Improvements", "Fixes"],
}
used = []
for (language, names), lines in zip(SECTIONS.items(), halves):
    content = [line for line in lines if line.strip()]
    if content[0].startswith("#"):
        fail(f"{language}部分开头先写一句概括本版，再写分组")
    # 警告符号后的变体选择符可有可无，比较时去掉。
    plain = [name.replace("️", "") for name in names]
    order, items = [], {}
    for line in content:
        if line.startswith("#"):
            title = line.removeprefix("## ").replace("️", "")
            if not line.startswith("## ") or title not in plain:
                fail(f"{language}部分的标题只能是二级标题：{'、'.join(names)}，现为“{line}”")
            index = plain.index(title)
            if order and index <= order[-1]:
                fail(f"{language}部分的分组须按 {'、'.join(names)} 的顺序排列且不重复")
            order.append(index)
            items[index] = 0
        elif order and line.startswith("- "):
            items[order[-1]] += 1
    if not order:
        fail(f"{language}部分至少要有一个分组：{'、'.join(names)}")
    empty = [names[index] for index in order if not items[index]]
    if empty:
        fail(f"{language}部分的分组“{empty[0]}”下没有以 - 开头的条目")
    used.append(order)
if used[0] != used[1]:
    fail("中英两部分的分组须一一对应")
PY
# 只检查 HEAD 的 Git 对象；不读取工作树中的 .env 或其他私密文件。
# 首发包含根提交，不能遗漏第一个提交里引入的文件。
base="$(git tag --merged HEAD --list 'v*' | sort -V | tail -n 1)"
if [[ -z "$base" ]]; then base="$(git hash-object -t tree /dev/null)"; fi
python3 - "$base" <<'PY'
import fnmatch
import os
import re
import subprocess
import sys


def git(*args):
    return subprocess.check_output(["git", *args])


base = sys.argv[1]
paths = git("diff", "--no-ext-diff", "--no-textconv", "--name-only", "--diff-filter=ACMRT", "-z", base, "HEAD").split(b"\0")
blocked = []
for raw in filter(None, paths):
    path = os.fsdecode(raw)
    name = path.rsplit("/", 1)[-1]
    example = name.startswith(".env.") and name.endswith(".example")
    private = not example and (name == ".env" or name.startswith(".env."))
    private |= any(fnmatch.fnmatchcase(name, pattern) for pattern in ("*.pem", "*.key", "*.p12", "id_rsa*", "*.dump"))
    if private:
        blocked.append(path)
if blocked:
    for path in blocked:
        print(f"禁止发布敏感文件：{path!r}:0", file=sys.stderr)
    sys.exit(1)

# 前缀后须有令牌字符，避免把规范里的裸前缀和本脚本的正则声明误判为凭据。
pattern = re.compile(rb"(?:ghp_|github_pat_|gho_|glpat-)[A-Za-z0-9_]+|AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|xox[baprs]-[A-Za-z0-9-]+|sk-[A-Za-z0-9]{20,}")
hunk = re.compile(rb"^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@")
found = False
for raw in filter(None, paths):
    path = os.fsdecode(raw)
    diff = git("diff", "--no-ext-diff", "--no-textconv", "--text", "--no-renames", "--unified=0", base, "HEAD", "--", path)
    line_number = None
    for line in diff.splitlines():
        match = hunk.match(line)
        if match:
            line_number = int(match[1])
        elif line_number is not None and line.startswith(b"+"):
            if pattern.search(line[1:]):
                print(f"疑似令牌：{path!r}:{line_number}", file=sys.stderr)
                found = True
            line_number += 1
        elif line_number is not None and line.startswith(b" "):
            line_number += 1
if found:
    sys.exit(1)
PY
printf '发布检查通过：版本 %s，提交 %s。未打标签、未推送。\n' "$version" "$(git rev-parse HEAD)"
