import { Link } from "@tanstack/react-router";
import { CurationBatchesSection, CurationFlowSteps, CurationModelSection, CurationProcessRows, CurationProgressSection, CurationSourcesSection, CurationSwitchSection, RedoRunRow, SourceOrderSection, SuppressionsSection, useCurationSettings, useRedoFlow } from "../../features/curation";
import { useViewerScope } from "../../features/auth";
import { LibraryFlowSteps, RootOperationsSection, RootSection, ScanHistorySection, ScanRows, ScanScheduleControl, UploadTab } from "../../features/library";
import { useStewardModels } from "../../features/steward";
import { FlowSteps, LinkSegments, Page, ProcessTable, SettingsGroup, type LinkSegment } from "../../shared/ui";
import { useReleaseDataRefresh } from "./use-release-refresh";
import { useRemovedContentRefresh } from "./use-removed-content-refresh";
import styles from "./library-page.module.css";
import { messagesFor, useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 曲库的标签页（目录与扫描是默认的，不写进地址）与“记录”里的分段（扫描记录是默认的）；upload_page 是最近上传的页码。 */
export type LibrarySearch = {
  tab?: "upload" | "curation" | "sources" | "records" | undefined;
  log?: "roots" | "batches" | "markers" | undefined;
  scan_page?: number | undefined;
  batch_page?: number | undefined;
  marker_page?: number | undefined;
  upload_page?: number | undefined;
};

const tabs = [
  { key: "dirs", get label() { return messagesFor(routeMessages).tabDirs; } },
  { key: "upload", get label() { return messagesFor(routeMessages).tabUpload; } },
  { key: "curation", get label() { return messagesFor(routeMessages).tabCuration; } },
  { key: "sources", get label() { return messagesFor(routeMessages).tabSources; } },
  { key: "records", get label() { return messagesFor(routeMessages).tabRecords; } },
] as const;

const logs = [
  { key: "scans", get label() { return messagesFor(routeMessages).recordScans; } },
  { key: "roots", get label() { return messagesFor(routeMessages).recordRoots; } },
  { key: "batches", get label() { return messagesFor(routeMessages).recordBatches; } },
  { key: "markers", get label() { return messagesFor(routeMessages).recordMarkers; } },
] as const;

type TabKey = (typeof tabs)[number]["key"];
type LogKey = (typeof logs)[number]["key"];

/**
 * “全库处理”：整个曲库范围的手动处理集中在这一张卡片，一张四列对齐的处理表（图标、名称、现状、操作），按整理链的实际顺序排：
 * 程序扫描（扫描改动、全部重新扫描），自动整理的模型修正、外部查询与模型判断（各有全部重做），全库重扫（从头依次重跑整条链），
 * 最后是每天自动扫描这项设置。按钮的作用写在悬停提示里。其他标签只显示状态；单张专辑的重新查询与逐项的重试留在各自的位置。
 * 全库重扫在备份或撤销时，程序扫描一行跟着轮询，扫描一开始就显示进度。
 */
function ProcessingSection() {
  const m = useMessages(routeMessages);
  const settings = useCurationSettings();
  const redo = useRedoFlow(settings.data);
  return (
    <SettingsGroup title={m.fullLibraryProcessing}>
      <ProcessTable label={m.fullLibraryProcessing}>
        <ScanRows expectScan={redo !== null && (redo.stage === "backup" || redo.stage === "reset")} />
        <CurationProcessRows />
        <RedoRunRow />
        <ScanScheduleControl />
      </ProcessTable>
    </SettingsGroup>
  );
}

/** 自动整理一页：总开关与暂停、进度、模型判断（整理用的模型、上限、模型修正的入口）。 */
function CurationTab() {
  const refresh = useReleaseDataRefresh();
  const settings = useCurationSettings();
  const { viewer } = useViewerScope();
  const models = useStewardModels();
  const mine = settings.data?.enabled_by?.id === viewer.id;
  const curationModel = settings.data === undefined ? "" : settings.data.model || (models?.model ?? "");
  const sameReviewModel = mine && models !== undefined && curationModel !== "" && models.reviewModel === curationModel;
  return (
    <>
      <CurationSwitchSection />
      <CurationProgressSection settings={settings.data} refresh={refresh} />
      <CurationModelSection settings={settings.data} mine={mine} sameReviewModel={sameReviewModel} />
    </>
  );
}

function SourcesTab() {
  const refresh = useReleaseDataRefresh();
  const settings = useCurationSettings();
  return (
    <>
      <CurationSourcesSection settings={settings.data} refresh={refresh} />
      <SourceOrderSection />
    </>
  );
}

function RecordsTab({ search }: { search: LibrarySearch }) {
  const m = useMessages(routeMessages);
  const refresh = useReleaseDataRefresh();
  const log: LogKey = search.log ?? "scans";
  const items: LinkSegment[] = logs.map((item) => ({ key: item.key, label: item.label, current: log === item.key, accessibleName: item.label }));
  return (
    <>
      <div className={styles.logs}>
        <LinkSegments
          label={m.tabRecords}
          variant="segments"
          items={items}
          renderLink={(item, props) => <Link to="/settings/library" search={{ tab: "records", log: item.key === "scans" ? undefined : (item.key as Exclude<LogKey, "scans">) }} activeOptions={{ explicitUndefined: true }} {...props} />}
        />
      </div>
      {log === "scans" ? <ScanHistorySection page={search.scan_page ?? 1} /> : null}
      {log === "roots" ? <RootOperationsSection /> : null}
      {log === "batches" ? <CurationBatchesSection page={search.batch_page ?? 1} refresh={refresh} /> : null}
      {log === "markers" ? <SuppressionsSection page={search.marker_page ?? 1} /> : null}
    </>
  );
}

/**
 * 曲库（管理员）：从目录读取音乐，并自动匹配外部信息。顶部的流程条写每一步的现状（目录、扫描、识别、补全、等你决定），点一下去对应的标签页或外部匹配；
 * 五个标签页写进地址（tab）：目录与扫描、上传、自动整理、外部来源、记录（扫描、目录操作、整理批次与“不再提出”四段，log）。
 * 管理员专用，由路由层的 AdminGate 把关。各分区组件沿用原来的，只是按标签页重新组合。
 */
export function LibraryPage({ search }: { search: LibrarySearch }) {
  const m = useMessages(routeMessages);
  const settings = useCurationSettings();
  const redo = useRedoFlow(settings.data);
  const refreshRemoved = useRemovedContentRefresh();
  const tab: TabKey = search.tab ?? "dirs";
  const items: LinkSegment[] = tabs.map((item) => ({ key: item.key, label: item.label, current: tab === item.key, accessibleName: item.label }));
  return (
    <Page title={m.library} description={m.libraryDescription}>
      <FlowSteps label={m.libraryFlow}>
        <LibraryFlowSteps redo={redo?.node === "scan" ? redo : null} />
        <CurationFlowSteps settings={settings.data} />
      </FlowSteps>
      <LinkSegments
        label={m.library}
        variant="tabs"
        items={items}
        renderLink={(item, props) => <Link to="/settings/library" search={{ tab: item.key === "dirs" ? undefined : (item.key as Exclude<TabKey, "dirs">) }} activeOptions={{ explicitUndefined: true }} {...props} />}
      />
      <div className={styles.pane}>
        {tab === "dirs" ? (
          <>
            <RootSection onContentRemoved={() => void refreshRemoved()} />
            <ProcessingSection />
          </>
        ) : null}
        {tab === "upload" ? <UploadTab page={search.upload_page ?? 1} /> : null}
        {tab === "curation" ? <CurationTab /> : null}
        {tab === "sources" ? <SourcesTab /> : null}
        {tab === "records" ? <RecordsTab search={search} /> : null}
      </div>
    </Page>
  );
}
