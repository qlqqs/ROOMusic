import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plug, Undo2 } from "lucide-react";
import { useRef } from "react";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { Button, Skeleton, useMutationToast } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { Cover, type ReleaseSummaryDTO } from "../../catalog";
import { governanceKeys, revertOperation, ReviewAction, ReviewState, type FieldIssueDTO, type ReleaseCommands } from "../../governance";
import { useTrackLyrics } from "../../player";
import styles from "./release-pane.module.css";

/** 预览里最多显示的歌词行数。 */
const LYRIC_PREVIEW_LINES = 3;

function LyricsPreview({ trackId }: { trackId: string }) {
  const lyrics = useTrackLyrics(trackId);
  if (lyrics.isPending) return <Skeleton label="正在读取歌词…" lines={2} />;
  if (lyrics.isError || lyrics.data === null) return <p className={styles.muted}>读不到歌词。</p>;
  const lines = lyrics.data.lines.map((line) => line.text).filter((text) => text.trim() !== "");
  return (
    <p className={styles.lyrics}>
      {lines.slice(0, LYRIC_PREVIEW_LINES).map((text, index) => (
        <span key={`${index}:${text}`}>{text}</span>
      ))}
      {lines.length > LYRIC_PREVIEW_LINES ? <span className={styles.muted}>…共 {lines.length} 行</span> : null}
    </p>
  );
}

function operationOf(field: FieldIssueDTO): string | null {
  const id = field.evidence?.["operation_id"];
  return typeof id === "string" ? id : null;
}

/**
 * 插件给的资料（封面、歌词）：插件没有回传编号，程序没法自动核对（ADR 0012 D4）。逐项给出内容预览与来源插件，
 * “保留”记为已核对，“撤销”撤掉插件写入的这一项（封面或歌词被删除，问题随之消失）。
 */
export function PluginDataSection({
  fields,
  release,
  revision,
  commands,
  refresh,
}: {
  fields: readonly FieldIssueDTO[];
  release: ReleaseSummaryDTO;
  revision: number;
  commands: ReleaseCommands;
  refresh: () => Promise<unknown>;
}) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const keys = useRef(new Map<string, string>());
  const revert = useMutation({
    mutationFn: (operationId: string) => {
      const key = keys.current.get(operationId) ?? newIdempotencyKey();
      keys.current.set(operationId, key);
      return revertOperation(operationId, key);
    },
    onSuccess: () => {
      void refresh();
      if (scope.isCurrent()) void queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) });
    },
  });
  useMutationToast(revert, { success: "已撤销插件给的资料。", failure: { messages: { revert_conflict: "之后已有新的修改，无法直接撤销。请在操作记录中查看。" } } });
  const plugins = [...new Set(fields.map((field) => field.plugin?.source_name).filter((name): name is string => name !== undefined && name !== ""))];
  const ref = { release_id: release.id, revision, title: release.title };
  return (
    <section className={styles.block} aria-labelledby={`plugin-data-${release.id}`}>
      <div className={styles.blockHead}>
        <h3 id={`plugin-data-${release.id}`} className={styles.blockTitle} tabIndex={-1}>
          <Plug size={16} aria-hidden="true" />
          插件给的资料
          <em>{plugins.length === 0 ? "没法自动核对" : `来自 ${plugins.join("、")}，没法自动核对`}</em>
        </h3>
      </div>
      <ul className={styles.ledger}>
        {fields.map((field) => {
          const lyrics = field.field === "lyrics";
          const operationId = operationOf(field);
          const label = lyrics ? "歌词" : "封面";
          return (
            <li key={field.issue ?? field.field} className={styles.ledgerRow}>
              <span className={styles.key}>
                {label}
                {lyrics && field.track_title !== null ? <small>{`${field.position === null ? "" : `第 ${field.position} 首`}《${field.track_title}》`}</small> : null}
              </span>
              <div className={styles.preview}>
                {lyrics ? (
                  field.track_id === null || field.track_id === undefined ? null : <LyricsPreview trackId={field.track_id} />
                ) : (
                  <span className={styles.coverPreview}>
                    <Cover artwork={release.artwork} title={release.title} variant="card" />
                  </span>
                )}
              </div>
              <div className={styles.rowActions}>
                {field.reviewable && field.basis !== null && field.issue !== undefined ? (
                  <>
                    <ReviewState status={field.status} review={field.review} staleText="核对后插件资料已更改" />
                    <ReviewAction subject={{ issue: field.issue, basis: field.basis, status: field.status, review: field.review, value: null }} release={ref} commands={commands} />
                  </>
                ) : null}
                {operationId === null || field.status !== "open" ? null : (
                  <Button
                    icon={<Undo2 size={16} />}
                    busy={revert.isPending && revert.variables === operationId}
                    disabled={revert.isSuccess && revert.variables === operationId}
                    onClick={() => revert.mutate(operationId)}
                    aria-label={`撤销插件给的${label}`}
                  >
                    撤销
                  </Button>
                )}
              </div>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
