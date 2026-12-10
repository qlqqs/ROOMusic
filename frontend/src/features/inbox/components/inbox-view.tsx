import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowLeft, ArrowRight, Bug, CircleCheck, MousePointerClick } from "lucide-react";
import { type ReactNode, useEffect, useRef } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { useContainerWide } from "../../../shared/lib/use-container-wide";
import { nextPending, useQueueKeys } from "../../../shared/lib/use-queue-keys";
import { useStickyItems } from "../../../shared/lib/use-sticky-items";
import { Button, DetailPlaceholder, type LinkSegment, LinkSegments, Pagination, QueryContent, queueRowClassName, QueueRowContent, Skeleton, VisuallyHidden } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { albumArtistOf, Cover } from "../../catalog";
import { ArtistCommandNotice, type ArtistCommands, ReleaseCommandNotice, type ReleaseCommands, releaseUndoIntent } from "../../governance";
import { handoffPrompts, ReportIcon, StewardHandoffButton } from "../../steward";
import { DONE_CATEGORIES, type DoneCategory, type InboxItemDTO, type InboxPageDTO, OPEN_CATEGORIES, type OpenCategory } from "../api/decoders";
import { useInbox } from "../hooks/use-inbox";
import type { InboxSearch } from "../inbox-search";
import { ArtistPane, artistTitleOf } from "./artist-pane";
import { ClaimPane } from "./claim-pane";
import { doneCategoryIcons, doneCategoryLabels, doneMarksOf, openCategoryIcons, openCategoryLabels, openMarksOf } from "./inbox-marks";
import { ReleasePane } from "./release-pane";
import { ReportPane } from "./report-pane";
import { CurationBulkMenu } from "../../curation";
import styles from "./inbox-view.module.css";
import { messagesFor, punct, useMessages } from "../../../shared/i18n";
import { inboxMessages } from "../messages";

/** 两栏的最小容器宽度：列表加详情的合理宽度；更窄时先列表、后详情。 */
const TWO_COLUMN_MIN_WIDTH = 900;

type InboxViewProps = {
  search: InboxSearch;
  /** 发行上的核对、编辑、认领与撤销：由 app 创建（刷新什么由 app 决定）。 */
  releaseCommands: ReleaseCommands;
  /** 艺人候选的合并、忽略与恢复。 */
  artistCommands: ArtistCommands;
  /** 外部来源的选定、忽略与重新查询之后刷新专辑数据。 */
  refresh: () => Promise<unknown>;
};

const keyOf = (item: InboxItemDTO) => item.key;

/** 列表行的标题与副标题。 */
function rowText(item: InboxItemDTO): { title: string; meta: string } {
  switch (item.kind) {
    case "release":
      return { title: item.release.title, meta: [item.edition, albumArtistOf(item.release)].filter((part) => part !== null && part !== "").join(" · ") };
    case "claim":
      return { title: item.claim.release.title, meta: [item.claim.release.edition, item.claim.release.artist].filter((part) => part !== null && part !== "").join(" · ") };
    case "artist":
      return artistTitleOf(item.artist);
    case "report": {
      const m = messagesFor(inboxMessages);
      const verdict = item.report.verdict === "bug" ? m.verdictBug : item.report.verdict === "environment" ? m.verdictEnvironment : m.verdictUndetermined;
      return { title: item.report.report?.title ?? m.catReport, meta: `${verdict} · ${formatDateTime(item.report.created_at)}` };
    }
  }
}

/** 艺人候选的头像：两位（或一位）艺人名字的首字。 */
function Faces({ names }: { names: readonly string[] }) {
  return (
    <span className={styles.faces} data-count={names.length}>
      {names.slice(0, 2).map((name, index) => (
        <span key={`${index}:${name}`} className={styles.face} data-index={index}>
          {[...name.trim()][0] ?? "?"}
        </span>
      ))}
    </span>
  );
}

function RowCover({ item }: { item: InboxItemDTO }) {
  if (item.kind === "release") return <Cover artwork={item.release.artwork} title={item.release.title} variant="thumb" size={40} />;
  if (item.kind === "claim") return <Cover artwork={null} title={item.claim.release.title} variant="thumb" size={40} />;
  if (item.kind === "report") {
    // 列表里查不出的也用虫子（灰色），与“报告”分类的图标一致；卡片标题仍用问号区分结论。
    const undetermined = (item.report.verdict ?? "undetermined") === "undetermined";
    return (
      <span className={styles.reportIcon} data-verdict={item.report.verdict ?? undefined}>
        {undetermined ? <Bug size={20} aria-hidden="true" /> : <ReportIcon report={item.report} size={20} />}
      </span>
    );
  }
  return <Faces names={artistTitleOf(item.artist).names} />;
}

