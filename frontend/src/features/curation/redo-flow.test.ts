import { describe, expect, it } from "vitest";
import type { RedoRunDTO, RedoStage } from "./api/decoders";
import { redoFlow, redoRowStatus } from "./redo-flow";

const stages: RedoStage[] = ["backup", "reset", "scan", "corrections", "query", "judgement"];
const run = (current: RedoStage, remaining: number | null, patch: Partial<RedoRunDTO> = {}): RedoRunDTO => {
  const index = stages.indexOf(current);
  return {
    id: "00000000-0000-4000-8000-000000000001",
    mode: "redo_settled",
    state: "running",
    stage: current,
    stage_index: index,
    stages: stages.map((name, i) => ({ name, state: i < index ? "done" : i === index ? "running" : "pending", remaining: i === index ? remaining : null })),
    reason: null,
    skipped: [],
    backup_name: null,
    reset: null,
    started_at: "2026-12-04T00:00:00Z",
    finished_at: null,
    ...patch,
  };
};

describe("全库重扫在流程条与全库处理表上的落点", () => {
  it("备份、撤销与扫描落在“扫描”一步，写第几步（共几步）与剩余数", () => {
    expect(redoFlow(run("backup", null))).toMatchObject({ node: "scan", stage: "backup", text: "全库重扫 1/6 · 备份" });
    expect(redoFlow(run("reset", 1234))).toMatchObject({ node: "scan", text: "全库重扫 2/6 · 撤销整理结果 · 剩余 1,234 项", title: "全库重扫 · 撤销整理结果", left: "剩余 1,234 项" });
    // 扫描的剩余没有单位可数，只写步名。
    expect(redoFlow(run("scan", 5))).toMatchObject({ node: "scan", text: "全库重扫 3/6 · 程序扫描" });
  });

  it("修正、查询与判断落在“识别”一步", () => {
    expect(redoFlow(run("query", 40))).toMatchObject({ node: "identify", text: "全库重扫 5/6 · 外部查询 · 剩余 40 张", brief: "全库重扫 · 剩余 40 张" });
    expect(redoFlow(run("corrections", null))).toMatchObject({ node: "identify", left: "", brief: "全库重扫中" });
  });

  it("没在跑或还没开始任何一步时为 null", () => {
    expect(redoFlow(null)).toBeNull();
    expect(redoFlow(run("query", 1, { state: "succeeded" }))).toBeNull();
    const preparing = run("scan", null);
    expect(redoFlow({ ...preparing, stages: preparing.stages.map((stage) => ({ ...stage, state: "pending" as const })) })).toBeNull();
  });

  it("全库处理表只改写正在执行那一步的行", () => {
    const flow = redoFlow(run("judgement", 3));
    expect(redoRowStatus(flow, "judgement")).toBe("全库重扫中 · 剩余 3 项");
    expect(redoRowStatus(flow, "query")).toBeNull();
    expect(redoRowStatus(redoFlow(run("corrections", null)), "corrections")).toBe("全库重扫中");
    expect(redoRowStatus(null, "query")).toBeNull();
  });
});
