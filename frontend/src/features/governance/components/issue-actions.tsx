import { BadgeCheck, PencilLine, RotateCcw, Undo2 } from "lucide-react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { useViewerScope } from "../../auth";
import { recheckReleaseMatch, retryReleaseCorrection } from "../api/endpoints";
import { governanceKeys } from "../query-keys";
import { reasonCodeLabel } from "../../catalog";
import { useLayoutEffect, useRef, useState } from "react";
import { Button, useMutationToast } from "../../../shared/ui";
import type { CorrectableField, FieldIssueDTO, ReleaseIssuesDTO, TrackCorrectableField } from "../api/decoders";
import type { ReleaseCommands } from "../hooks/use-release-commands";
import { correctableFieldOf, correctionFieldLabels, reviewIssueLabel, trackCorrectableFieldOf, trackFieldLabels } from "../labels";
import { EditReleaseDialog } from "./edit-release-dialog";
import { EditTrackDialog } from "./edit-track-dialog";
import type { ReviewSubject } from "./release-issues-detail";
import styles from "./issue-actions.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type ReleaseRef = Pick<ReleaseIssuesDTO, "release_id" | "revision"> & { title: string };

/**
 * 一类可以核对的问题的操作：待处理时“标记为已核对”（带页面读到的依据令牌），已核对或过期时“取消核对”；
 * 过期的核对（核对之后情况变了）两者都有：可以按现在的情况重新核对，也可以取消。不弹确认（随时可以撤销，也不丢数据），
 * 结果提示在详情上方，成功时带“撤销”。按钮的可访问名称带上问题，读屏的按钮列表里能分辨。
 */
/** 按钮里直接写出的值最多这么长；更长的（如几十个声优署名）值就在同一行左边，按钮只写“确认当前值”。 */
const INLINE_VALUE_MAX = 20;

/** 核对按钮写明确认的是什么：“确认是 CD”“确实是几个版本”“不需要了”。字段没有值时退回“标记为已核对”。 */
function confirmText(subject: ReviewSubject): string {
  const m = messagesFor(governanceMessages);
  if (subject.issue.startsWith("plugin_unverified")) return m.iaKeep;
  if (subject.issue === "grouping") return m.iaSeveral;
  if (subject.issue === "missing_tracks") return m.iaNotNeeded;
  if (subject.issue === "unidentified") return m.iaNoExternal;
  if (subject.issue === "correction_shelved") return m.iaNoCorrect;
  if (subject.issue === "artwork_unselected" || subject.issue === "artwork_missing") return m.iaNoCover;
  if (!("value" in subject) || subject.value === null) return m.iaMarkReviewed;
  return [...subject.value].length > INLINE_VALUE_MAX ? m.iaConfirmCurrent : m.iaConfirmValue(subject.value);
}

export function ReviewAction({ subject, release, commands }: { subject: ReviewSubject; release: ReleaseRef; commands: ReleaseCommands }) {
  const m = useMessages(governanceMessages);
  const label = reviewIssueLabel(subject.issue);
  const rowRef = useRef<HTMLDivElement>(null);
  const hadFocus = useRef(false);
  // 核对或取消之后按钮换成另一个（标记为已核对 ↔ 取消核对），被点的按钮已不在页面上，焦点会掉回页面顶部：
  // 这时把焦点带到这一节的标题（tabIndex=-1，不进 Tab 顺序），下一次 Tab 就到新的按钮。
  useLayoutEffect(() => {
    if (!hadFocus.current) return;
    const row = rowRef.current;
    if (row !== null && row.contains(document.activeElement)) return;
    hadFocus.current = false;
    if (document.activeElement === null || document.activeElement === document.body) row?.closest("section")?.querySelector<HTMLElement>("h3")?.focus();
  });
  const pending = commands.state.status === "pending" && commands.state.command.kind === "review" && commands.state.command.issue === subject.issue && commands.state.command.release.id === release.release_id;
  const pendingAction = pending && commands.state.status === "pending" && commands.state.command.kind === "review" ? commands.state.command.action : null;
  const target = { id: release.release_id, title: release.title };
  const submit = (action: "review" | "unreview") => {
    hadFocus.current = rowRef.current?.contains(document.activeElement) ?? false;
    commands.dismiss();
    commands.submit({ kind: "review", release: target, revision: release.revision, issue: subject.issue, action, basis: action === "review" ? subject.basis : undefined });
  };
  const reviewText = pendingAction === "review" ? m.saving : subject.review === null ? confirmText(subject) : m.iaRereview;
  const unreviewText = pendingAction === "unreview" ? m.canceling : m.iaUnreview;
  // 可访问名称用 aria-label 一次写全：看不见的后缀单独成段时，浏览器会在全角冒号前插入空格。
  return (
    <div ref={rowRef} className={styles.row}>
      {subject.status === "open" ? (
        <Button icon={<BadgeCheck size={16} />} busy={pendingAction === "review"} aria-label={m.actionFor(reviewText, label)} onClick={() => submit("review")}>
          {reviewText}
        </Button>
      ) : null}
      {subject.review === null ? null : (
        <Button icon={<Undo2 size={16} />} busy={pendingAction === "unreview"} aria-label={m.actionFor(unreviewText, label)} onClick={() => submit("unreview")}>
          {unreviewText}
        </Button>
      )}
    </div>
  );
}

