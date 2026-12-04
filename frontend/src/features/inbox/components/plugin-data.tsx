import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plug, Undo2 } from "lucide-react";
import { useRef } from "react";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { Button, Skeleton, useMutationToast } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { Cover, type ReleaseSummaryDTO } from "../../catalog";
import { type FieldIssueDTO, governanceKeys, type ReleaseCommands, revertOperation, ReviewAction, ReviewState } from "../../governance";
import { useTrackLyrics } from "../../player";
import styles from "./release-pane.module.css";
import { useMessages } from "../../../shared/i18n";
import { inboxMessages } from "../messages";

/** 预览里最多显示的歌词行数。 */
const LYRIC_PREVIEW_LINES = 3;

function LyricsPreview({ trackId }: { trackId: string }) {
  const m = useMessages(inboxMessages);
  const lyrics = useTrackLyrics(trackId);
  if (lyrics.isPending) return <Skeleton label={m.readingLyrics} lines={2} />;
  if (lyrics.isError || lyrics.data === null) return <p className={styles.muted}>{m.noLyrics}</p>;
  const lines = lyrics.data.lines.map((line) => line.text).filter((text) => text.trim() !== "");
  return (
    <p className={styles.lyrics}>
      {lines.slice(0, LYRIC_PREVIEW_LINES).map((text, index) => (
        <span key={`${index}:${text}`}>{text}</span>
      ))}
      {lines.length > LYRIC_PREVIEW_LINES ? <span className={styles.muted}>{m.linesTotal(lines.length)}</span> : null}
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
  const m = useMessages(inboxMessages);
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
  useMutationToast(revert, { success: m.pluginReverted, failure: { messages: { revert_conflict: m.revertConflict } } });
  const plugins = [...new Set(fields.map((field) => field.plugin?.source_name).filter((name): name is string => name !== undefined && name !== ""))];
  const ref = { release_id: release.id, revision, title: release.title };
  return (
    <section className={styles.block} aria-labelledby={`plugin-data-${release.id}`}>
      <div className={styles.blockHead}>
        <h3 id={`plugin-data-${release.id}`} className={styles.blockTitle} tabIndex={-1}>
          <Plug size={16} aria-hidden="true" />
          {m.pluginData}
          <em>{plugins.length === 0 ? m.cannotVerify : m.fromPlugins(plugins)}</em>
        </h3>
      </div>
      <ul className={styles.ledger}>
        {fields.map((field) => {
          const lyrics = field.field === "lyrics";
          const operationId = operationOf(field);
          const label = lyrics ? m.lyrics : m.cover;
          return (
            <li key={field.issue ?? field.field} className={styles.ledgerRow}>
              <span className={styles.key}>
                {label}
                {lyrics && field.track_title !== null ? <small>{m.trackRef(field.position, field.track_title)}</small> : null}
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
                    <ReviewState status={field.status} review={field.review} staleText={m.pluginChangedAfterReview} />
                    <ReviewAction subject={{ issue: field.issue, basis: field.basis, status: field.status, review: field.review, value: null }} release={ref} commands={commands} />
                  </>
                ) : null}
                {operationId === null || field.status !== "open" ? null : (
                  <Button
                    icon={<Undo2 size={16} />}
                    busy={revert.isPending && revert.variables === operationId}
                    disabled={revert.isSuccess && revert.variables === operationId}
                    onClick={() => revert.mutate(operationId)}
                    aria-label={m.revertPlugin(label)}
                  >
                    {m.undo}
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
