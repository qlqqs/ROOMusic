import { Link, useNavigate } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, CirclePause, FileQuestion, FileX, Hourglass, Puzzle, RotateCcw, SearchX, ShieldQuestion, ShieldX, Split, Tag } from "lucide-react";
import { useCallback, useRef, useState, type ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { nextPending, useQueueKeys } from "../../../shared/lib/use-queue-keys";
import { useStickyItems } from "../../../shared/lib/use-sticky-items";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { Button, LinkSegments, Notice, Pagination, QueryContent, Skeleton, useMutationToast, VisuallyHidden, type LinkSegment } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { recheckReleaseMatch, retryReleaseCorrection } from "../api/endpoints";
import { governanceKeys } from "../query-keys";
import { useContainerWide } from "../../../shared/lib/use-container-wide";
import { useIssues, useReleaseIssues } from "../hooks/use-issues";
import { handoffPrompts, StewardHandoffButton } from "../../steward";
import { issueCategoryLabels } from "../issue-text";
import { ISSUE_CATEGORIES, type IssueCategory, type IssuesSearch } from "../issues-search";
import { IssueList } from "./issue-list";
import type { IssueListItemDTO, IssuePageDTO, ReleaseIssuesDTO } from "../api/decoders";
import type { ReleaseCommands } from "../hooks/use-release-commands";
import { ReviewAction, useFieldIssueActions } from "./issue-actions";
import { undoIntent } from "./release-admin-actions";
import { ReleaseCommandNotice } from "./release-command-notice";
import { ReleaseIssuesDetail } from "./release-issues-detail";
import styles from "./issues-view.module.css";

/** 两栏的最小容器宽度：列表 380px 加详情的合理宽度；更窄时改为顺序导航（先列表、后详情）。 */
const TWO_COLUMN_MIN_WIDTH = 900;

type IssuesViewProps = {
  search: IssuesSearch;
  /** 核对、取消核对、编辑发行信息与撤销的命令：由 app 创建（刷新什么由 app 决定）。 */
  commands: ReleaseCommands;
  /** 修正曲目信息保存之后的刷新（专辑详情、搜索等），与命令用的是同一个。 */
  refresh: () => Promise<unknown>;
};

/** 筛选链接的可访问名称：名称后面接数目；数目还没读到时只有名称。 */
const filterName = (name: string, count: string | null) => (count === null ? name : `${name}，${count} 个发行`);

const categoryIcons: Readonly<Record<IssueCategory, ReactNode>> = {
  fields: <Tag size={14} />,
  uncertain: <FileQuestion size={14} />,
  model_rejected: <ShieldX size={14} />,
  model_unverified: <ShieldQuestion size={14} />,
  plugin_unverified: <Puzzle size={14} />,
  grouping: <Split size={14} />,
  missing_tracks: <FileX size={14} />,
  unidentified: <SearchX size={14} />,
  correction_shelved: <CirclePause size={14} />,
};

/**
 * 筛选：状态（待处理、已核对）是分段，类别是图标胶囊（文字在悬停提示与读屏名里），都是链接（写进地址），当前项带 aria-current；
 * 数字来自 summary，不随类别与分页变化；数目为 0 的类别不能选。状态分段右边是“交给管家”：把待处理的问题（带当前类别）交给管家一次处理。
 */
function IssueFilters({ search, summary }: { search: IssuesSearch; summary: IssuePageDTO["summary"] | undefined }) {
  const status = search.status ?? "open";
  const counts = summary?.[status];
  const countOf = (category: IssueCategory | undefined) => {
    if (counts === undefined) return null;
    return formatCount(category === undefined ? counts.all : counts[category]);
  };
  const statusItems: LinkSegment[] = (["open", "reviewed"] as const).map((target) => {
    const label = target === "open" ? "待处理" : "已核对";
    const count = summary === undefined ? null : formatCount(summary[target].all);
    return { key: target, label, count, current: status === target, accessibleName: filterName(label, count) };
  });
  const categoryItems: LinkSegment[] = [undefined, ...ISSUE_CATEGORIES].map((category) => {
    const label = category === undefined ? "全部" : issueCategoryLabels[category];
    const count = countOf(category);
    return {
      key: category ?? "all",
      label,
      count,
      icon: category === undefined ? undefined : categoryIcons[category],
      iconOnly: category !== undefined,
      current: search.category === category,
      disabled: category !== undefined && counts !== undefined && counts[category] === 0,
      accessibleName: filterName(label, count),
    };
  });
  const pending = summary === undefined ? undefined : search.category === undefined ? summary.open.all : summary.open[search.category];
  const prompt = `${handoffPrompts.issues}${search.category === undefined ? "" : `（类别：${issueCategoryLabels[search.category]}）`}`;
  return (
    <div className={styles.filters}>
      <div className={styles.statusRow}>
        <LinkSegments
          label="问题状态"
          variant="segments"
          items={statusItems}
          renderLink={(item, props) => <Link to="/issues" search={{ status: item.key === "reviewed" ? "reviewed" : undefined, category: search.category }} activeOptions={{ explicitUndefined: true }} {...props} />}
        />
        <StewardHandoffButton prompt={prompt} count={pending} />
      </div>
      <LinkSegments
        label="问题类别"
        variant="chips"
        items={categoryItems}
        renderLink={(item, props) => <Link to="/issues" search={{ status: search.status, category: ISSUE_CATEGORIES.find((known) => known === item.key) }} activeOptions={{ explicitUndefined: true }} {...props} />}
      />
      {summary?.processing === undefined || summary.processing === 0 ? null : (
        <p className={styles.processing}>
          <Hourglass size={14} aria-hidden="true" />
          另有 {formatCount(summary.processing)} 个发行正在识别或等待修正，完成后才会判断是否需要核对。
        </p>
      )}
    </div>
  );
}

/**
 * 一个版本的问题：读取、加载与失败态；成功后交给详情组件，各节带上核对与编辑的操作。换版本时按 key 重新挂载。
 * 版本已不可见（404）时就地说明，不给无用的“重试”。
 */
function IssueDetailPane({ releaseId, commands, refresh }: { releaseId: string; commands: ReleaseCommands; refresh: () => Promise<unknown> }) {
  const issues = useReleaseIssues(releaseId);
  if (issues.status === "error" && isHttpFailure(failureOf(issues.error), 404, "not_found")) {
    return <Notice tone="warning">此发行已不存在，可能已重新扫描。</Notice>;
  }
  return (
    <QueryContent query={issues} loading={<Skeleton label="正在加载此发行的问题…" lines={6} />}>
      {(data) => <IssueDetailBody data={data} commands={commands} refresh={refresh} />}
    </QueryContent>
  );
}

/**
 * 识别不了的“重新查询”、修正搁置的“重新修正”：受理后弹出说明，结果由后台写回；问题列表与这个版本的问题随后重读。
 * 重新修正同一次点击沿用同一个幂等键。
 */
function RecoveryAction({ releaseId, issue }: { releaseId: string; issue: "unidentified" | "correction_shelved" }) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const [key] = useState(newIdempotencyKey);
  const settled = () => {
    if (!scope.isCurrent()) return;
    void queryClient.invalidateQueries({ queryKey: governanceKeys.issues(scope.generation) });
    void queryClient.invalidateQueries({ queryKey: governanceKeys.releaseIssues(scope.generation, releaseId) });
  };
  const recheck = useMutation({ mutationFn: () => recheckReleaseMatch(releaseId), onSuccess: settled });
  const retry = useMutation({ mutationFn: () => retryReleaseCorrection(releaseId, key).then((response) => response.data), onSuccess: settled });
  useMutationToast(recheck, { success: { tone: "info", message: "已加入重新查询队列，结果将由后台写入。" } });
  useMutationToast(retry, { success: (data) => ({ tone: "info", message: data.count === 0 ? "此专辑目前没有已搁置的目录。" : "已重新加入修正队列，修正成功后此项将自动消失。" }) });
  const mutation = issue === "unidentified" ? recheck : retry;
  const label = issue === "unidentified" ? "重新查询" : "重新修正";
  return (
    <Button icon={<RotateCcw size={16} />} busy={mutation.isPending} disabled={mutation.isSuccess} onClick={() => mutation.mutate()}>
      {mutation.isSuccess ? `已加入${label}队列` : label}
    </Button>
  );
}

