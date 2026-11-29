#!/usr/bin/env python3
"""验证集成测试按耗时分片：每个测试只落在一片，重的同包测试分散到不同片，耗时表能从 CI 日志生成。"""

import importlib.util
from pathlib import Path
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / "integration-shards.py"
SPEC = importlib.util.spec_from_file_location("integration_shards", SCRIPT)
shards = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(shards)

APP = "example.com/backend/internal/app"
CATALOG = "example.com/backend/internal/catalog"


def listing(packages):
    lines = []
    for package, names in packages:
        lines.extend(names)
        lines.append(f"ok  \t{package}\t0.01s")
    return lines


class IntegrationShardsTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="roomusic-shards-")
        self.addCleanup(temporary.cleanup)
        original = shards.DURATIONS
        self.addCleanup(setattr, shards, "DURATIONS", original)
        shards.DURATIONS = Path(temporary.name) / "durations.tsv"
        self.log = Path(temporary.name) / "ci.log"

    def write_durations(self, rows):
        shards.DURATIONS.write_text(
            "# 测试用耗时表\n" + "".join(f"{package}\t{name}\t{seconds}\n" for package, name, seconds in rows),
            encoding="utf-8")

    def test_every_test_lands_in_exactly_one_shard(self):
        lines = listing([
            (APP, [f"TestApp{i}" for i in range(23)] + ["TestShared"]),
            (CATALOG, [f"TestCatalog{i}" for i in range(11)] + ["TestShared"]),
            ("example.com/backend/internal/empty", []),
        ])
        self.write_durations([(APP, "TestApp3", 500), (CATALOG, "TestCatalog1", 90)])
        picked = [shards.assign(i, 4, lines) for i in range(1, 5)]
        names = [name for shard in picked for name in shard]
        self.assertEqual(len(names), len(set(names)))
        self.assertEqual(set(names), {f"TestApp{i}" for i in range(23)} | {f"TestCatalog{i}" for i in range(11)} | {"TestShared"})
        # 每一片各自计算，结果必须一致。
        self.assertEqual(picked, [shards.assign(i, 4, lines) for i in range(1, 5)])

    def test_heavy_tests_of_one_package_go_to_different_shards(self):
        heavy = ["TestMetrics", "TestPerformance", "TestSamples"]
        lines = listing([(APP, heavy + [f"TestQuick{i}" for i in range(30)])])
        self.write_durations([(APP, "TestMetrics", 740), (APP, "TestPerformance", 300), (APP, "TestSamples", 140)])
        for index in range(1, 4):
            self.assertEqual(len(set(heavy) & set(shards.assign(index, 3, lines))), 1)

    def test_update_reads_top_level_results_from_ci_log(self):
        self.log.write_text("\n".join([
            "PostgreSQL integration (1/5)\tRun tests\t2026-11-29T07:00:00.0000000Z === RUN   TestMetrics",
            "PostgreSQL integration (1/5)\tRun tests\t2026-11-29T07:12:00.0000000Z --- PASS: TestMetrics (740.61s)",
            "PostgreSQL integration (1/5)\tRun tests\t2026-11-29T07:12:00.0000000Z     --- PASS: TestMetrics/sample (1.00s)",
            "PostgreSQL integration (1/5)\tRun tests\t2026-11-29T07:12:01.0000000Z --- SKIP: TestExplain (0.00s)",
            f"PostgreSQL integration (1/5)\tRun tests\t2026-11-29T07:12:02.0000000Z ok  \t{APP}\t741.000s",
            "PostgreSQL integration (2/5)\tRun tests\t2026-11-29T07:00:03.0000000Z --- FAIL: TestCatalog (2.50s)",
            f"PostgreSQL integration (2/5)\tRun tests\t2026-11-29T07:00:04.0000000Z FAIL\t{CATALOG}\t3.000s",
        ]) + "\n", encoding="utf-8")
        shards.update([self.log])
        self.assertEqual(shards.read_durations(), {
            (APP, "TestMetrics"): 740.61,
            (APP, "TestExplain"): 0.0,
            (CATALOG, "TestCatalog"): 2.5,
        })


if __name__ == "__main__":
    unittest.main()
