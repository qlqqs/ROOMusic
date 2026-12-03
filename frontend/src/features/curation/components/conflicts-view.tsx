import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowLeft, EyeOff } from "lucide-react";
import { useCallback, useRef } from "react";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { useContainerWide } from "../../../shared/lib/use-container-wide";
import { nextPending, useQueueKeys } from "../../../shared/lib/use-queue-keys";
import { useStickyItems } from "../../../shared/lib/use-sticky-items";
import { LinkSegments, Pagination, QueryContent, QueueMark, QueueRowContent, queueRowClassName, Skeleton, VisuallyHidden, type LinkSegment } from "../../../shared/ui";
import { Cover } from "../../catalog";
import { CONFLICT_CATEGORIES, type ConflictCategory, type ConflictPageDTO, type ConflictState } from "../api/decoders";
import { handoffPrompts, StewardHandoffButton } from "../../steward";
import { conflictCategoryLabels, conflictReasonText } from "../curation-text";
import { useCurationConflicts } from "../hooks/use-match-decisions";
import type { MatchesSearch } from "../matches-search";
import { ConflictCategoryIcon } from "./conflict-category-icon";
import { ConflictDetail } from "./conflict-detail";
import styles from "./matches-queue.module.css";

/** 两栏的最小容器宽度：与元数据、待认领一致。 */
const TWO_COLUMN_MIN_WIDTH = 900;

export type ConflictItem = ConflictPageDTO["items"][number];

const conflictKey = (item: ConflictItem) => `${item.release_id}/${item.source}`;
const releaseOf = (item: ConflictItem) => item.release_id;

/**
 * 类别筛选：“全部”写字，其余只放图标与数目（说法在悬停提示与读屏名里）；数目来自 summary，不随类别与分页变化。
 * 数目为 0 的类别不列出（当前选着的除外），一眼只看到真有的几类。
 */
function CategoryFilter({ category, summary }: { category: ConflictCategory | undefined; summary: ConflictPageDTO["summary"] | undefined }) {
  const shown = CONFLICT_CATEGORIES.filter((target) => summary === undefined || summary.categories[target] > 0 || target === category);
  const items: LinkSegment[] = [undefined, ...shown].map((target) => {
    const label = target === undefined ? "全部" : conflictCategoryLabels[target];
    const value = summary === undefined ? undefined : target === undefined ? summary.total : summary.categories[target];
    const count = value === undefined ? null : formatCount(value);
    return {
      key: target ?? "all",
      label,
      count,
      icon: target === undefined ? undefined : <ConflictCategoryIcon category={target} />,
      iconOnly: target !== undefined,
      current: category === target,
      accessibleName: count === null ? label : `${label}，${count} 张`,
    };
  });
  return (
    <LinkSegments
      label="冲突类别"
      variant="chips"
      items={items}
      renderLink={(item, props) => (
        <Link
          from="/matches"
          to="/matches"
          search={(previous) => ({ ...previous, category: CONFLICT_CATEGORIES.find((known) => known === item.key), state: undefined, page: undefined })}
          activeOptions={{ explicitUndefined: true }}
          {...props}
        />
      )}
    />
  );
}

/**
 * 待处理与已确认不对应的切换：只在有已忽略的（或正看着已忽略的）时出现。已忽略的不算进待办与类别数目。
 */
function StateFilter({ state, summary }: { state: ConflictState; summary: ConflictPageDTO["summary"] | undefined }) {
  if (summary === undefined || (summary.dismissed === 0 && state === "open")) return null;
  const items: LinkSegment[] = (["open", "dismissed"] as const).map((target) => {
    const label = target === "open" ? "待处理" : "已忽略";
    const count = formatCount(target === "open" ? summary.total : summary.dismissed);
    return { key: target, label, count, current: state === target, accessibleName: `${label}，${count} 张` };
  });
  return (
    <LinkSegments
      label="冲突处理状态"
      variant="chips"
      items={items}
      renderLink={(item, props) => (
        <Link
          from="/matches"
          to="/matches"
          search={(previous) => ({ ...previous, state: item.key === "dismissed" ? "dismissed" : undefined, category: undefined, page: undefined, release: undefined })}
          activeOptions={{ explicitUndefined: true }}
          {...props}
        />
      )}
    />
  );
}

/** 列表一行：封面、专辑名、艺人，右侧是第一个冲突类别的图标与候选数；读屏名写全原因与候选数。刚处理完的打勾变灰。 */
function ConflictRow({ item, done, selected }: { item: ConflictItem; done: boolean; selected: boolean }) {
  const title = item.title === "" ? "（无标题）" : item.title;
  const reason = conflictReasonText(item.reason, item.conflicts);
  const first = item.categories[0];
  const dismissed = item.dismissal !== null && item.dismissal !== undefined;
  const state = done ? "已处理" : dismissed ? "已确认不匹配" : `${reason}，${formatCount(item.candidates.length)} 个候选`;
  return (
    <li>
      <Link
        from="/matches"
        to="/matches"
        search={(previous) => ({ ...previous, release: item.release_id })}
        aria-current={selected ? "page" : undefined}
        aria-label={[title, item.artist, state].filter((part) => part !== "").join("，")}
        className={queueRowClassName}
      >
        <QueueRowContent
          cover={<Cover artwork={item.artwork} title={title} variant="card" />}
          title={title}
          meta={item.artist}
          done={done}
          marks={
            <>
              {dismissed ? <QueueMark icon={<EyeOff size={14} aria-hidden="true" />} /> : first === undefined ? null : <QueueMark icon={<ConflictCategoryIcon category={first} />} />}
              <QueueMark icon={null} count={formatCount(item.candidates.length)} />
            </>
          }
        />
      </Link>
    </li>
  );
}

