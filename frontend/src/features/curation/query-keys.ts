import { viewerQueryKey } from "../auth";

export const curationKeys = {
  all: (generation: number) => viewerQueryKey(generation, "curation"),
  settings: (generation: number) => viewerQueryKey(generation, "curation", "settings"),
  sources: (generation: number) => viewerQueryKey(generation, "curation", "sources"),
  /** 各能力的外部来源先后。 */
  sourceOrder: (generation: number) => viewerQueryKey(generation, "curation", "source-order"),
  progress: (generation: number) => viewerQueryKey(generation, "curation", "progress"),
  redoPreview: (generation: number) => viewerQueryKey(generation, "curation", "redo-preview"),
  /** “整理艺人”全量队列的状态。 */
  artistWebQueue: (generation: number) => viewerQueryKey(generation, "curation", "artist-web-queue"),
  descriptionModelQueue: (generation: number) => viewerQueryKey(generation, "curation", "description-model-queue"),
  /** 有冲突的专辑（外部匹配页），按类别与页。 */
  conflicts: (generation: number) => viewerQueryKey(generation, "curation", "conflicts"),
  conflictPage: (generation: number, state: string, category: string, page: number) => viewerQueryKey(generation, "curation", "conflicts", state, category, page),
  /** 未匹配的专辑（外部匹配页），按状态与页。 */
  unmatched: (generation: number) => viewerQueryKey(generation, "curation", "unmatched"),
  unmatchedPage: (generation: number, state: string, page: number) => viewerQueryKey(generation, "curation", "unmatched", state, page),
  /** 一张发行在各来源的识别结论（专辑详情的管理员区块）。 */
  matchResults: (generation: number, releaseId: string) => viewerQueryKey(generation, "curation", "match-results", releaseId),
  classifications: (generation: number) => viewerQueryKey(generation, "curation", "classifications"),
  /** 放宽规则匹配的计数与分页列表（外部匹配页）。 */
  relaxed: (generation: number) => viewerQueryKey(generation, "curation", "relaxed"),
  relaxedCounts: (generation: number) => viewerQueryKey(generation, "curation", "relaxed", "counts"),
  relaxedPage: (generation: number, scope: string, page: number) => viewerQueryKey(generation, "curation", "relaxed", scope, page),
  /** 模型修正过的发行（外部匹配页），按生效状态与页。 */
  corrections: (generation: number) => viewerQueryKey(generation, "curation", "corrections"),
  correctionPage: (generation: number, state: string, page: number) => viewerQueryKey(generation, "curation", "corrections", state, page),
  /** 仍生效的修正总数；在 corrections 之下，撤销后随之失效。 */
  correctionSummary: (generation: number) => viewerQueryKey(generation, "curation", "corrections", "summary"),
  evidenceCount: (generation: number, provider: string) => viewerQueryKey(generation, "curation", "evidence-count", provider),
  batches: (generation: number) => viewerQueryKey(generation, "curation", "batches"),
  batchPage: (generation: number, page: number) => viewerQueryKey(generation, "curation", "batches", page),
  suppressions: (generation: number) => viewerQueryKey(generation, "curation", "suppressions"),
  suppressionPage: (generation: number, page: number) => viewerQueryKey(generation, "curation", "suppressions", page),
  exceptions: (generation: number) => viewerQueryKey(generation, "curation", "exceptions"),
  exceptionPage: (generation: number, page: number) => viewerQueryKey(generation, "curation", "exceptions", page),
  conversations: (generation: number) => viewerQueryKey(generation, "curation", "conversations"),
  plugins: (generation: number) => viewerQueryKey(generation, "curation", "plugins"),
};

/** 含对话正文的查询（ADR 0005）：现场检查读前端缓存时只给键名与条数。 */
export const curationPrivateQueries: readonly (readonly [string, string])[] = [["curation", "conversations"]];
