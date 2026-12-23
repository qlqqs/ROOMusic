import type { MediaLang } from "../../shared/api/media-text";
import { viewerQueryKey } from "../auth";

// 查询键以会话代次开头（见 auth 的 viewerQueryKey）；组件与 hook 不手写查询键。
export const governanceKeys = {
  /** governance 的全部查询：修改后整体失效。 */
  all: (generation: number) => viewerQueryKey(generation, "governance"),
  /** 一个发行的修正状态（编辑发行信息的基线）。 */
  corrections: (generation: number, releaseId: string) => viewerQueryKey(generation, "governance", "corrections", releaseId),
  trackCorrections: (generation: number, trackId: string) => viewerQueryKey(generation, "governance", "track-corrections", trackId),
  /** 操作记录的一页：发行与专辑筛选、页码与页大小都在键里。 */
  operationGroups: (generation: number, releaseId: string, groupId: string) => viewerQueryKey(generation, "governance", "operations", "groups", { releaseId, groupId }),
  operationPage: (
    generation: number,
    filter: { releaseId: string | null; groupId: string | null; artistId: string | null; source?: string | null; provider?: string | null; batchId?: string | null; page: number; pageSize: number },
  ) =>
    viewerQueryKey(generation, "governance", "operations", filter),
  /** 一个版本某种语言当前的那份介绍（编辑时切换语言用）；版本号在键里，保存或标记之后读新的。 */
  releaseDescription: (generation: number, releaseId: string, lang: MediaLang, revision: number) =>
    viewerQueryKey(generation, "governance", "release-description", releaseId, { lang, revision }),
  /** 一个版本的图片附件与当前手动封面（更换封面用）；在 all 前缀下，任何治理之后随之失效。 */
  releaseAttachments: (generation: number, releaseId: string) => viewerQueryKey(generation, "governance", "release-attachments", releaseId),
  /** 一个版本的问题（依据令牌、核对状态）。 */
  releaseIssues: (generation: number, releaseId: string) => viewerQueryKey(generation, "governance", "release-issues", releaseId),
  /** 一个待认领的旧版本的详情（修改明细与推荐）。 */
  claim: (generation: number, releaseId: string) => viewerQueryKey(generation, "governance", "claim", releaseId),
  /** 认领的预览：新版本与旧版本都在键里；在 all 前缀下，认领、撤销与别的修改之后随 governance 一起失效，页面重新读到最新的预览与令牌。 */
  claimPreview: (generation: number, releaseId: string, sourceId: string) => viewerQueryKey(generation, "governance", "claim-preview", releaseId, sourceId),
  /** 发行整张并入的预览：目标与来源都在键里；在 all 前缀下，任何治理之后随之失效。 */
  mergePreview: (generation: number, releaseId: string, sourceId: string) => viewerQueryKey(generation, "governance", "merge-preview", releaseId, sourceId),
  /** 之前并入这位艺人的旧身份（拆开对话框的“拆回”）。在 all 前缀下，任何治理之后随之失效。 */
  artistMergedSources: (generation: number, artistId: string) => viewerQueryKey(generation, "governance", "artist-merged-sources", artistId),
  /** 拆开的预览：艺人、范围都在键里；在 all 前缀下，任何治理之后随之失效。 */
  artistSplitPreview: (generation: number, artistId: string, scope: unknown) => viewerQueryKey(generation, "governance", "artist-split-preview", artistId, scope),
  /** 专辑详情里的“可能接替了……”提示。 */
  claimHints: (generation: number, releaseId: string) => viewerQueryKey(generation, "governance", "claim-hints", releaseId),
};
