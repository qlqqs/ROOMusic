import { Link } from "@tanstack/react-router";
import { CircleOff, RefreshCw, ScanSearch, Split, Undo2 } from "lucide-react";
import { useRef, useState } from "react";
import { pageCountOf } from "../../../shared/lib/pagination";
import { Button, ConfirmDialog, FailureNotice, Notice, Pagination, QueryContent, SettingsGroup, Skeleton, VisuallyHidden } from "../../../shared/ui";
import type { CorrectionEntryDTO, CorrectionPageDTO } from "../api/decoders";
import { correctionFieldText, correctionForMatchingOnly, correctionSourceText } from "../curation-text";
import { useCorrections, useRefillCorrection, useRevertCorrections } from "../hooks/use-corrections";
import { CORRECTIONS_SECTION_ID, RevertResult } from "./corrections-row";
import styles from "./corrections-section.module.css";

type CorrectedRelease = CorrectionPageDTO["items"][number];

/** 艺人字段前后文字相同，是把署名按原文的分隔符拆成了几位艺人。 */
function splitOnly(entry: CorrectionEntryDTO): boolean {
  return entry.before === entry.after && (entry.field === "album_artist" || entry.field === "artist");
}

/** 一个字段的说明（读屏名与悬停提示）：字段、修正前后、是否只供识别、是否仍生效，以及出处。 */
function entryDescription(entry: CorrectionEntryDTO): string {
  const field = correctionFieldText(entry);
  const change =
    entry.before === ""
      ? `${field}：${entry.after}`
      : entry.before === entry.after
        ? `${field}：${entry.after}（${splitOnly(entry) ? "按原文的分隔符拆成几位艺人，" : ""}显示不变）`
        : `${field}：${entry.before} 改为 ${entry.after}`;
  const notes = [
    correctionForMatchingOnly(entry.field) ? "只供识别，不改显示" : "",
    entry.active ? "" : "已不再生效",
    ...entry.sources.map((source) => `出处 ${correctionSourceText(source)}`),
  ].filter((part) => part !== "");
  return [change, ...notes].join("；");
}

/**
 * 整理页的“模型修正的专辑”（ADR 0010 第 3 节）：模型修正过的发行，逐张列出每个字段修正前后的文字；
 * 只供识别的线索（类型、地区、介质、别名、归组）带放大镜，只把署名拆成几位、显示不变的带分叉，已不再生效的（被外部资料或人工修正接管、来源文字变了或已撤销）带划掉的圆，
 * 出处（文件、标签或路径段、引文）在悬停提示与读屏名里。每张可以撤销这张的修正，或重新修正它所在的目录。page 来自地址。
 */
