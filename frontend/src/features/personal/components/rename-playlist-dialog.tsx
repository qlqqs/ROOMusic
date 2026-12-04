import { type FormEvent, useId, useState } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, TextField } from "../../../shared/ui";
import type { PlaylistRenamedDTO } from "../api/decoders";
import type { CommandCallbacks, CommandState } from "../hooks/use-idempotent-command";
import { normalizePlaylistName, playlistNameProblem } from "../playlist-name";
import { playlistFailureMessages } from "../playlist-text";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

type RenameCommand = {
  state: CommandState;
  run: (input: { expectedRevision: number; name: string }, callbacks?: CommandCallbacks<PlaylistRenamedDTO>) => void;
  retry: (callbacks?: CommandCallbacks<PlaylistRenamedDTO>) => void;
  dismiss: () => void;
};

type RenamePlaylistDialogProps = {
  open: boolean;
  name: string;
  revision: number;
  command: RenameCommand;
  onClose: () => void;
};

/** 改名：名字规则与新建相同；提交中不能关闭，失败留在对话框里。 */
export function RenamePlaylistDialog({ open, name, revision, command, onClose }: RenamePlaylistDialogProps) {
  const m = useMessages(personalMessages);
  const titleId = useId();
  const pending = command.state.status === "pending";
  const close = () => {
    command.dismiss();
    onClose();
  };
  return (
    <ModalDialog
      open={open}
      titleId={titleId}
      size="md"
      onRequestClose={() => {
        if (!pending) close();
      }}
    >
      <DialogHeader titleId={titleId} title={m.renameTitle} onClose={close} closeDisabled={pending} />
      <RenameForm name={name} revision={revision} command={command} onDone={close} />
    </ModalDialog>
  );
}

function RenameForm({ name: initial, revision, command, onDone }: { name: string; revision: number; command: RenameCommand; onDone: () => void }) {
  const m = useMessages(personalMessages);
  const [name, setName] = useState(initial);
  const [showProblem, setShowProblem] = useState(false);
  const problem = playlistNameProblem(name);
  const pending = command.state.status === "pending";
  function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    if (problem !== null) {
      setShowProblem(true);
      return;
    }
    command.run({ expectedRevision: revision, name: normalizePlaylistName(name) }, { onSucceeded: onDone });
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
            if (command.state.status === "failed") command.dismiss();
          }}
        />
        {command.state.status === "failed" ? (
          <FailureNotice
            error={command.state.error}
            context="write"
            messages={playlistFailureMessages()}
            action={command.state.uncertain ? <Button onClick={() => command.retry({ onSucceeded: onDone })}>{m.retry}</Button> : undefined}
          />
        ) : null}
      </DialogBody>
      <DialogFooter>
        <Button onClick={onDone} disabled={pending}>
          {m.cancel}
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? m.saving : m.save}
        </Button>
      </DialogFooter>
    </form>
  );
}
