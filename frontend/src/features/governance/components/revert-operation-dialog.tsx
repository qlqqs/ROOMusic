import { formatDateTime } from "../../../shared/lib/time";
import { ConfirmDialog, FailureNotice } from "../../../shared/ui";
import type { OperationItemDTO } from "../api/decoders";
import { operationTypeLabel, revertLines } from "../change-summary";
import type { ReleaseCommands, ReleaseIntent, ReleaseTarget } from "../hooks/use-release-commands";
import { governanceFailureMessages } from "./governance-messages";
import styles from "./revert-operation-dialog.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type RevertIntent = Extract<ReleaseIntent, { kind: "revert" }>;

type RevertOperationDialogProps = {
  /** 要撤销的记录；null 表示对话框关闭。 */
  item: OperationItemDTO | null;
  /**
   * 页面正在显示的版本（专辑详情里的“修改记录”）：撤销专辑目标的记录（默认版本）之后页面继续显示它。
   * 操作记录页没有“当前版本”，不传：它不跟随导航，命令的目标就是这张专辑（只用来写提示）。
   */
  current?: ReleaseTarget | undefined;
  commands: ReleaseCommands;
  onClose: () => void;
};

/**
 * 撤销这条记录的命令。归组调整撤销之后版本回到原来的专辑（记录里的原组），页面据此跟过去；操作记录页不跟随。
 * 目标是专辑的记录（默认版本）撤销之后专辑不变，页面继续显示当前版本。
 */
function revertIntentOf(item: OperationItemDTO, current: ReleaseTarget | undefined): RevertIntent | null {
  // 艺人的合并、改名、忽略候选（M7 G）：目标是艺人，不跟随页面导航。
  if (item.artist !== null && item.artist !== undefined) return { kind: "revert", release: { id: item.artist.id, title: item.artist.name }, operationId: item.id, subject: "artist" };
  if (item.release === null && item.album !== null) {
    return { kind: "revert", release: current ?? { id: item.album.id, title: item.album.title }, operationId: item.id, subject: "default", returnGroupId: item.album.id };
  }
  if (item.release === null) return null;
  const release = { id: item.release.id, title: item.release.title };
  if (item.changes?.kind === "release_group_change") {
    return { kind: "revert", release, operationId: item.id, subject: "group", returnGroupId: item.changes.from.group_id };
  }
  if (item.changes?.kind === "release_issue_review") return { kind: "revert", release, operationId: item.id, subject: "review" };
  if (item.changes?.kind === "release_merge" || item.changes?.kind === "release_auto_merge") return { kind: "revert", release, operationId: item.id, subject: "merge" };
  if (item.changes?.kind === "release_claim") {
    return { kind: "revert", release, operationId: item.id, subject: "claim", returnGroupId: item.changes.previous_group_id };
  }
  return { kind: "revert", release, operationId: item.id, subject: item.changes === null ? "other" : "correct" };
}

const titles = {
  get release_correction() { return messagesFor(governanceMessages).rtCorrection; },
  get release_group_change() { return messagesFor(governanceMessages).rtGroupChange; },
  get release_group_default() { return messagesFor(governanceMessages).rtGroupDefault; },
  get release_issue_review() { return messagesFor(governanceMessages).rtReview; },
  get release_claim() { return messagesFor(governanceMessages).rtClaim; },
  get release_merge() { return messagesFor(governanceMessages).rtMerge; },
  get release_auto_merge() { return messagesFor(governanceMessages).rtAutoMerge; },
  get local_model_grouping() { return messagesFor(governanceMessages).rtModelGrouping; },
  get model_correction() { return messagesFor(governanceMessages).rtModelCorrection; },
  get release_auto_correction() { return messagesFor(governanceMessages).rtAutoCorrection; },
  get track_correction() { return messagesFor(governanceMessages).rtTrackCorrection; },
  get track_auto_correction() { return messagesFor(governanceMessages).rtTrackAuto; },
  get release_external_artwork() { return messagesFor(governanceMessages).rtArtwork; },
  get track_external_lyrics() { return messagesFor(governanceMessages).rtLyrics; },
  get artist_external_artwork() { return messagesFor(governanceMessages).rtArtistArtwork; },
  get artist_external_bio() { return messagesFor(governanceMessages).rtArtistBio; },
  get artist_manual_image() { return messagesFor(governanceMessages).rtArtistImage; },
  get artist_manual_bio() { return messagesFor(governanceMessages).rtArtistBioEdit; },
  get artist_link() { return messagesFor(governanceMessages).rtArtistLink; },
  get release_external_description() { return messagesFor(governanceMessages).rtAlbumDescription; },
  get release_manual_description() { return messagesFor(governanceMessages).rtDescriptionEdit; },
  get external_link() { return messagesFor(governanceMessages).rtLink; },
  get artist_merge() { return messagesFor(governanceMessages).rtArtistMerge; },
  get artist_rename() { return messagesFor(governanceMessages).rtRename; },
  get artist_candidate_ignore() { return messagesFor(governanceMessages).rtCandidateIgnore; },
} as const;

/**
 * 撤销一条记录前确认，并写明会改回什么：撤销只恢复这一条记录改动的内容，也会留下一条自己的记录（它不能再被撤销，需要时重新修改）。
 * 结果不确定时对话框保持打开，“确认”变成用同一个幂等键“重试撤销”；成功或明确的拒绝（之后又有修改、已撤销……）关闭对话框，
 * 由页面上的提示说明结果，列表随刷新显示最新的“能不能撤销”。
 */
export function RevertOperationDialog({ item, current, commands, onClose }: RevertOperationDialogProps) {
  const m = useMessages(governanceMessages);
  const { state } = commands;
  const pending = state.status === "pending" && state.command.kind === "revert";
  const uncertainFailure = state.status === "failed" && state.command.kind === "revert" && state.uncertain ? state : null;

  const callbacks = {
    onSucceeded: onClose,
    onFailed: (_failure: unknown, uncertain: boolean) => {
      if (!uncertain) onClose();
    },
  };

  return (
    <ConfirmDialog
      open={item !== null}
      title={item === null || !(item.type in titles) ? m.rtDefault : titles[item.type as keyof typeof titles]}
      confirmLabel={uncertainFailure === null ? m.undo : m.retryUndo}
      pending={pending}
      error={
        uncertainFailure === null ? undefined : (
          <FailureNotice error={uncertainFailure.error} context="write" messages={governanceFailureMessages} title={m.outcomeUnknown} />
        )
      }
      onConfirm={() => {
        if (item === null) return;
        if (uncertainFailure !== null) {
          commands.retry(callbacks);
          return;
        }
        const intent = revertIntentOf(item, current);
        if (intent !== null) commands.submit(intent, callbacks);
      }}
      onCancel={() => {
        commands.dismiss();
        onClose();
      }}
    >
      {item === null ? null : (
        <>
          <p>
            {m.rtIntro(item.actor.username, formatDateTime(item.created_at), operationTypeLabel(item), item.artist !== null && item.artist !== undefined ? m.quoted(item.artist.name) : m.work((item.release ?? item.album)?.title ?? ""))}
          </p>
          <ul className={styles.lines}>
            {revertLines(item).map((line, index) => (
              <li key={index}>{line}</li>
            ))}
          </ul>
          <p>{m.rtFinal}</p>
        </>
      )}
    </ConfirmDialog>
  );
}
