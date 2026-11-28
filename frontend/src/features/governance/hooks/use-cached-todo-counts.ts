import { useCachedCount } from "../../../shared/lib/use-cached-count";
import { useViewerScope } from "../../auth";
import type { ArtistCandidatePageDTO, ClaimPageDTO, IssuePageDTO } from "../api/decoders";
import { governanceKeys } from "../query-keys";

const openIssuesOf = (page: IssuePageDTO) => page.summary.open.all;
const claimsOf = (page: ClaimPageDTO) => page.pagination.total;
const candidatesOf = (page: ArtistCandidatePageDTO) => page.pagination.total;
/** 只数待处理的候选：已忽略那一页的查询键里 ignored 为 true。 */
const pendingCandidates = (key: readonly unknown[]) => {
  const filter = key.at(-1);
  return typeof filter === "object" && filter !== null && (filter as { ignored?: unknown }).ignored === false;
};

/**
 * 侧栏待办入口旁的数字：待处理的问题数（问题列表任一页的 summary，不随筛选与分页变化）、待认领的旧版本数与待处理的重复艺人候选数（列表的 total），
 * 都取自本会话已经读到的列表；没有读过时为 null，调用方不显示。
 */
export function useCachedTodoCounts(): { issues: number | null; claims: number | null; artistCandidates: number | null } {
  const { generation } = useViewerScope();
  const issues = useCachedCount(governanceKeys.issues(generation), openIssuesOf);
  const claims = useCachedCount(governanceKeys.claims(generation), claimsOf);
  const artistCandidates = useCachedCount(governanceKeys.artistCandidates(generation), candidatesOf, pendingCandidates);
  return { issues, claims, artistCandidates };
}
