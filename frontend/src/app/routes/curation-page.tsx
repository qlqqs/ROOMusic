import { CorrectionsSection, CurationBatchesSection, CurationConflictsSection, CurationModelSection, CurationProgressSection, CurationSourcesSection, CurationSwitchSection, PluginsSection, RelaxedMatchesSection, SuppressionsSection, useCurationSettings } from "../../features/curation";
import { useViewerScope } from "../../features/auth";
import { useStewardModels } from "../../features/steward";
import { Page } from "../../shared/ui";
import { useReleaseDataRefresh } from "./use-release-refresh";

/**
 * 自动整理（管理员，M7 E1、E2，ADR 0009、0010）：总开关与暂停、后台进度（含五条队列与本地分类）、模型判断（整理用的模型、共用的每日上限、单次最多发送、用量与暂停原因、模型修正）、有冲突的专辑（挑一版）、放宽规则匹配与模型修正的专辑、各外部源与插件（M8）、批次与按批撤销、“不再提出”的标记。
 * 管理员专用，由路由层的 AdminGate 把关。batchPage、markerPage、conflictPage、relaxedPage、relaxedScope 与 correctionPage 来自地址（第 1 页、全部时没有该参数）。撤销与挑选之后由 app 决定刷新哪些数据（目录、歌词等）。
 * 当前管理员就是开启者时，模型的不可用原因链接到他的 Agent 设置；他的审查模型与有效的整理模型相同时提示另选一个（U11）。
 */
export function CurationPage({ batchPage, markerPage, conflictPage, relaxedPage = 1, relaxedScope = "all", correctionPage = 1 }: { batchPage: number; markerPage: number; conflictPage: number; relaxedPage?: number; relaxedScope?: "all" | "version_uncertain"; correctionPage?: number }) {
  const refresh = useReleaseDataRefresh();
  const settings = useCurationSettings();
  const { viewer } = useViewerScope();
  const models = useStewardModels();
  const mine = settings.data?.enabled_by?.id === viewer.id;
  const curationModel = settings.data === undefined ? "" : settings.data.model || (models?.model ?? "");
  const sameReviewModel = mine && models !== undefined && curationModel !== "" && models.reviewModel === curationModel;
  return (
    <Page title="自动整理" description="打开之后，后台把曲库与外部资料对上，自动补封面、歌词与空着的信息；模型依据本地文件名与标签修正扫描的解读，并核对拿不准的署名与合并。每一项都能撤销。">
      <CurationSwitchSection />
      <CurationProgressSection settings={settings.data} refresh={refresh} />
      <CurationModelSection settings={settings.data} mine={mine} sameReviewModel={sameReviewModel} refresh={refresh} />
      <CurationConflictsSection page={conflictPage} refresh={refresh} />
      <RelaxedMatchesSection scope={relaxedScope} page={relaxedPage} />
      <CorrectionsSection page={correctionPage} refresh={refresh} />
      <CurationSourcesSection settings={settings.data} refresh={refresh} />
      <PluginsSection />
      <CurationBatchesSection page={batchPage} refresh={refresh} />
      <SuppressionsSection page={markerPage} />
    </Page>
  );
}