type Editing =
  | { kind: "release"; focus: CorrectableField | null; reason: string | null }
  | { kind: "track"; trackId: string; trackTitle: string; focus: TrackCorrectableField; reason: string | null };

/**
 * 字段问题的处理：头部一个“编辑发行信息”（一次改完，与专辑详情里的同一个对话框）；每个字段行一个铅笔图标，
 * 打开对应的对话框并定位到这个字段（带金色框）：曲目字段打开那首曲目的“修正曲目信息”，发行字段打开编辑发行信息；不能人工修改的字段没有铅笔。
 * 可以核对的字段也有铅笔：核对只是确认当前值，值不对时要能直接改。保存成功后问题页重新读取，结果提示在详情上方。
 */
export function useFieldIssueActions({ release, commands, refresh }: { release: ReleaseRef; commands: ReleaseCommands; refresh: () => Promise<unknown> | void }) {
  const m = useMessages(governanceMessages);
  const [editing, setEditing] = useState<Editing | null>(null);
  const open = (next: Editing) => {
    commands.dismiss();
    setEditing(next);
  };
  return {
    header: (
      <Button icon={<PencilLine size={16} />} onClick={() => open({ kind: "release", focus: null, reason: null })}>
        {m.erTitleButton}
      </Button>
    ),
    field: (field: FieldIssueDTO) => {
      const reason = field.reason_code === null ? null : reasonCodeLabel(field.reason_code);
      if (field.track_id !== null && field.track_id !== undefined) {
        // 曲目上不能人工修改的字段（时长、ISRC 等）没有铅笔，只能核对。
        const trackField = trackCorrectableFieldOf(field.field);
        if (trackField === null) return null;
        const trackId = field.track_id;
        const trackTitle = field.track_title ?? "";
        const name = trackFieldLabels[trackField] ?? trackField;
        return (
          <Button
            variant="icon"
            icon={<PencilLine size={16} />}
            label={m.iaEditTrackLabel(trackTitle, name)}
            tooltip={m.iaEditTrackTip}
            onClick={() => open({ kind: "track", trackId, trackTitle, focus: trackField, reason })}
          />
        );
      }
      const target = correctableFieldOf(field.field);
      if (target === null) return null;
      return (
        <Button
          variant="icon"
          icon={<PencilLine size={16} />}
          label={m.iaEditReleaseLabel(correctionFieldLabels[target])}
          tooltip={m.iaEditReleaseTip}
          onClick={() => open({ kind: "release", focus: target, reason })}
        />
      );
    },
    dialog: (
      <>
        <EditReleaseDialog
          open={editing?.kind === "release"}
          release={{ id: release.release_id, title: release.title }}
          commands={commands}
          focusField={editing?.kind === "release" ? editing.focus : null}
          focusReason={editing?.kind === "release" ? editing.reason : null}
          onClose={() => setEditing(null)}
        />
        {editing?.kind === "track" ? (
          <EditTrackDialog trackId={editing.trackId} trackTitle={editing.trackTitle} focusField={editing.focus} focusReason={editing.reason} refresh={refresh} onClose={() => setEditing(null)} />
        ) : null}
      </>
    ),
  };
}

/**
 * 识别不了的“重新查询”、修正搁置的“重新修正”：受理后弹出说明，结果由后台写回；问题列表与这个版本的问题随后重读。
 * 重新修正同一次点击沿用同一个幂等键。
 */
export function RecoveryAction({ releaseId, issue }: { releaseId: string; issue: "unidentified" | "correction_shelved" }) {
  const m = useMessages(governanceMessages);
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
  useMutationToast(recheck, { success: { tone: "info", message: m.iaRecheckQueued } });
  useMutationToast(retry, { success: (data) => ({ tone: "info", message: data.count === 0 ? m.iaNoShelved : m.iaRetryQueued }) });
  const mutation = issue === "unidentified" ? recheck : retry;
  const label = issue === "unidentified" ? m.iaRecheck : m.iaRetryCorrect;
  return (
    <Button icon={<RotateCcw size={16} />} busy={mutation.isPending} disabled={mutation.isSuccess} onClick={() => mutation.mutate()}>
      {mutation.isSuccess ? (issue === "unidentified" ? m.iaRecheckDone : m.iaRetryDone) : label}
    </Button>
  );
}

