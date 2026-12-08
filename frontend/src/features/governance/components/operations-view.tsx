import { Link, useNavigate } from "@tanstack/react-router";
import { History, Wand } from "lucide-react";
import { useId, useRef } from "react";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { EmptyState, LinkSegments, Pagination, QueryContent, Skeleton } from "../../../shared/ui";
import type { OperationPageDTO } from "../api/decoders";
import { sourceName } from "../change-summary";
import { type CurationFilter, OPERATION_PAGE_SIZE, useOperations } from "../hooks/use-operations";
import type { ReleaseCommands } from "../hooks/use-release-commands";
import { useRevertFlow } from "../hooks/use-revert-flow";
import { OperationList } from "./operation-list";
import { ReleaseCommandNotice } from "./release-command-notice";
import { RevertOperationDialog } from "./revert-operation-dialog";
import styles from "./operations-view.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type OperationsViewProps = {
  /** URL 里的页码，从 1 起。 */
  page: number;
  /** 只看这个版本的记录（URL 的 release）；undefined 是不按版本筛选。 */
  releaseId: string | undefined;
  /** 看这张专辑的记录（URL 的 group，默认版本的设定等专辑级记录）；与 releaseId 同时给出时取并集；undefined 是不按专辑筛选。 */
  groupId: string | undefined;
  /** 看这位艺人的记录（URL 的 artist，M5 ⑤）；与上面两项同时给出时取并集；undefined 是不按艺人筛选。 */
  artistId?: string | undefined;
  /** 自动整理的筛选（URL 的 source、provider、batch）：与目标筛选之间是“并且”。 */
  curation?: CurationFilter | undefined;
  /** 撤销的命令：由 app 创建（刷新什么、要不要跟随导航由 app 决定）。 */
  commands: ReleaseCommands;
};

/**
 * 筛选时说明在看谁的记录：只按版本筛选时标题取自已加载记录里这个版本现在的标题，没有记录时只说“这个版本”；
 * 按专辑筛选（专辑详情的“全部记录”同时带版本与专辑）说明是这个版本和这张专辑的记录。
 */
function FilterNote({
  releaseId,
  groupId,
  artistId,
  curation,
  data,
}: {
  releaseId: string | undefined;
  groupId: string | undefined;
  artistId: string | undefined;
  curation: CurationFilter | undefined;
  data: OperationPageDTO | undefined;
}) {
  const m = useMessages(governanceMessages);
  const target = releaseId !== undefined || groupId !== undefined || artistId !== undefined;
  const title = data?.items.find((item) => item.release !== null)?.release?.title;
  const artistName = data?.items.find((item) => item.artist?.id === artistId)?.artist?.name;
  const subject =
    artistId !== undefined && releaseId === undefined && groupId === undefined
      ? artistName === undefined
        ? m.ovThisArtist
        : m.quoted(artistName)
      : groupId === undefined
        ? title === undefined
          ? m.ovThisRelease
          : m.work(title)
        : releaseId === undefined
          ? m.ovThisAlbum
          : m.ovReleaseAndAlbum;
  const automatic = curationText(curation);
  const text = target && automatic !== null ? m.ovFilterBoth(subject, automatic) : target ? m.ovFilterSubject(subject) : m.ovFilterAuto(automatic ?? "");
  return (
    <p className={styles.filter}>
      <span>{text}</span>
      <Link to="/settings/operations" search={{}}>
        {m.ovViewAll}
      </Link>
    </p>
  );
}

/** 自动整理筛选的说明：这一批、来自某个源，或全部自动整理；没有筛选时为 null。 */
function curationText(curation: CurationFilter | undefined): string | null {
  const m = messagesFor(governanceMessages);
  if (curation === undefined) return null;
  const provider = curation.provider === undefined ? null : sourceName(curation.provider);
  if (curation.batchId !== undefined || provider !== null) return m.ovCuration(curation.batchId !== undefined, provider);
  return curation.source === "curation" ? m.ovCuration(false, null) : null;
}

/**
 * “全部｜自动整理”：写进地址的 source=curation。选“全部”清掉自动整理的三项筛选（来源、外部源、批次），保留按版本、专辑、艺人的筛选；
 * 带外部源或批次时“自动整理”为选中。切换回到第 1 页。
 */
