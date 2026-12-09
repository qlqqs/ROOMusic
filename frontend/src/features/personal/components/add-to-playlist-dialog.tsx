import { useId, useState } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, LoadFailure, ModalDialog, Skeleton } from "../../../shared/ui";
import { PERSONAL_TRACK_LIMIT, type PlaylistSummaryDTO } from "../api/decoders";
import { useAddToPlaylist, usePlaylistPicker, usePlaylistsContainingTrack } from "../hooks/use-playlists";
import { addedText, playlistFailureMessages } from "../playlist-text";
import { CreatePlaylistForm } from "./create-playlist-dialog";
import styles from "./personal-dialog.module.css";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

type AddToPlaylistDialogProps = {
  open: boolean;
  /** 要加入的曲目（打开时的快照，保持顺序）。 */
  trackIds: readonly string[];
  /** 加入的是什么，写在标题下面，例如“《曲名》”“这张专辑的 12 首”。 */
  subject: string;
  /** 加入成功：对话框关闭，提示由打开它的地方显示在原处。 */
  onAdded: (message: string) => void;
  onClose: () => void;
};

/**
 * “添加到歌单…”：歌单按最近修改倒序，一首时已包含它的歌单标“已在歌单里”；可以直接新建歌单并加入。
 * 一次只加入一个歌单，提交中不能关闭；结果不确定时“重试”沿用同一个请求。
 */
export function AddToPlaylistDialog({ open, trackIds, subject, onAdded, onClose }: AddToPlaylistDialogProps) {
  const m = useMessages(personalMessages);
  const titleId = useId();
  const [pending, setPending] = useState(false);
  return (
    <ModalDialog
      open={open}
      titleId={titleId}
      size="md"
      onRequestClose={() => {
        if (!pending) onClose();
      }}
    >
      <DialogHeader titleId={titleId} title={m.addToPlaylistTitle} description={subject} onClose={onClose} closeDisabled={pending} />
      <AddToPlaylistBody trackIds={trackIds} onAdded={onAdded} onClose={onClose} onPendingChange={setPending} />
    </ModalDialog>
  );
}

type BodyProps = Pick<AddToPlaylistDialogProps, "trackIds" | "onAdded" | "onClose"> & { onPendingChange: (pending: boolean) => void };

function AddToPlaylistBody({ trackIds, onAdded, onClose, onPendingChange }: BodyProps) {
  const m = useMessages(personalMessages);
  const [creating, setCreating] = useState(false);
  const single = trackIds.length === 1;
  if (creating) {
    return (
      <CreatePlaylistForm
        initialName=""
        trackIds={trackIds}
        submitLabel={m.createAndAdd}
        secondary={(busy) => (
          <Button onClick={() => setCreating(false)} disabled={busy}>
            {m.back}
          </Button>
        )}
        onPendingChange={onPendingChange}
        onCreated={(result) => onAdded(single ? m.createdAndAdded(result.playlist.name) : m.createdAndAddedCount(result.playlist.name, result.added_count))}
      />
    );
  }
  return <PlaylistChoices trackIds={trackIds} onAdded={onAdded} onClose={onClose} onCreate={() => setCreating(true)} onPendingChange={onPendingChange} />;
}

function PlaylistChoices({ trackIds, onAdded, onClose, onCreate, onPendingChange }: BodyProps & { onCreate: () => void }) {
  const m = useMessages(personalMessages);
  const single = trackIds.length === 1;
  const picker = usePlaylistPicker();
  const containing = usePlaylistsContainingTrack(single ? (trackIds[0] ?? null) : null);
  const add = useAddToPlaylist();
  const [chosen, setChosen] = useState<string | null>(null);
  const pending = add.state.status === "pending";
  // 系统维护的歌单（每日推荐）不能加歌，不列出来。
  const playlists = picker.data?.pages.flatMap((page) => page.data.items).filter((playlist) => playlist.system_kind === null) ?? [];
  const succeeded = (playlist: PlaylistSummaryDTO) => (result: { added_count: number; existing_count: number }) => {
    onPendingChange(false);
    onAdded(addedText(playlist.name, result, single));
  };
  function choose(playlist: PlaylistSummaryDTO) {
    if (pending) return;
    setChosen(playlist.id);
    onPendingChange(true);
    add.run(
      { playlistId: playlist.id, expectedRevision: playlist.revision, trackIds },
      {
        onSucceeded: succeeded(playlist),
        onFailed: (error) => {
          onPendingChange(false);
          // 歌单刚改过：重新读列表拿到新的版本，用户再选一次。
          if (isHttpFailure(failureOf(error), 409, "revision_conflict")) void picker.refetch();
        },
      },
    );
  }
  function retry() {
    const playlist = playlists.find((item) => item.id === chosen);
    if (playlist === undefined) return;
    onPendingChange(true);
    add.retry({ onSucceeded: succeeded(playlist), onFailed: () => onPendingChange(false) });
  }
  return (
    <>
      <DialogBody>
        {picker.data === undefined ? (
          picker.isError ? (
            <LoadFailure error={picker.error} onRetry={picker.refetch} title={m.loadPlaylistsFailed} />
          ) : (
            <Skeleton label={m.loadingPlaylists} lines={3} />
          )
        ) : playlists.length === 0 ? (
          <p>{m.noPlaylists}</p>
        ) : (
          <ul className={styles.list} aria-label={m.playlists}>
            {playlists.map((playlist) => {
              const present = containing.data?.has(playlist.id) === true;
              const full = playlist.track_count >= PERSONAL_TRACK_LIMIT;
              const state = present ? m.alreadyIn : full ? m.full : null;
              return (
                <li key={playlist.id}>
                  <button
                    type="button"
                    className={styles.option}
                    disabled={state !== null || (pending && chosen !== playlist.id)}
                    aria-busy={pending && chosen === playlist.id ? true : undefined}
                    onClick={() => choose(playlist)}
                  >
                    <span className={styles.optionName}>{playlist.name}</span>
                    <span className={styles.optionMeta}>
                      {m.trackCount(playlist.track_count)}{state === null ? "" : ` · ${state}`}
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
        )}
        {picker.hasNextPage ? (
          <span className={styles.more}>
            <Button busy={picker.isFetchingNextPage} onClick={() => void picker.fetchNextPage()}>
              {picker.isFetchingNextPage ? m.loadingEllipsis : m.morePlaylists}
            </Button>
          </span>
        ) : null}
        {add.state.status === "failed" ? (
          <FailureNotice
            error={add.state.error}
            context="write"
            messages={playlistFailureMessages()}
            action={add.state.uncertain ? <Button onClick={retry}>{m.retry}</Button> : undefined}
          />
        ) : null}
      </DialogBody>
      <DialogFooter>
        <Button onClick={onClose} disabled={pending}>
          {m.cancel}
        </Button>
        <Button variant="primary" disabled={pending} onClick={onCreate}>
          {m.newPlaylist}
        </Button>
      </DialogFooter>
    </>
  );
}