function IssueDetailBody({ data, commands, refresh }: { data: ReleaseIssuesDTO; commands: ReleaseCommands; refresh: () => Promise<unknown> }) {
  const release = { release_id: data.release_id, revision: data.revision, title: data.release.title };
  const fieldActions = useFieldIssueActions({ release, commands, refresh });
  return (
    <>
      <ReleaseIssuesDetail
        issues={data}
        headerActions={fieldActions.header}
        renderFieldAction={fieldActions.field}
        renderReviewAction={(subject) => <ReviewAction subject={subject} release={release} commands={commands} />}
        renderRecoveryAction={(issue) => <RecoveryAction releaseId={data.release_id} issue={issue} />}
      />
      {fieldActions.dialog}
    </>
  );
}

/**
 * “元数据”页的内容（管理员）：按版本列出“需要关注”的问题，可以按状态与类别筛选；选中的版本写进地址（release）。
 * 容器足够宽时两栏（列表在左，选中的版本的问题在右）；窄于约 900px 时顺序导航：地址有 release 只显示详情与“返回问题列表”，没有只显示列表。
 * 处理完、离开当前筛选的版本仍保持选中，详情说明“已经没有待处理的问题”，页面不跳走。页码越界时用替换历史项的方式改到末页。
 * 列表为空且没有选中的版本时只显示列表一栏。
 */
