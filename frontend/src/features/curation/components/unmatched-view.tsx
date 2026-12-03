import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowLeft, Disc3, EyeOff, ExternalLink, Folder, Link2, Undo2 } from "lucide-react";
import { useCallback, useRef, useState } from "react";
import { isUuid } from "../../../shared/lib/ids";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { formatDateTime } from "../../../shared/lib/time";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { useContainerWide } from "../../../shared/lib/use-container-wide";
import { nextPending, useQueueKeys } from "../../../shared/lib/use-queue-keys";
import { useStickyItems } from "../../../shared/lib/use-sticky-items";
import {
  Button,
  FailureNotice,
  IconLink,
  LinkSegments,
  Notice,
  Pagination,
  QueryContent,
  QueueMark,
  QueueRowContent,
  queueRowClassName,
  Skeleton,
  StatusTag,
  TextField,
  ToastButton,
  useMutationToast,
  VisuallyHidden,
  type LinkSegment,
} from "../../../shared/ui";
import { Cover } from "../../catalog";
import { sourceName } from "../../governance";
import { handoffPrompts, StewardHandoffButton } from "../../steward";
import type { ConflictState, ExternalMatchPreviewDTO, UnmatchedPageDTO } from "../api/decoders";
import { fingerprintStepText, matchMethodText } from "../curation-text";
import { useCurationUnmatched, useDismissConflict, useExternalMatch, useUndoDismissal } from "../hooks/use-match-decisions";
import type { MatchesSearch } from "../matches-search";
import { DismissForm, useRecheck } from "./conflict-detail";
import detailStyles from "./conflict-detail.module.css";
import styles from "./matches-queue.module.css";

const TWO_COLUMN_MIN_WIDTH = 900;
const TOAST_KEY = "unmatched-detail";

export type UnmatchedItem = UnmatchedPageDTO["items"][number];

const itemKey = (item: UnmatchedItem) => `${item.release_id}/${item.source}`;
const releaseOf = (item: UnmatchedItem) => item.release_id;

/** 曲数与分碟：单碟只写曲数，多碟写“2 碟 12 + 13 首”。 */
function trackLayout(item: UnmatchedItem): string {
  if (item.discs.length <= 1) return `${formatCount(item.track_count)} 首`;
  return `${formatCount(item.disc_count)} 碟 ${item.discs.map((disc) => formatCount(disc.track_count)).join(" + ")} 首`;
}

/** 查询经过：按什么查的、声纹走到哪一步；后端给的是原始值，认不出的原样显示。 */
function queryTrace(item: UnmatchedItem): string {
  const method = item.method === null || item.method === "" ? null : (matchMethodText[item.method] ?? item.method);
  const fingerprint = item.fingerprint === null || item.fingerprint === "" ? null : (fingerprintStepText[item.fingerprint] ?? item.fingerprint);
  return [method === null ? "未记录查询方式" : `已按${method}查询`, fingerprint].filter((part) => part !== null).join("，");
}

/** 待处理与已确认不对应的切换：只在有已忽略的（或正看着已忽略的）时出现。 */
function StateFilter({ state, summary }: { state: ConflictState; summary: UnmatchedPageDTO["summary"] | undefined }) {
  if (summary === undefined || (summary.dismissed === 0 && state === "open")) return null;
  const items: LinkSegment[] = (["open", "dismissed"] as const).map((target) => {
    const label = target === "open" ? "待处理" : "已忽略";
    const count = formatCount(target === "open" ? summary.total : summary.dismissed);
    return { key: target, label, count, current: state === target, accessibleName: `${label}，${count} 张` };
  });
  return (
    <LinkSegments
      label="未匹配处理状态"
      variant="chips"
      items={items}
      renderLink={(item, props) => (
        <Link
          from="/matches"
          to="/matches"
          search={(previous) => ({ ...previous, state: item.key === "dismissed" ? "dismissed" : undefined, page: undefined, release: undefined })}
          activeOptions={{ explicitUndefined: true }}
          {...props}
        />
      )}
    />
  );
}

/** 列表一行：封面、专辑名、艺人，右侧是曲数；读屏名写全曲数与查询经过。刚处理完的打勾变灰。 */
function UnmatchedRow({ item, done, selected }: { item: UnmatchedItem; done: boolean; selected: boolean }) {
  const title = item.title === "" ? "（无标题）" : item.title;
  const dismissed = item.dismissal !== null;
  const state = done ? "已处理" : dismissed ? "已确认不匹配" : `${trackLayout(item)}，${queryTrace(item)}`;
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
              {dismissed ? <QueueMark icon={<EyeOff size={14} aria-hidden="true" />} /> : null}
              <QueueMark icon={null} count={formatCount(item.track_count)} />
            </>
          }
        />
      </Link>
    </li>
  );
}