type Entry = { item: InboxItemDTO; done: boolean };

function InboxList({ entries, view, selected }: { entries: readonly Entry[]; view: "open" | "done"; selected: string | undefined }) {
  const m = useMessages(inboxMessages);
  const { viewer } = useViewerScope();
  return (
    <ul className={styles.list}>
      {entries.map(({ item, done }) => {
        const { title, meta } = rowText(item);
        const marks = view === "done" ? doneMarksOf(item.done ?? [], viewer.id) : openMarksOf(item);
        const state = done ? m.handled : marks.text;
        return (
          <li key={item.key}>
            <Link
              from="/inbox"
              to="/inbox"
              search={(previous) => ({ ...previous, item: item.key, target: undefined })}
              aria-current={item.key === selected ? "page" : undefined}
              aria-label={[title, meta, state].filter((part) => part !== "").join(punct().clause)}
              className={queueRowClassName}
            >
              <QueueRowContent cover={<RowCover item={item} />} title={title} meta={meta} done={done} marks={marks.marks} />
            </Link>
          </li>
        );
      })}
    </ul>
  );
}

/**
 * 头部：标题右侧是“待处理 N / 已处理”分段与“交给管家”。分段链接不带类别与页码，切换后回到第一页的全部。
 */
function InboxHead({ search, summary, wide }: { search: InboxSearch; summary: InboxPageDTO["summary"] | undefined; wide: boolean }) {
  const m = useMessages(inboxMessages);
  const view = search.view ?? "open";
  const items: LinkSegment[] = (["open", "done"] as const).map((target) => {
    const label = target === "open" ? m.open : m.handled;
    const count = target === "open" && summary !== undefined ? formatCount(summary.open.all) : null;
    return { key: target, label, count, current: view === target, accessibleName: count === null ? label : m.tabAccessible(label, String(count)) };
  });
  return (
    <div className={styles.head}>
      <LinkSegments
        label={m.openAndDone}
        variant="segments"
        items={items}
        renderLink={(item, props) => <Link to="/inbox" search={{ view: item.key === "done" ? "done" : undefined }} activeOptions={{ explicitUndefined: true }} {...props} />}
      />
      {view === "open" && wide ? <StewardHandoffButton prompt={handoffPrompts.inbox} count={summary?.open.all} /> : null}
    </div>
  );
}

/** 类别筛选：图标加数目（名称在悬停提示与读屏名里），数目为 0 的类别不显示（当前选中的除外）；“全部”在最前。 */
function CategoryFilters({ search, summary }: { search: InboxSearch; summary: InboxPageDTO["summary"] | undefined }) {
  const m = useMessages(inboxMessages);
  const view = search.view ?? "open";
  const counts: Readonly<Record<string, number>> | undefined = summary?.[view];
  const categories: readonly (OpenCategory | DoneCategory)[] = view === "open" ? OPEN_CATEGORIES : DONE_CATEGORIES;
  const labelOf = (category: OpenCategory | DoneCategory) => (view === "open" ? openCategoryLabels[category as OpenCategory] : doneCategoryLabels[category as DoneCategory]);
  const iconOf = (category: OpenCategory | DoneCategory) => (view === "open" ? openCategoryIcons[category as OpenCategory] : doneCategoryIcons[category as DoneCategory]);
  const items: LinkSegment[] = [undefined, ...categories]
    .filter((category) => category === undefined || category === search.category || (counts?.[category] ?? 0) > 0)
    .map((category) => {
      const label = category === undefined ? m.all : labelOf(category);
      const value = counts?.[category ?? "all"];
      const count = value === undefined ? null : formatCount(value);
      return {
        key: category ?? "all",
        label,
        count,
        icon: category === undefined ? undefined : iconOf(category),
        iconOnly: category !== undefined,
        current: search.category === category,
        accessibleName: count === null ? label : m.tabAccessible(label, String(count)),
      };
    });
  if (counts === undefined || counts["all"] === 0) return null;
  return (
    <LinkSegments
      label={m.category}
      variant="chips"
      items={items}
      renderLink={(item, props) => (
        <Link to="/inbox" search={{ view: search.view, category: categories.find((known) => known === item.key) }} activeOptions={{ explicitUndefined: true }} {...props} />
      )}
    />
  );
}

