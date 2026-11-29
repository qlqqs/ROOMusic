#!/usr/bin/env python3
"""按实测耗时把集成测试分片。

同一个包里的顶层测试串行运行，不同包并行运行，所以一片要跑多久取决于它最重的那个包。
分片时按耗时从长到短，每个测试放到放进去之后这一片最重的包最轻的那片；并列时选这个包已有耗时较少的，
再选总耗时较少的。每一片用同一份测试清单和耗时表各自计算，结果一致，每个测试只落在一片里。

用法：
  go test -list <正则> ./... | integration-shards.py assign <i> <n>   输出第 i 片的测试名，每行一个
  integration-shards.py update <go test -v 日志>...                   用 CI 日志重写耗时表

耗时表里没有的测试（新增的）按 DEFAULT_SECONDS 计；分片明显不均时，用最近一次 CI 的日志重新生成：
  gh run view <run-id> --log > ci.log && scripts/integration-shards.py update ci.log
"""

import re
import sys
from pathlib import Path

DURATIONS = Path(__file__).with_name("integration-test-durations.tsv")
DEFAULT_SECONDS = 3.0
# gh run view --log 每行前面是作业名、步骤名和时间戳。
LOG_PREFIX = re.compile(r"^[^\t]*\t[^\t]*\t\S+ ")
TOP_LEVEL_RESULT = re.compile(r"^--- (?:PASS|FAIL|SKIP): (Test\w+) \(([0-9.]+)s\)$")
PACKAGE_RESULT = re.compile(r"^(?:ok|FAIL|\?)\s+(\S+)")


def read_durations():
    durations = {}
    if DURATIONS.exists():
        for line in DURATIONS.read_text(encoding="utf-8").splitlines():
            if line and not line.startswith("#"):
                package, name, seconds = line.split("\t")
                durations[(package, name)] = float(seconds)
    return durations


def listed_tests(lines):
    """解析 go test -list 的输出：测试名之后跟着所属包的 ok 行。"""
    pending, tests = [], []
    for line in lines:
        line = line.rstrip("\n")
        if line.startswith("Test"):
            pending.append(line)
            continue
        match = PACKAGE_RESULT.match(line)
        if match:
            tests.extend((match.group(1), name) for name in pending)
            pending = []
    if pending:
        sys.exit("go test -list 的输出缺少包名行")
    return tests


def assign(index, count, lines):
    durations = read_durations()
    by_name = {}
    for package, name in listed_tests(lines):
        by_name.setdefault(name, {})[package] = durations.get((package, name), DEFAULT_SECONDS)
    # 同名测试在多个包里时，-run 会让它们落在同一片。
    order = sorted(by_name, key=lambda name: (-max(by_name[name].values()), name))
    loads = [{} for _ in range(count)]
    totals = [0.0] * count
    chosen = []
    for name in order:
        cost = by_name[name]

        def rank(shard):
            load = loads[shard]
            heaviest = max(load.values(), default=0.0)
            after = max(load.get(package, 0.0) + seconds for package, seconds in cost.items())
            return (max(heaviest, after), after, totals[shard], shard)

        shard = min(range(count), key=rank)
        for package, seconds in cost.items():
            loads[shard][package] = loads[shard].get(package, 0.0) + seconds
            totals[shard] += seconds
        if shard == index - 1:
            chosen.append(name)
    return sorted(chosen)


def update(paths):
    durations = {}
    for path in paths:
        pending = []
        for line in Path(path).read_text(encoding="utf-8", errors="replace").splitlines():
            line = LOG_PREFIX.sub("", line)
            match = TOP_LEVEL_RESULT.match(line)
            if match:
                pending.append((match.group(1), float(match.group(2))))
                continue
            match = PACKAGE_RESULT.match(line)
            if match:
                for name, seconds in pending:
                    durations[(match.group(1), name)] = seconds
                pending = []
    if not durations:
        sys.exit("日志里没有找到测试耗时")
    rows = [f"{package}\t{name}\t{seconds:.2f}" for (package, name), seconds in sorted(durations.items())]
    header = "# 集成测试实测耗时（秒），由 scripts/integration-shards.py update 从 CI 日志生成。\n"
    DURATIONS.write_text(header + "\n".join(rows) + "\n", encoding="utf-8")
    print(f"写入 {len(rows)} 条耗时", file=sys.stderr)


def main(argv):
    if len(argv) == 4 and argv[1] == "assign":
        index, count = int(argv[2]), int(argv[3])
        if not 1 <= index <= count:
            sys.exit("分片序号必须满足 1 ≤ i ≤ n")
        print("\n".join(assign(index, count, sys.stdin)))
    elif len(argv) >= 3 and argv[1] == "update":
        update(argv[2:])
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main(sys.argv)