/** 从粘贴的内容里取 MusicBrainz 发行编号：可以是编号本身，也可以是发行页的地址；发行组、录音的地址不收。 */
function parseReleaseId(text: string): { mbid: string } | { error: string } {
  const trimmed = text.trim();
  if (trimmed === "") return { error: "粘贴 MusicBrainz 发行的编号或地址。" };
  if (/release-group|recording/i.test(trimmed)) return { error: "此处需要发行（release）编号，而不是发行组或录音编号。" };
  const match = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i.exec(trimmed);
  if (match === null || !isUuid(match[0])) return { error: "无法识别发行编号，应为 36 位编号或发行页地址。" };
  return { mbid: match[0].toLowerCase() };
}

/** 点名预览：外部专辑（不可信文本）与会改动的字段数；确认才写入。 */
function NamePreview({ preview, busy, onConfirm, onCancel }: { preview: ExternalMatchPreviewDTO; busy: boolean; onConfirm: () => void; onCancel: () => void }) {
  const edition = preview.edition;
  const facts = [edition.artist, edition.date, edition.country, edition.track_count === undefined ? "" : `${formatCount(edition.track_count)} 首`].filter((part) => part !== "");
  const changed = preview.changes?.length ?? 0;
  return (
    <section className={detailStyles.panel} aria-labelledby="name-preview-title">
      <h3 id="name-preview-title" className={detailStyles.panelTitle}>
        <Link2 size={16} aria-hidden="true" /> 匹配到此发行
      </h3>
      <p>
        《{edition.title === "" ? "（无标题）" : edition.title}》{facts.length === 0 ? null : <span className={detailStyles.muted}> · {facts.join(" · ")}</span>}
      </p>
      <p className={detailStyles.muted}>{changed === 0 ? "不更改字段。" : `将更改 ${formatCount(changed)} 个字段。`}可以在操作记录里撤销。</p>
      <div className={detailStyles.panelActions}>
        <Button onClick={onCancel} disabled={busy}>
          取消
        </Button>
        <Button variant="primary" busy={busy} onClick={onConfirm}>
          {busy ? "正在保存…" : "确认匹配"}
        </Button>
      </div>
    </section>
  );
}

/**
 * 一张未匹配的专辑：左边本地卡片（封面、曲数与分碟、条码、目录号、目录），右上是“打开这张专辑”和“重新查询”；下面是查询经过，
 * 然后是点名：粘贴 MusicBrainz 发行编号或地址，先预览再确认，直接写到这一版（不核对名字与结构）。
 * 查证后外部确实没有时“确认不匹配…”，写下理由后不再列为待处理，本地文件变了才重新识别；成功提示与已忽略的详情里都能撤销。
 */