/** 处理完的对象：详情底部一行“处理完了”，右侧“下一项”。 */
function Outcome({ next }: { next: ReactNode }) {
  const m = useMessages(inboxMessages);
  return (
    <p className={styles.outcome} role="status">
      <CircleCheck size={16} aria-hidden="true" />
      <span>{m.itemDone}</span>
      <span className={styles.grow} />
      {next}
    </p>
  );
}

/** 地址里的 key 指向的对象：发行与旧发行带编号，详情各自读取；艺人候选与问题报告从列表里拿。 */
function DetailFor({
  itemKey,
  entry,
  search,
  props,
}: {
  itemKey: string;
  entry: Entry | undefined;
  search: InboxSearch;
  props: Pick<InboxViewProps, "releaseCommands" | "artistCommands" | "refresh">;
}) {
  const m = useMessages(inboxMessages);
  const navigate = useNavigate();
  const view = search.view ?? "open";
  const [kind, ...rest] = itemKey.split(":");
  const id = rest.join(":");
  if (kind === "release") {
    const item = entry?.item.kind === "release" ? entry.item : undefined;
    return <ReleasePane key={id} releaseId={id} view={view} item={item} commands={props.releaseCommands} refresh={props.refresh} />;
  }
  if (kind === "claim") {
    return (
      <ClaimPane
        key={id}
        releaseId={id}
        targetId={search.target}
        done={entry?.done ?? false}
        commands={props.releaseCommands}
        // 选择是同一个页面里的状态变化，不为每次点选留一个后退项。
        onSelectTarget={(target) => void navigate({ from: "/inbox", to: "/inbox", search: (previous) => ({ ...previous, target }), replace: true })}
      />
    );
  }
  if (entry?.item.kind === "artist") return <ArtistPane key={itemKey} item={entry.item} view={view} commands={props.artistCommands} />;
  if (entry?.item.kind === "report") return <ReportPane key={itemKey} item={entry.item} refresh={() => void props.refresh()} />;
  return <p className={styles.muted}>{m.notInList}</p>;
}

/**
 * 待处理页（管理员）：元数据、外部匹配、待认领、重复艺人合在一处，一个对象一行。分“待处理”与“已处理”，按类别筛选；选中的对象写进地址（item）。
 * 容器足够宽时两栏，更窄时先列表、后详情（带“返回列表”）。处理完的行留在原处打勾变灰，下次读取才移走；J、K 上下切换，详情底部有“下一项”。
 */
