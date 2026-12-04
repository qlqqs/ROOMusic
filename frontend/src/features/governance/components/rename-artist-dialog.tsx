import { type FormEvent, useId, useRef, useState } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, ModalDialog, TextField } from "../../../shared/ui";
import type { ArtistCommands, ArtistTarget } from "../hooks/use-artist-commands";
import { ArtistDialogFailure } from "./artist-command-notice";
import styles from "./artist-dialog.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

/** 主名的上限（UTF-8 字节，与署名原文的上限一致）。 */
const MAX_ARTIST_NAME_BYTES = 4096;

type RenameTarget = ArtistTarget & { revision: number; nameSource: "auto" | "manual" };

type RenameArtistDialogProps = { open: boolean; artist: RenameTarget; commands: ArtistCommands; onClose: () => void };

/**
 * 修改主名（管理员）：写一个主名，或在已经改过时改回按最常见的写法自动显示。原来的名字仍然能搜到。
 * 名字只去掉首尾空白；和别的艺人同名也可以（不会因此合并）。可以从操作记录撤销（M7 G）。
 */
export function RenameArtistDialog({ open, artist, commands, onClose }: RenameArtistDialogProps) {
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const pending = commands.state.status === "pending" && commands.state.command.kind === "rename";
  return (
    <ModalDialog open={open} titleId={titleId} initialFocus={headingRef} size="lg" onRequestClose={() => (pending ? undefined : onClose())}>
      <RenameForm titleId={titleId} headingRef={headingRef} artist={artist} commands={commands} onClose={onClose} />
    </ModalDialog>
  );
}

function RenameForm({ titleId, headingRef, artist, commands, onClose }: Omit<RenameArtistDialogProps, "open"> & { titleId: string; headingRef: React.RefObject<HTMLHeadingElement | null> }) {
  const m = useMessages(governanceMessages);
  const [mode, setMode] = useState<"set" | "auto">("set");
  const [draft, setDraft] = useState(artist.name);
  const [error, setError] = useState<string | null>(null);
  const radioName = useId();
  const state = commands.state;
  const pending = state.status === "pending" && state.command.kind === "rename";
  const failed = state.status === "failed" && state.command.kind === "rename" && state.command.artist.id === artist.id ? state : null;

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (failed?.uncertain) {
      commands.retry({ onSucceeded: onClose });
      return;
    }
    if (mode === "auto") {
      commands.submit({ kind: "rename", artist: { id: artist.id, name: artist.name }, revision: artist.revision, name: { mode: "auto" } }, { onSucceeded: onClose });
      return;
    }
    const name = draft.trim();
    if (name === "" || new TextEncoder().encode(name).length > MAX_ARTIST_NAME_BYTES || /\p{Cc}/u.test(name)) {
      setError(m.rnNameError);
      return;
    }
    setError(null);
    commands.submit({ kind: "rename", artist: { id: artist.id, name: artist.name }, revision: artist.revision, name: { mode: "set", name } }, { onSucceeded: onClose });
  };

  return (
    <form onSubmit={submit}>
      <DialogHeader titleId={titleId} title={m.rnTitle} headingRef={headingRef} onClose={() => { commands.dismiss(); onClose(); }} closeDisabled={pending} />
      <DialogBody>
        {artist.nameSource === "manual" ? (
          <fieldset className={styles.section} disabled={pending}>
            <legend className={styles.legend}>{m.rnMain}</legend>
            <label className={styles.option}>
              <input type="radio" name={radioName} checked={mode === "set"} onChange={() => setMode("set")} />
              <span className={styles.optionText}>{m.rnUse}</span>
            </label>
            <label className={styles.option}>
              <input type="radio" name={radioName} checked={mode === "auto"} onChange={() => setMode("auto")} />
              <span className={styles.optionText}>{m.rnAuto}</span>
            </label>
          </fieldset>
        ) : null}
        {mode === "set" ? (
          <div className={styles.nameField}>
            <TextField label={m.rnMain} type="text" autoComplete="off" value={draft} error={error} disabled={pending} onChange={(event) => setDraft(event.target.value)} />
          </div>
        ) : null}
      </DialogBody>
      <DialogFooter
        divided
        notes={
          <>
            <p className={styles.hint}>{m.rnHint}</p>
            <ArtistDialogFailure state={state} kind="rename" />
          </>
        }
      >
        <Button
          onClick={() => {
            commands.dismiss();
            onClose();
          }}
          disabled={pending}
        >
          {m.cancel}
        </Button>
        <Button type="submit" variant="primary" busy={pending}>
          {pending ? m.saving : failed?.uncertain ? m.retrySave : m.save}
        </Button>
      </DialogFooter>
    </form>
  );
}
