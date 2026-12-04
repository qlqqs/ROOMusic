import { type FormEvent, type ReactNode, useEffect, useEffectEvent, useId, useState } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, TextField } from "../../../shared/ui";
import type { PlaylistCreatedDTO } from "../api/decoders";
import { useCreatePlaylist } from "../hooks/use-playlists";
import { normalizePlaylistName, playlistNameProblem } from "../playlist-name";
import { playlistFailureMessages } from "../playlist-text";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

type CreatePlaylistFormProps = {
  initialName: string;
  trackIds: readonly string[];
  submitLabel: string;
  /** 表单下方的另一个按钮（“取消”或“返回”）；提交中由调用方禁用。 */
  secondary: (pending: boolean) => ReactNode;
  onCreated: (result: PlaylistCreatedDTO) => void;
  /** 提交中的变化：对话框据此在提交中忽略 Esc。 */
  onPendingChange?: ((pending: boolean) => void) | undefined;
};

/**
 * 新建歌单的表单：只要名字（必填，最多 100 个字，可以重名）。曲目与新建在同一个请求里，不会建成空歌单后第二步失败。
 * 结果不确定时“重试”沿用同一个请求；改了名字再提交就是新的一次。
 */
export function CreatePlaylistForm({ initialName, trackIds, submitLabel, secondary, onCreated, onPendingChange }: CreatePlaylistFormProps) {
  const m = useMessages(personalMessages);
  const create = useCreatePlaylist();
  const [name, setName] = useState(initialName);
  const [showProblem, setShowProblem] = useState(false);
  const problem = playlistNameProblem(name);
  const pending = create.state.status === "pending";
  const reportPending = useEffectEvent((value: boolean) => onPendingChange?.(value));
  useEffect(() => {
    reportPending(pending);
    return () => reportPending(false);
  }, [pending]);
  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    if (problem !== null) {
      setShowProblem(true);
      return;
    }
    create.run({ name: normalizePlaylistName(name), trackIds }, { onSucceeded: onCreated });
  }
  return (
    <form onSubmit={submit} noValidate>
      <DialogBody>
        <TextField
          label={m.name}
          value={name}
          autoComplete="off"
          error={showProblem ? problem : null}
          onChange={(event) => {
            setName(event.target.value);
            if (create.state.status === "failed") create.dismiss();
          }}
        />
        {create.state.status === "failed" ? (
          <FailureNotice
            error={create.state.error}
            context="write"
            messages={playlistFailureMessages()}
            action={create.state.uncertain ? <Button onClick={() => create.retry({ onSucceeded: onCreated })}>{m.retry}</Button> : undefined}
          />
        ) : null}
      </DialogBody>
      <DialogFooter>
        {secondary(pending)}
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? m.creating : submitLabel}
        </Button>
      </DialogFooter>
    </form>
  );
}

type CreatePlaylistDialogProps = {
  open: boolean;
  title: string;
  initialName?: string;
  /** 新建时一起放进去的曲目（已去重，保持顺序）；只建空歌单时省略。 */
  trackIds?: readonly string[];
  submitLabel: string;
  onCreated: (result: PlaylistCreatedDTO) => void;
  onClose: () => void;
};

const noTracks: readonly string[] = [];

/** 新建歌单的对话框（歌单页的“新建歌单”、队列的“存为歌单”）。提交中不能关闭。 */
export function CreatePlaylistDialog({ open, title, initialName = "", trackIds = noTracks, submitLabel, onCreated, onClose }: CreatePlaylistDialogProps) {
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
      <DialogHeader titleId={titleId} title={title} onClose={onClose} closeDisabled={pending} />
      <CreatePlaylistForm
        initialName={initialName}
        trackIds={trackIds}
        submitLabel={submitLabel}
        secondary={(busy) => (
          <Button onClick={onClose} disabled={busy}>
            {m.cancel}
          </Button>
        )}
        onCreated={onCreated}
        onPendingChange={setPending}
      />
    </ModalDialog>
  );
}
