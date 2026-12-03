import { MatchesView, type MatchesSearch } from "../../features/curation";
import { Page } from "../../shared/ui";
import { useReleaseDataRefresh } from "./use-release-refresh";

/**
 * 外部匹配（管理员）：自动整理对外部资料的结果——分不出版本、等管理员选的专辑，放宽规则认到的专辑，模型依据本地文字做的修正。
 * 管理员专用，由路由层的 AdminGate 把关。标签页、选中的专辑与各标签页的筛选都来自地址；选定与撤销之后专辑列表与详情一起刷新。
 */
export function MatchesPage({ search }: { search: MatchesSearch }) {
  const refresh = useReleaseDataRefresh();
  return (
    <Page title="外部匹配" description="自动整理与外部信息的匹配结果；需要你决定的项目在第一页。">
      <MatchesView search={search} refresh={refresh} />
    </Page>
  );
}