/**
 * “外部匹配 › 有冲突”（管理员）：几版都对得上、分不出是哪一版的专辑排成队列，选中的写进地址（release）。
 * 容器足够宽时两栏（列表在左，选中的专辑在右）；更窄时顺序导航（有 release 只显示详情与“返回列表”）。
 * 选定之后专辑留在原处打勾变灰，详情显示结果与“下一项”；J、K 上下切换。页码越界时改到末页。
 * 有已确认不对应的专辑时多一组“待处理 / 已忽略”切换（state=dismissed），已忽略的不进待办与类别数目，详情里可以撤销。
 */
export function ConflictsView({ search, refresh }: { search: MatchesSearch; refresh: () => void }) {
  const page = search.page ?? 1;
  const state: ConflictState = search.state === "dismissed" ? "dismissed" : "open";
  const category = state === "open" ? search.category : undefined;
  const conflicts = useCurationConflicts(page, category, state);
  const navigate = useNavigate();
  const containerRef = useRef<HTMLDivElement>(null);
  const wide = useContainerWide(containerRef, TWO_COLUMN_MIN_WIDTH);
  const pagination = conflicts.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !conflicts.isPlaceholderData,
    onOutOfRange: (lastPage) => void navigate({ from: "/matches", to: "/matches", search: (previous) => ({ ...previous, page: lastPage > 1 ? lastPage : undefined }), replace: true }),
  });
  const entries = useStickyItems(conflicts.data?.items, conflictKey, `${state}|${category ?? ""}|${page}`, conflicts.isPlaceholderData);
  const select = useCallback((release: string) => void navigate({ from: "/matches", to: "/matches", search: (previous) => ({ ...previous, release }) }), [navigate]);
  useQueueKeys(
    entries.map((entry) => entry.item.release_id),
    search.release,
    select,
  );
  const next = nextPending(entries, releaseOf, search.release);
  const summary = conflicts.data?.summary;
  const selectedItem = search.release === undefined ? undefined : entries.find((entry) => entry.item.release_id === search.release)?.item;

  const list = (
    <section className={styles.listColumn} aria-labelledby="conflicts-list-title">
      <VisuallyHidden>
        <h2 id="conflicts-list-title">有冲突的专辑</h2>
      </VisuallyHidden>
      <div className={styles.listHead}>
        {state === "open" ? <CategoryFilter category={category} summary={conflicts.data?.summary} /> : null}
        {state === "open" ? (
          <StewardHandoffButton
            prompt={`${handoffPrompts.conflicts}${category === undefined ? "" : `（类别：${conflictCategoryLabels[category]}）`}`}
            count={summary === undefined ? undefined : category === undefined ? summary.total : summary.categories[category]}
          />
        ) : null}
      </div>
      <StateFilter state={state} summary={summary} />
      <QueryContent query={conflicts} loading={<Skeleton label="正在加载有冲突的专辑…" lines={6} />}>
        {(data) =>
          outOfRange ? (
            <Skeleton label="正在加载有冲突的专辑…" lines={6} />
          ) : data.pagination.total === 0 && entries.length === 0 ? (
            <p className={styles.empty}>{state === "dismissed" ? "没有已确认不匹配的专辑。" : category === undefined ? "没有无法确定发行的专辑。" : "此类别中没有有冲突的专辑。"}</p>
          ) : (
            <div aria-busy={conflicts.isPlaceholderData} className={styles.listBody}>
              <ul className={styles.list}>
                {entries.map(({ item, done }) => (
                  <ConflictRow key={conflictKey(item)} item={item} done={done} selected={item.release_id === search.release} />
                ))}
              </ul>
              <p className={styles.foot}>
                <span>共 {formatCount(data.pagination.total)} 张</span>
              </p>
              <Pagination
                label="有冲突的专辑分页"
                page={data.pagination.page}
                pageCount={pageCountOf(data.pagination.total, data.pagination.page_size)}
                renderLink={(target, props) => <Link from="/matches" to="/matches" search={(previous) => ({ ...previous, page: target > 1 ? target : undefined })} {...props} />}
              />
            </div>
          )
        }
      </QueryContent>
    </section>
  );

  const detail =
    search.release === undefined ? (
      <p className={styles.placeholder}>从列表中选择一张专辑。</p>
    ) : (
      <ConflictDetail key={search.release} releaseId={search.release} item={selectedItem} refresh={refresh} onNext={next === undefined ? undefined : () => select(next)} />
    );
  const nothingToSelect = search.release === undefined && conflicts.data?.pagination.total === 0 && entries.length === 0;
  const columns = wide && !nothingToSelect;
  return (
    <div ref={containerRef} className={styles.view} data-layout={columns ? "columns" : "sequential"}>
      {columns ? (
        <>
          {list}
          <div className={styles.detailColumn}>{detail}</div>
        </>
      ) : search.release === undefined ? (
        list
      ) : (
        <div className={styles.detailColumn}>
          <Link from="/matches" to="/matches" search={(previous) => ({ ...previous, release: undefined })} className={styles.back}>
            <ArrowLeft size={16} aria-hidden="true" /> 返回列表
          </Link>
          {detail}
        </div>
      )}
    </div>
  );
}