function SourceFilter({ automatic }: { automatic: boolean }) {
  const m = useMessages(governanceMessages);
  const items = [
    { key: "all", label: m.ovFilterAll, current: !automatic, accessibleName: m.ovFilterAll },
    { key: "curation", label: m.curation, icon: <Wand size={14} />, current: automatic, accessibleName: m.curation },
  ];
  return (
    <LinkSegments
      label={m.ovFilter}
      variant="segments"
      items={items}
      renderLink={(item, props) => (
        <Link
          to="/settings/operations"
          search={(previous) => ({
            ...previous,
            page: undefined,
            source: item.key === "curation" ? "curation" : undefined,
            provider: item.key === "curation" ? previous.provider : undefined,
            batch: item.key === "curation" ? previous.batch : undefined,
          })}
          {...props}
        />
      )}
    />
  );
}

/**
 * 操作记录页的内容（管理员）：管理员对专辑的修改、归组调整、默认版本、对艺人的合并、拆开与改名，以及撤销，最新的在前，可以按版本、专辑与艺人筛选，可撤销的有“撤销”。
 * 页码来自 URL：页码超出末页时用替换历史的方式改到末页（没有数据时回到第 1 页）。
 * 撤销之后记录与“能不能撤销”都来自服务器的最新状态：命令让 governance 的查询失效，列表随之刷新。
 */
export function OperationsView({ page, releaseId, groupId, artistId, curation, commands }: OperationsViewProps) {
  const m = useMessages(governanceMessages);
  const operations = useOperations({ releaseId, groupId, artistId, curation, page, pageSize: OPERATION_PAGE_SIZE });
  const automatic = curationText(curation) !== null;
  const targeted = releaseId !== undefined || groupId !== undefined || artistId !== undefined;
  const filtered = targeted || automatic;
  const navigate = useNavigate();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const headingId = useId();
  const revert = useRevertFlow(commands, headingRef);

  const pagination = operations.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !operations.isPlaceholderData,
    onOutOfRange: (lastPage) =>
      void navigate({ to: "/settings/operations", search: (previous) => ({ ...previous, page: lastPage > 1 ? lastPage : undefined }), replace: true }),
  });

  const title = !filtered ? m.ovAll : !targeted ? m.ovCurationRecords : artistId !== undefined && releaseId === undefined && groupId === undefined ? m.ovArtistRecords : groupId === undefined ? m.ovReleaseRecords : releaseId === undefined ? m.ovAlbumRecords : m.ovBothRecords;
  // 有记录时总条数与分页放在列表下方。
  const listed = operations.data !== undefined && !outOfRange && operations.data.pagination.total > 0 ? operations.data : null;
  return (
    <>
      {filtered ? <FilterNote releaseId={releaseId} groupId={groupId} artistId={artistId} curation={curation} data={operations.data} /> : null}
      <ReleaseCommandNotice state={commands.state} releaseId={null} hideFailure={revert.target !== null} onRetry={() => commands.retry()} />
      <section className={styles.section} aria-labelledby={headingId}>
        <div className={styles.heading}>
          <h2 id={headingId} ref={headingRef} tabIndex={-1}>
            {title}
          </h2>
          <SourceFilter automatic={automatic} />
        </div>
        <QueryContent query={operations} loading={<Skeleton label={m.ovLoading} lines={4} />}>
          {(data) =>
            outOfRange ? (
              <Skeleton label={m.ovLoading} lines={4} />
            ) : data.pagination.total === 0 ? (
              <EmptyState
                compact
                icon={<History />}
                title={!filtered ? m.ovEmpty : !targeted ? m.ovEmptyCuration : groupId === undefined ? m.ovEmptyRelease : m.ovEmptyFiltered}
              >
                {filtered ? undefined : m.ovEmptyHint}
              </EmptyState>
            ) : (
              <div aria-busy={operations.isPlaceholderData}>
                <OperationList caption={m.ovCaption} items={data.items} onRevert={revert.open} />
              </div>
            )
          }
        </QueryContent>
        {listed ? (
          <div aria-busy={operations.isPlaceholderData} className={styles.footer}>
            <p className={styles.note}>{m.ovTotal(formatCount(listed.pagination.total))}</p>
            <Pagination
              label={m.ovPagination}
              align="end"
              page={listed.pagination.page}
              pageCount={pageCountOf(listed.pagination.total, listed.pagination.page_size)}
              renderLink={(target, props) => (
                <Link activeOptions={{ exact: true }} to="/settings/operations" search={(previous) => ({ ...previous, page: target > 1 ? target : undefined })} {...props} />
              )}
            />
          </div>
        ) : null}
      </section>
      <RevertOperationDialog item={revert.target} commands={commands} onClose={revert.close} />
    </>
  );
}
