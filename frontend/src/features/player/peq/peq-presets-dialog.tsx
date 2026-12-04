import { Check, Pencil, Trash2, X } from "lucide-react";
import { type FormEvent, useId, useState } from "react";
import { Button, ConfirmDialog, DialogBody, DialogHeader, FailureNotice, Input, ModalDialog, QueryFailure } from "../../../shared/ui";
import type { PeqPreset } from "./api";
import type { PeqDocument } from "./document";
import { usePeqPresetActions, usePeqPresets } from "./hooks";
import styles from "./peq.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

const presetMessages = { get peq_preset_name_taken() { return messagesFor(playerMessages).presetPeqPresetNameTaken; }, get peq_preset_limit() { return messagesFor(playerMessages).presetPeqPresetLimit; } };

function presetName(text: string): string | null {
  const name = text.trim();
  return name === "" || [...name].length > 64 ? null : name;
}

function PresetRow({ preset, onApply, onDelete }: { preset: PeqPreset; onApply: () => void; onDelete: () => void }) {
  const m = useMessages(playerMessages);
  const { rename } = usePeqPresetActions();
  const [editing, setEditing] = useState<string | null>(null);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const name = editing === null ? null : presetName(editing);
    if (name === null) return;
    if (name === preset.name) {
      setEditing(null);
      return;
    }
    rename.mutate({ presetId: preset.presetId, name }, { onSuccess: () => setEditing(null) });
  };
  if (editing !== null) {
    return (
      <li className={styles.presetRow}>
        <form className={styles.rename} onSubmit={submit}>
          <Input compact aria-label={m.presetName} value={editing} maxLength={64} autoFocus onChange={(event) => setEditing(event.target.value)} />
          <Button variant="icon" type="submit" icon={<Check size={16} />} label={m.saveName} busy={rename.isPending} />
          <Button variant="icon" icon={<X size={16} />} label={m.cancel} onClick={() => setEditing(null)} />
        </form>
        {rename.isError ? <FailureNotice error={rename.error} context="write" messages={presetMessages} /> : null}
      </li>
    );
  }
  return (
    <li className={styles.presetRow}>
      <span className={styles.presetName}>{preset.name}</span>
      <Button onClick={onApply}>{m.apply}</Button>
      <Button variant="icon" icon={<Pencil size={16} />} label={m.rename} onClick={() => setEditing(preset.name)} />
      <Button variant="icon" icon={<Trash2 size={16} />} label={m.delete} onClick={onDelete} />
    </li>
  );
}

/** 预设：套用、改名、删除，把当前参数存为预设。 */
export function PeqPresetsDialog({ open, current, onApply, onClose }: { open: boolean; current: PeqDocument; onApply: (peq: PeqDocument) => void; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const titleId = useId();
  return (
    <ModalDialog open={open} titleId={titleId} size="md" onRequestClose={onClose}>
      <DialogHeader titleId={titleId} title={m.presets} onClose={onClose} />
      <DialogBody>
        <PresetsBody current={current} onApply={onApply} />
      </DialogBody>
    </ModalDialog>
  );
}

function PresetsBody({ current, onApply }: { current: PeqDocument; onApply: (peq: PeqDocument) => void }) {
  const m = useMessages(playerMessages);
  const presets = usePeqPresets();
  const { create, remove } = usePeqPresetActions();
  const [name, setName] = useState("");
  const [deleting, setDeleting] = useState<PeqPreset | null>(null);
  const save = (event: FormEvent) => {
    event.preventDefault();
    const valid = presetName(name);
    if (valid === null) return;
    create.mutate({ name: valid, peq: current }, { onSuccess: () => setName("") });
  };
  return (
    <div className={styles.panelBody}>
      {presets.isError ? <QueryFailure query={presets} /> : null}
      <ul className={styles.list}>
        {presets.data?.map((preset) => (
          <PresetRow
            key={preset.presetId}
            preset={preset}
            onApply={() => onApply({ ...preset.peq, source: { kind: "preset", presetId: preset.presetId, name: preset.name } })}
            onDelete={() => setDeleting(preset)}
          />
        ))}
      </ul>
      <form className={styles.rename} onSubmit={save}>
        <Input compact aria-label={m.newPresetName} placeholder={m.saveAsPreset} value={name} maxLength={64} onChange={(event) => setName(event.target.value)} />
        <Button type="submit" busy={create.isPending} disabled={presetName(name) === null}>{m.save}</Button>
      </form>
      {create.isError ? <FailureNotice error={create.error} context="write" messages={presetMessages} /> : null}
      <ConfirmDialog
        open={deleting !== null}
        title={m.deletePreset}
        confirmLabel={m.delete}
        pending={remove.isPending}
        error={remove.isError ? <FailureNotice error={remove.error} context="write" /> : undefined}
        onConfirm={() => deleting !== null && remove.mutate(deleting.presetId, { onSuccess: () => setDeleting(null) })}
        onCancel={() => {
          remove.reset();
          setDeleting(null);
        }}
      >
        {m.deleteNamedShort(deleting?.name ?? "")}
      </ConfirmDialog>
    </div>
  );
}
