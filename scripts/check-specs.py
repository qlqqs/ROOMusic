#!/usr/bin/env python3
"""检查 .trellis/spec：单份规范不超过注入上限，文档里的相对链接指向存在的文件和标题。"""
import collections
import re
import subprocess
import sys
from pathlib import Path
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parent.parent
# 与 .claude/hooks/inject-subagent-context.py 的 DEFAULT_MAX_FILE_BYTES 相同：超出部分不会给到子代理。
MAX_BYTES = 32768
LINK = re.compile(r"\[[^\]\n]*\]\(([^)\s]+)(?:\s+\"[^\"]*\")?\)")


def markdown_lines(path):
    """逐行返回代码块以外的内容。"""
    fence = False
    for number, line in enumerate(path.read_text(encoding="utf-8").split("\n"), 1):
        if line.lstrip().startswith("```"):
            fence = not fence
        elif not fence:
            yield number, line


def anchors(path):
    """按 GitHub 的规则算出每个标题的锚点；重名的依次加 -1、-2。"""
    seen, result = collections.Counter(), set()
    for _, line in markdown_lines(path):
        heading = re.match(r"#{1,6} +(.*?)\s*$", line)
        if not heading:
            continue
        text = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", heading[1]).replace("`", "").strip().lower()
        slug = re.sub(r"\s", "-", re.sub(r"[^\w\- ]", "", text))
        result.add(slug if seen[slug] == 0 else f"{slug}-{seen[slug]}")
        seen[slug] += 1
    return result


def main():
    tracked = subprocess.run(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", "*.md"],
        cwd=ROOT, check=True, capture_output=True, text=True,
    ).stdout.split("\0")
    # 任务与日志是当时的记录，不随规范改名更新。
    files = [ROOT / name for name in tracked if name and not name.startswith((".trellis/tasks/", ".trellis/workspace/"))]
    problems, known = [], {}
    for path in files:
        if not path.exists():
            continue
        name = path.relative_to(ROOT)
        size = path.stat().st_size
        if name.parts[:2] == (".trellis", "spec") and size > MAX_BYTES:
            problems.append(f"{name}: {size} 字节，超过 {MAX_BYTES}，按主题拆开")
        for number, line in markdown_lines(path):
            for target in LINK.findall(re.sub(r"`[^`]*`", "", line)):
                if re.match(r"[a-z][a-z0-9+.-]*:|//|/", target, re.I):
                    continue
                file_part, _, anchor = target.partition("#")
                linked = (path.parent / unquote(file_part)).resolve() if file_part else path
                if not linked.exists():
                    problems.append(f"{name}:{number}: 链接的文件不存在：{target}")
                elif anchor and linked.suffix == ".md":
                    if linked not in known:
                        known[linked] = anchors(linked)
                    if unquote(anchor) not in known[linked]:
                        problems.append(f"{name}:{number}: 链接的标题不存在：{target}")
    if problems:
        print("\n".join(problems), file=sys.stderr)
        sys.exit(1)
    print(f"规范检查通过：{len(files)} 份文档")


if __name__ == "__main__":
    main()