function UnmatchedDetail({ releaseId, item, refresh, onNext }: { releaseId: string; item: UnmatchedItem | undefined; refresh: () => void; onNext: (() => void) | undefined }) {
  const external = useExternalMatch(releaseId, refresh);
  const dismiss = useDismissConflict(releaseId, refresh);
  const undo = useUndoDismissal(releaseId, refresh);
  const recheck = useRecheck({ releaseId, checkedAt: item?.checked_at ?? null });
  const [text, setText] = useState("");
  const [inputError, setInputError] = useState<string | null>(null);
  const [mbid, setMbid] = useState<string | null>(null);
  const [panel, setPanel] = useState<"dismiss" | null>(null);

  const next = onNext === undefined ? null : <ToastButton onClick={onNext}>下一项</ToastButton>;
  const operationsLink = (
    <Link to="/settings/operations" search={{ release: releaseId }}>
      在操作记录中查看
    </Link>
  );
  useMutationToast(external.apply, {
    key: TOAST_KEY,
    success: () => ({ tone: "success", message: "已匹配到此发行，封面、歌词和信息将在后台补全。", action: <>{operationsLink}{next}</> }),
    failure: { messages: { item_stale: "此专辑的状态已更改，页面已刷新，请重新确认。" } },
  });
  useMutationToast(dismiss, {
    key: TOAST_KEY,
    success: (data) => ({
      tone: "success",
      message: "已确认不匹配，不再列为待处理；本地文件发生变化时才会重新识别。",
      action: (
        <>
          <ToastButton onClick={() => undo.mutate(data.operation_id)}>撤销</ToastButton>
          {next}
        </>
      ),
    }),
    failure: { messages: { item_stale: "本地文件或识别结论已更改，页面已刷新，请重新确认。" } },
  });
  useMutationToast(undo, {
    key: TOAST_KEY,
    success: "已撤销，此专辑已恢复为待处理。",
    failure: { messages: { revert_conflict: "之后已有新的处理，无法直接撤销。请在操作记录中查看。" } },
  });

  if (item === undefined) return <p className={detailStyles.muted}>此专辑不在当前列表中，可能已处理或已重新查询。</p>;

  const title = item.title === "" ? "（无标题）" : item.title;
  const dismissal = undo.isSuccess ? null : item.dismissal;
  const settled = external.apply.isSuccess || dismiss.isSuccess || undo.isSuccess;
  const locked = settled || external.apply.isPending || dismiss.isPending || panel !== null || dismissal !== null;
  const facts = [trackLayout(item), item.barcode ?? "", item.catalog_number ?? "", item.has_disc_id ? "有光盘编号" : ""].filter((part) => part !== "");
  const preview = () => {
    const parsed = parseReleaseId(text);
    if ("error" in parsed) {
      setInputError(parsed.error);
      return;
    }
    setMbid(parsed.mbid);
    external.preview.reset();
    external.preview.mutate(parsed.mbid);
  };
  const closePreview = () => {
    setMbid(null);
    external.preview.reset();
  };

  return (
    <article className={detailStyles.detail} aria-labelledby="unmatched-title">
      <header className={detailStyles.local}>
        <span className={detailStyles.cover} aria-hidden="true">
          <Cover artwork={item.artwork} title={title} variant="card" />
        </span>
        <div className={detailStyles.localText}>
          <p className={detailStyles.localLabel}>
            <Folder size={13} aria-hidden="true" />
            本地
          </p>
          <h2 id="unmatched-title" className={detailStyles.title}>
            {title}
          </h2>
          {item.artist === "" ? null : <p className={detailStyles.muted}>{item.artist}</p>}
          <p className={detailStyles.facts}>
            {facts.map((fact) => (
              <span key={fact}>{fact}</span>
            ))}
            {item.directory === "" ? null : (
              <span className={detailStyles.directory} title={item.directory}>
                {item.directory}
              </span>
            )}
          </p>
        </div>
        <div className={detailStyles.headActions}>
          <IconLink label="打开此专辑" icon={<ExternalLink size={16} />} renderLink={(props) => <Link to="/albums/$groupId" params={{ groupId: item.group_id }} search={{ release: releaseId }} {...props} />} />
          {recheck.button}
        </div>
      </header>
      {dismissal !== null && !dismiss.isSuccess ? (
        <Notice
          tone="info"
          title="已确认不匹配"
          action={
            <Button icon={<Undo2 size={16} />} busy={undo.isPending} onClick={() => undo.mutate(dismissal.operation_id)}>
              撤销
            </Button>
          }
        >
          {dismissal.reason}（{formatDateTime(dismissal.created_at)}）
        </Notice>
      ) : null}
      <p className={detailStyles.why}>
        <StatusTag tone="accent" icon={<Disc3 size={12} aria-hidden="true" />}>
          {sourceName(item.source)} 没有找到候选
        </StatusTag>
        <span className={detailStyles.muted}>
          {queryTrace(item)}
          {item.checked_at === null ? "" : `（${formatDateTime(item.checked_at)}）`}
        </span>
      </p>
      {settled || dismissal !== null ? null : (
        <form
          className={detailStyles.nameForm}
          onSubmit={(event) => {
            event.preventDefault();
            preview();
          }}
        >
          <p className={detailStyles.muted}>如果你找到了此专辑，请粘贴 MusicBrainz 发行编号或发行页地址，直接匹配到该发行。</p>
          <div className={detailStyles.nameRow}>
            <TextField
              label="MusicBrainz 发行编号或地址"
              labelHidden
              placeholder="MusicBrainz 发行编号或地址"
              value={text}
              error={inputError}
              disabled={locked || external.preview.isPending}
              onChange={(event) => {
                setText(event.target.value);
                setInputError(null);
              }}
            />
            <Button type="submit" icon={<Link2 size={16} />} busy={external.preview.isPending} disabled={locked}>
              预览
            </Button>
          </div>
        </form>
      )}
      {mbid !== null && !external.apply.isSuccess ? (
        external.preview.isError ? (
          <FailureNotice error={external.preview.error} action={<Button onClick={closePreview}>关闭</Button>} />
        ) : external.preview.data === undefined ? (
          <Skeleton label="正在预览此发行…" lines={3} />
        ) : (
          <NamePreview preview={external.preview.data} busy={external.apply.isPending} onCancel={closePreview} onConfirm={() => external.apply.mutate(mbid)} />
        )
      ) : null}
      {panel === "dismiss" && item.file_digest !== null && !dismiss.isSuccess ? (
        <DismissForm
          busy={dismiss.isPending}
          onCancel={() => setPanel(null)}
          onConfirm={(reason) => dismiss.mutate({ source: item.source, snapshotId: item.snapshot_id, fileDigest: item.file_digest ?? "", reason })}
        />
      ) : null}
      {!locked && mbid === null && item.file_digest !== null ? (
        <p className={detailStyles.dismissRow}>
          <span className={detailStyles.muted}>确认外部来源中没有此专辑时：</span>
          <Button icon={<EyeOff size={16} />} onClick={() => setPanel("dismiss")}>
            确认不匹配…
          </Button>
        </p>
      ) : null}
    </article>
  );
}