export function CorrectionsSection({ page, refresh }: { page: number; refresh: () => void }) {
  const corrections = useCorrections(page);
  const heading = useRef<HTMLHeadingElement>(null);
  const revert = useRevertCorrections(refresh);
  const refill = useRefillCorrection();
  const [target, setTarget] = useState<CorrectedRelease | null>(null);
  const [refilled, setRefilled] = useState<string | null>(null);
  return (
    <div id={CORRECTIONS_SECTION_ID}>
      <SettingsGroup
        title="模型修正的专辑"
        headingRef={heading}
        footer={
          corrections.data === undefined ? null : (
            <Pagination
              label="模型修正的专辑分页"
              page={corrections.data.pagination.page}
              pageCount={pageCountOf(corrections.data.pagination.total, corrections.data.pagination.page_size)}
              renderLink={(targetPage, props) => (
                <Link to="/settings/curation" search={(previous) => ({ ...previous, correction_page: targetPage > 1 ? targetPage : undefined })} resetScroll={false} {...props} />
              )}
            />
          )
        }
      >
        {revert.isSuccess && target === null ? <RevertResult reverted={revert.data.data.reverted} skipped={revert.data.data.skipped} onDismiss={revert.reset} /> : null}
        {refill.isError ? <FailureNotice error={refill.error} context="write" /> : null}
        {refill.isSuccess && refilled !== null ? (
          <Notice tone="success" action={<Button onClick={() => setRefilled(null)}>知道了</Button>}>
            已放回待修正，模型稍后会重新修正这个目录。
          </Notice>
        ) : null}
        <QueryContent query={corrections} loading={<Skeleton label="正在加载模型修正的专辑" lines={3} />}>
          {(data) =>
            data.items.length === 0 ? (
              <p className={styles.note}>模型还没有修正过专辑。</p>
            ) : (
              <ul className={styles.releases}>
                {data.items.map((item) => (
                  <li key={item.release_id} className={styles.release}>
                    <div className={styles.head}>
                      <p className={styles.title}>
                        <Link to="/albums/$groupId" params={{ groupId: item.group_id }} search={{ release: item.release_id }}>
                          <strong>{item.title === "" ? "（无标题）" : item.title}</strong>
                        </Link>
                        {item.artist === "" ? null : <span className={styles.meta}> · {item.artist}</span>}
                      </p>
                      <span className={styles.actions}>
                        <Button
                          variant="icon"
                          icon={<RefreshCw size={16} />}
                          label={`重新修正《${item.title}》所在的目录`}
                          tooltip="重新修正这张专辑所在的目录"
                          busy={refill.isPending && refill.variables === item.release_id}
                          onClick={() => {
                            setRefilled(item.release_id);
                            refill.mutate(item.release_id);
                          }}
                        />
                        <Button
                          variant="icon"
                          icon={<Undo2 size={16} />}
                          label={`撤销《${item.title}》的模型修正`}
                          tooltip="撤销这张的模型修正"
                          disabled={!item.fields.some((entry) => entry.active)}
                          onClick={() => {
                            revert.reset();
                            revert.renew();
                            setTarget(item);
                          }}
                        />
                      </span>
                    </div>
                    <ul className={styles.fields}>
                      {item.fields.map((entry) => (
                        <CorrectionEntry key={`${entry.operation_id}:${entry.track_id ?? ""}:${entry.field}:${entry.after}`} entry={entry} />
                      ))}
                    </ul>
                  </li>
                ))}
              </ul>
            )
          }
        </QueryContent>
      </SettingsGroup>
      <ConfirmDialog
        open={target !== null}
        title={target === null ? "撤销这张的模型修正？" : `撤销《${target.title}》的模型修正？`}
        confirmLabel="撤销"
        pending={revert.isPending}
        error={revert.isError ? <FailureNotice error={revert.error} context="write" /> : undefined}
        onConfirm={() => {
          if (target === null) return;
          revert.mutate({ scope: "release", releaseId: target.release_id }, { onSuccess: () => setTarget(null) });
        }}
        onCancel={() => {
          setTarget(null);
          if (!revert.isPending) revert.reset();
        }}
      >
        <p>撤掉模型给这张专辑写入的值，回到扫描的解读；同一目录里其他专辑的修正保留。</p>
        <p className={styles.note}>撤销之后，同样的值不会再自动写入；需要时可以在“不再提出”里清除。</p>
      </ConfirmDialog>
    </div>
  );
}

/** 一个字段：字段名、修正前（空时或与修正后相同时不写）→ 修正后；拆分署名的带分叉，只供识别的带放大镜，已不再生效的带划掉的圆并淡显。 */
function CorrectionEntry({ entry }: { entry: CorrectionEntryDTO }) {
  const description = entryDescription(entry);
  const matchingOnly = correctionForMatchingOnly(entry.field);
  return (
    <li className={entry.active ? styles.field : `${styles.field} ${styles.inactive}`} title={description}>
      <span aria-hidden="true">
        <span className={styles.label}>{correctionFieldText(entry)}</span>
        {entry.before === "" || entry.before === entry.after ? null : (
          <>
            <span className={styles.before}>{entry.before}</span>
            <span className={styles.arrow}>→</span>
          </>
        )}
        <span className={styles.after}>{entry.after}</span>
        {splitOnly(entry) ? <Split size={14} className={styles.mark} /> : null}
        {matchingOnly ? <ScanSearch size={14} className={styles.mark} /> : null}
        {entry.active ? null : <CircleOff size={14} className={styles.mark} />}
      </span>
      <VisuallyHidden>{description}</VisuallyHidden>
    </li>
  );
}
