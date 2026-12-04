import { OperationsView, useReleaseCommands, type CurationFilter } from "../../features/governance";
import { Page } from "../../shared/ui";
import { useReleaseDataRefresh } from "./use-release-refresh";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 操作记录页不跟随归组的变化：撤销之后留在记录页，专辑的新位置由列表里的链接给出。 */
function stayOnPage() {}

/**
 * 操作记录：管理员对专辑的修改、归组调整、默认版本、对艺人的合并、拆开与改名，以及撤销。管理员专用，由路由层的 AdminGate 把关。
 * page、release、group 与 artist 来自地址（页码、只看某个版本、某张专辑或某位艺人的记录）；curation 是自动整理的来源、外部源与批次筛选。目录的操作记录仍在“扫描目录”页，不在这里。
 */
export function OperationsPage({
  page,
  releaseId,
  groupId,
  artistId,
  curation,
}: {
  page: number;
  releaseId: string | undefined;
  groupId: string | undefined;
  artistId?: string | undefined;
  curation?: CurationFilter | undefined;
}) {
  const m = useMessages(routeMessages);
  const refresh = useReleaseDataRefresh();
  const commands = useReleaseCommands({ refresh, onMoved: stayOnPage });
  return (
    <Page title={m.operations} description={m.operationsDescription}>
      <OperationsView page={page} releaseId={releaseId} groupId={groupId} artistId={artistId} curation={curation} commands={commands} />
    </Page>
  );
}