export function InboxView(props: InboxViewProps) {
  const m = useMessages(inboxMessages);
  const { search, releaseCommands, artistCommands } = props;
  const view = search.view ?? "open";
  const page = search.page ?? 1;
  const inbox = useInbox({ view, category: search.category, page });
  const navigate = useNavigate();
  const containerRef = useRef<HTMLDivElement>(null);
  const wide = useContainerWide(containerRef, TWO_COLUMN_MIN_WIDTH);
  // 认领成功之后提交按钮随预览一起被换掉，焦点不能掉到 body：落在详情一栏上（结果弹在顶部）。
  const detailRef = useRef<HTMLDivElement>(null);
  const claimed = releaseCommands.state.status === "succeeded" && releaseCommands.state.command.kind === "claim" ? releaseCommands.state.command.key : null;
  useEffect(() => {
    if (claimed !== null) detailRef.current?.focus();
  }, [claimed]);
  const pagination = inbox.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !inbox.isPlaceholderData,
    onOutOfRange: (lastPage) => void navigate({ from: "/inbox", to: "/inbox", search: (previous) => ({ ...previous, page: lastPage > 1 ? lastPage : undefined }), replace: true }),
  });

  const entries = useStickyItems(inbox.data?.items, keyOf, `${view}|${search.category ?? ""}|${page}`, inbox.isPlaceholderData);
  const select = (item: string) => void navigate({ from: "/inbox", to: "/inbox", search: (previous) => ({ ...previous, item, target: undefined }) });
  useQueueKeys(
    entries.map((entry) => entry.item.key),
    search.item,
    select,
  );
  const next = nextPending(entries, keyOf, search.item);
  const nextButton =
    next === undefined ? undefined : (
      <Button icon={<ArrowRight size={16} />} onClick={() => select(next)}>
        {m.nextItem}
      </Button>
    );
  const entry = entries.find((candidate) => candidate.item.key === search.item);
  const selectedRelease = search.item?.startsWith("release:") || search.item?.startsWith("claim:") ? search.item.slice(search.item.indexOf(":") + 1) : null;

  const list = (
    <section className={styles.listColumn} aria-labelledby="inbox-list-title">
      <VisuallyHidden>
        <h2 id="inbox-list-title">{view === "open" ? m.openItems : m.doneItems}</h2>
      </VisuallyHidden>
      <CategoryFilters search={search} summary={inbox.data?.summary} />
      {view === "done" && (search.category === "corrected" || search.category === "relaxed") ? <CurationBulkMenu category={search.category} refresh={() => void props.refresh()} /> : null}
      <QueryContent query={inbox} loading={<Skeleton label={m.loadingList} lines={6} />}>
        {(data) =>
          outOfRange ? (
            <Skeleton label={m.loadingList} lines={6} />
          ) : data.pagination.total === 0 && entries.length === 0 ? (
            <p className={styles.empty}>
              <CircleCheck size={20} aria-hidden="true" />
              {view === "done" ? m.noDoneItems : search.category === undefined ? m.noOpenItems : m.noOpenInCategory}
            </p>
          ) : (
            <div aria-busy={inbox.isPlaceholderData} className={styles.listBody}>
              <InboxList entries={entries} view={view} selected={search.item} />
              <Pagination
                label={m.listPagination}
                page={data.pagination.page}
                pageCount={pageCountOf(data.pagination.total, data.pagination.page_size)}
                renderLink={(target, linkProps) => <Link activeOptions={{ exact: true }} from="/inbox" to="/inbox" search={(previous) => ({ ...previous, page: target > 1 ? target : undefined })} {...linkProps} />}
              />
            </div>
          )
        }
      </QueryContent>
    </section>
  );

  const detail =
    search.item === undefined ? (
      <DetailPlaceholder icon={<MousePointerClick />}>{m.pickOne}</DetailPlaceholder>
    ) : (
      <>
        <DetailFor itemKey={search.item} entry={entry} search={search} props={props} />
        {entry?.done === true ? <Outcome next={nextButton} /> : null}
      </>
    );
  // 结果用顶部提示，只显示选中对象的结果；成功时带“撤销”与“下一项”。
  const notices = (
    <>
      {selectedRelease === null ? null : (
        <ReleaseCommandNotice
          state={releaseCommands.state}
          // 认领的命令记在新版本上，旧页面也不按发行过滤；只有专辑详情按发行过滤。
          releaseId={search.item?.startsWith("claim:") === true ? null : selectedRelease}
          hideFailure={false}
          onUndo={(command, result) => {
            const intent = releaseUndoIntent(command, result);
            if (intent !== null) releaseCommands.submit(intent);
          }}
          onRetry={() => releaseCommands.retry()}
          extraAction={nextButton}
        />
      )}
      <ArtistCommandNotice state={artistCommands.state} artistId={null} hideFailure={false} onRetry={() => artistCommands.retry()} />
    </>
  );

  const nothingToSelect = search.item === undefined && inbox.data?.pagination.total === 0 && entries.length === 0;
  const columns = wide && !nothingToSelect;
  return (
    <div className={styles.page}>
      <InboxHead search={search} summary={inbox.data?.summary} wide={wide} />
      {notices}
      <div ref={containerRef} className={styles.view} data-layout={columns ? "columns" : "sequential"}>
        {columns ? (
          <>
            {list}
            <div ref={detailRef} tabIndex={-1} className={styles.detailColumn}>
              {detail}
            </div>
          </>
        ) : search.item === undefined ? (
          list
        ) : (
          <div ref={detailRef} tabIndex={-1} className={styles.detailColumn}>
            <Link from="/inbox" to="/inbox" search={(previous) => ({ ...previous, item: undefined, target: undefined })} className={styles.back}>
              <ArrowLeft size={16} aria-hidden="true" /> {m.backToList}
            </Link>
            {detail}
          </div>
        )}
      </div>
    </div>
  );
}
