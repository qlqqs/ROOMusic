import { Link } from "@tanstack/react-router";
import { EqualApproximately, PenLine, SearchX, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { LinkSegments, type LinkSegment } from "../../../shared/ui";
import { useCachedConflictCount } from "../hooks/use-cached-conflict-count";
import { useCurationUnmatched } from "../hooks/use-match-decisions";
import { useCurationProgress } from "../hooks/use-curation";
import { useRelaxedMatchCounts } from "../hooks/use-relaxed-matches";
import type { MatchesSearch, MatchesTab } from "../matches-search";
import { ConflictsView } from "./conflicts-view";
import { CorrectionsView } from "./corrections-view";
import { RelaxedView } from "./relaxed-view";
import { UnmatchedView } from "./unmatched-view";

const tabs: readonly { key: MatchesTab; label: string; icon: ReactNode }[] = [
  { key: "conflicts", label: "有冲突", icon: <TriangleAlert size={15} /> },
  { key: "unmatched", label: "未匹配", icon: <SearchX size={15} /> },
  { key: "relaxed", label: "放宽匹配", icon: <EqualApproximately size={15} /> },
  { key: "corrections", label: "模型修正", icon: <PenLine size={15} /> },
];

/**
 * “外部匹配”页的内容（管理员）：自动整理对外部资料的结果，四个标签页写进地址（tab）。有冲突与未匹配是要处理的队列，排在前面；
 * 放宽匹配与模型修正是可以复核、撤销的结果。标签上的数字：有冲突取本会话读到的冲突列表（还没读过时取进度里的冲突数），未匹配取未匹配列表第一页的待处理数，
 * 放宽匹配取计数接口，模型修正取进度里仍生效的张数。
 * 换标签时清掉其他标签页的参数（选中的专辑、类别、页码、范围、状态）。
 */
export function MatchesView({ search, refresh }: { search: MatchesSearch; refresh: () => void }) {
  const tab: MatchesTab = search.tab ?? "conflicts";
  const conflicts = useCachedConflictCount();
  const relaxed = useRelaxedMatchCounts();
  const progress = useCurationProgress();
  const unmatched = useCurationUnmatched(1);
  const counts: Record<MatchesTab, number | undefined> = {
    conflicts: conflicts ?? progress.data?.releases.conflict,
    unmatched: unmatched.data?.summary.total,
    relaxed: relaxed.data?.all,
    corrections: progress.data?.correction.corrected_releases,
  };
  const items: LinkSegment[] = tabs.map((item) => {
    const count = counts[item.key] === undefined ? null : formatCount(counts[item.key] ?? 0);
    return { key: item.key, label: item.label, icon: item.icon, count, current: tab === item.key, accessibleName: count === null ? item.label : `${item.label}，${count} 张` };
  });
  return (
    <>
      <LinkSegments
        label="外部匹配"
        variant="tabs"
        items={items}
        renderLink={(item, props) => <Link to="/matches" search={{ tab: item.key === "conflicts" ? undefined : (item.key as "unmatched" | "relaxed" | "corrections") }} activeOptions={{ explicitUndefined: true }} {...props} />}
      />
      {tab === "conflicts" ? (
        <ConflictsView search={search} refresh={refresh} />
      ) : tab === "unmatched" ? (
        <UnmatchedView search={search} refresh={refresh} />
      ) : tab === "relaxed" ? (
        <RelaxedView scope={search.scope ?? "all"} page={search.page ?? 1} refresh={refresh} />
      ) : (
        <CorrectionsView state={search.state === "inactive" ? "inactive" : "active"} page={search.page ?? 1} refresh={refresh} />
      )}
    </>
  );
}
