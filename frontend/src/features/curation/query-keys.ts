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
  /** 一张发行在各来源的识别结论（专辑详情的管理员区块）。 */
  matchResults: (generation: number, releaseId: string) => viewerQueryKey(generation, "curation", "match-results", releaseId),
  /** 一张发行在某个插件来源的候选；在 matchResults 之下，识别结论失效时随之失效。 */
  pluginCandidates: (generation: number, releaseId: string, source: string) => viewerQueryKey(generation, "curation", "match-results", releaseId, "plugin-candidates", source),
  /** 识别搁置的专辑，按页。 */
  shelved: (generation: number) => viewerQueryKey(generation, "curation", "shelved"),
  shelvedPage: (generation: number, page: number) => viewerQueryKey(generation, "curation", "shelved", page),
  relaxedCounts: (generation: number) => viewerQueryKey(generation, "curation", "relaxed", "counts"),
  relaxedRelease: (generation: number, releaseId: string) => viewerQueryKey(generation, "curation", "relaxed", "release", releaseId),
  /** 一张发行生效中的修正。 */
  correctionRelease: (generation: number, releaseId: string) => viewerQueryKey(generation, "curation", "corrections", "release", releaseId),
  /** 仍生效的修正总数。 */
  correctionSummary: (generation: number) => viewerQueryKey(generation, "curation", "corrections", "summary"),
  batchPage: (generation: number, page: number) => viewerQueryKey(generation, "curation", "batches", page),
  suppressions: (generation: number) => viewerQueryKey(generation, "curation", "suppressions"),
  suppressionPage: (generation: number, page: number) => viewerQueryKey(generation, "curation", "suppressions", page),
  conversations: (generation: number) => viewerQueryKey(generation, "curation", "conversations"),
  plugins: (generation: number) => viewerQueryKey(generation, "curation", "plugins"),
};

/** 含对话正文的查询（ADR 0005）：现场检查读前端缓存时只给键名与条数。 */
export const curationPrivateQueries: readonly (readonly [string, string])[] = [["curation", "conversations"]];