export function IssuesView({ search, commands, refresh }: IssuesViewProps) {
  const status = search.status ?? "open";
  const page = search.page ?? 1;
  const issues = useIssues({ status, category: search.category, page });
  const navigate = useNavigate();
  const containerRef = useRef<HTMLDivElement>(null);
  const wide = useContainerWide(containerRef, TWO_COLUMN_MIN_WIDTH);
  const pagination = issues.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !issues.isPlaceholderData,
    onOutOfRange: (lastPage) => void navigate({ from: "/issues", to: "/issues", search: (previous) => ({ ...previous, page: lastPage > 1 ? lastPage : undefined }), replace: true }),
  });

  const keyOf = useCallback((item: IssueListItemDTO) => item.release.id, []);
  const entries = useStickyItems(issues.data?.items, keyOf, `${status}|${search.category ?? ""}|${page}`, issues.isPlaceholderData);
  const select = (release: string) => void navigate({ from: "/issues", to: "/issues", search: (previous) => ({ ...previous, release }) });
  useQueueKeys(
    entries.map((entry) => entry.item.release.id),
    search.release,
    select,
  );
  const next = nextPending(entries, keyOf, search.release);
  const nextButton =
    next === undefined ? undefined : (
      <Button onClick={() => select(next)}>
        下一项
      </Button>
    );

  const list = (
    <section className={styles.listColumn} aria-labelledby="issues-list-title">
      <VisuallyHidden>
        <h2 id="issues-list-title">有问题的发行</h2>
      </VisuallyHidden>
      <IssueFilters search={search} summary={issues.data?.summary} />
      <QueryContent query={issues} loading={<Skeleton label="正在加载问题列表…" lines={6} />}>
        {(data) =>
          outOfRange ? (
            <Skeleton label="正在加载问题列表…" lines={6} />
          ) : data.pagination.total === 0 && entries.length === 0 ? (
            <p className={styles.empty}>
              {status === "reviewed" ? "没有已核对的问题。" : search.category === undefined ? "没有待处理的问题。" : "此类别中没有待处理的问题。"}
            </p>
          ) : (
            <div aria-busy={issues.isPlaceholderData} className={styles.listBody}>
              <IssueList entries={entries} status={status} selectedId={search.release} />
              <p className={styles.note}>共 {formatCount(data.pagination.total)} 个发行</p>
              <Pagination
                label="问题列表分页"
                page={data.pagination.page}
                pageCount={pageCountOf(data.pagination.total, data.pagination.page_size)}
                renderLink={(target, props) => <Link from="/issues" to="/issues" search={(previous) => ({ ...previous, page: target > 1 ? target : undefined })} {...props} />}
              />
            </div>
          )
        }
      </QueryContent>
    </section>
  );

  const detail =
    search.release === undefined ? (
      <p className={styles.placeholder}>从列表中选择一个发行。</p>
    ) : (
      <IssueDetailPane key={search.release} releaseId={search.release} commands={commands} refresh={refresh} />
    );
  // 结果提示就近放在详情上方，只显示选中的版本的结果；成功时带“撤销”。
  const notice =
    search.release === undefined ? null : (
      <ReleaseCommandNotice
        state={commands.state}
        releaseId={search.release}
        hideFailure={false}
        onUndo={(command, result) => {
          const intent = undoIntent(command, result);
          if (intent !== null) commands.submit(intent);
        }}
        onRetry={() => commands.retry()}
        extraAction={nextButton}
      />
    );

  // 没有选中的版本、列表也是空的：右栏没有可选的东西，不显示（也不提示“从列表里选一个版本”）。
  const nothingToSelect = search.release === undefined && issues.data?.pagination.total === 0 && entries.length === 0;
  return (
    <div ref={containerRef} className={styles.view} data-layout={wide && !nothingToSelect ? "columns" : "sequential"}>
      {wide && !nothingToSelect ? (
        <>
          {list}
          <div className={styles.detailColumn}>
            {notice}
            {detail}
          </div>
        </>
      ) : search.release === undefined ? (
        list
      ) : (
        <div className={styles.detailColumn}>
          <Link from="/issues" to="/issues" search={(previous) => ({ ...previous, release: undefined })} className={styles.back}>
            <ArrowLeft size={16} aria-hidden="true" /> 返回问题列表
          </Link>
          {notice}
          {detail}
        </div>
      )}
    </div>
  );
}
