import { formatCount } from "../../shared/lib/number";
import type { RedoRunDTO, RedoStage } from "./api/decoders";

export const redoStageName: Record<RedoStage, string> = { backup: "备份", reset: "撤销整理结果", scan: "程序扫描", corrections: "模型修正", query: "外部查询", judgement: "模型判断" };
export const redoStageUnit: Record<RedoStage, string> = { backup: "", reset: "项", scan: "", corrections: "个目录", query: "张", judgement: "项" };

/** 流程条上的落点：备份、撤销与扫描在“扫描”一步，修正、查询与判断在“识别”一步。 */
const scanNodeStages: ReadonlySet<RedoStage> = new Set(["backup", "reset", "scan"]);

export type RedoFlow = {
  node: "scan" | "identify";
  stage: RedoStage;
  /** 正在执行的一步还剩多少（带单位）；扫描与备份没有可数的剩余，为空串。 */
  left: string;
  /** 完整的一句（读屏名）：“全库重扫 2/6 · 撤销整理结果 · 剩余 120 项”。 */
  text: string;
  /** 流程条“扫描”一步的第一行：“全库重扫 · 撤销整理结果”；第二行是 left。 */
  title: string;
  /** 流程条“识别”一步在已匹配数下面的一行：“全库重扫 · 剩余 312 张”。 */
  brief: string;
};

/** 进行中的全库重扫正在执行哪一步；没有在跑的为 null。 */
export function redoFlow(run: RedoRunDTO | null | undefined): RedoFlow | null {
  if (run?.state !== "running") return null;
  const current = run.stages.find((stage) => stage.state === "running");
  if (current === undefined) return null;
  const unit = redoStageUnit[current.name];
  const left = current.remaining === null || unit === "" ? "" : `剩余 ${formatCount(current.remaining)} ${unit}`;
  const step = `全库重扫 ${formatCount(run.stage_index + 1)}/${formatCount(run.stages.length)}`;
  return {
    node: scanNodeStages.has(current.name) ? "scan" : "identify",
    stage: current.name,
    left,
    text: [step, redoStageName[current.name], left].filter((part) => part !== "").join(" · "),
    title: `全库重扫 · ${redoStageName[current.name]}`,
    brief: left === "" ? "全库重扫中" : `全库重扫 · ${left}`,
  };
}

/** 全库处理表里正在执行那一步对应的一行，现状改写成重扫进度（其余行照常）。 */
export function redoRowStatus(flow: RedoFlow | null, stage: RedoStage): string | null {
  if (flow === null || flow.stage !== stage) return null;
  return flow.left === "" ? "全库重扫中" : `全库重扫中 · ${flow.left}`;
}