/**
 * “外部匹配 › 未匹配”（管理员）：程序查过、外部没有找到候选的专辑排成队列，选中的写进地址（release）。布局与“有冲突”一致：
 * 容器足够宽时两栏，更窄时顺序导航；处理完的留在原处打勾变灰，J、K 上下切换。有已确认不对应的专辑时多一组“待处理 / 已忽略”切换。
 */
export function UnmatchedView({ search, refresh }: { search: MatchesSearch; refresh: () => void }) {
  const page = search.page ?? 1;
  const state: ConflictState = search.state === "dismissed" ? "dismissed" : "open";
  const unmatched = useCurationUnmatched(page, state);
  const navigate = useNavigate();
  const containerRef = useRef<HTMLDivElement>(null);
  const wide = useContainerWide(containerRef, TWO_COLUMN_MIN_WIDTH);
  const pagination = unmatched.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !unmatched.isPlaceholderData,
    onOutOfRange: (lastPage) => void navigate({ from: "/matches", to: "/matches", search: (previous) => ({ ...previous, page: lastPage > 1 ? lastPage : undefined }), replace: true }),
  });
  const entries = useStickyItems(unmatched.data?.items, itemKey, `${state}|${page}`, unmatched.isPlaceholderData);
  const select = useCallback((release: string) => void navigate({ from: "/matches", to: "/matches", search: (previous) => ({ ...previous, release }) }), [navigate]);
  useQueueKeys(
    entries.map((entry) => entry.item.release_id),
    search.release,
    select,
  );
  const next = nextPending(entries, releaseOf, search.release);
  const summary = unmatched.data?.summary;
  const selectedItem = search.release === undefined ? undefined : entries.find((entry) => entry.item.release_id === search.release)?.item;

  const list = (
    <section className={styles.listColumn} aria-labelledby="unmatched-list-title">
      <VisuallyHidden>
        <h2 id="unmatched-list-title">未匹配的专辑</h2>
      </VisuallyHidden>
      {state === "open" ? (
        <div className={styles.listHead}>
          <StewardHandoffButton prompt={handoffPrompts.unmatched} count={summary?.total} />
        </div>
      ) : null}
      <StateFilter state={state} summary={summary} />
      <QueryContent query={unmatched} loading={<Skeleton label="正在加载未匹配的专辑…" lines={6} />}>
        {(data) =>
          outOfRange ? (
            <Skeleton label="正在加载未匹配的专辑…" lines={6} />
          ) : data.pagination.total === 0 && entries.length === 0 ? (
            <p className={styles.empty}>{state === "dismissed" ? "没有已确认不匹配的专辑。" : "没有未匹配的专辑。"}</p>
          ) : (
            <div aria-busy={unmatched.isPlaceholderData} className={styles.listBody}>
              <ul className={styles.list}>
                {entries.map(({ item, done }) => (
                  <UnmatchedRow key={itemKey(item)} item={item} done={done} selected={item.release_id === search.release} />
                ))}
              </ul>
              <p className={styles.foot}>
                <span>共 {formatCount(data.pagination.total)} 张</span>
              </p>
              <Pagination
                label="未匹配的专辑分页"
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
      <UnmatchedDetail key={search.release} releaseId={search.release} item={selectedItem} refresh={refresh} onNext={next === undefined ? undefined : () => select(next)} />
    );
  const nothingToSelect = search.release === undefined && unmatched.data?.pagination.total === 0 && entries.length === 0;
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
