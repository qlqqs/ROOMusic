import { Check, Pencil, Trash2, Upload, X } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { failureOf } from "../../../shared/api";
import { Button, ConfirmDialog, DialogBody, DialogHeader, FailureNotice, Input, Meter, ModalDialog, QueryFailure } from "../../../shared/ui";
import { useSettingsTarget } from "../components/settings-target";
import { IR_ACCEPT, type IrFile } from "./api";
import { useIrFileActions, useIrFiles } from "./hooks";
import styles from "./convolution.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

const uploadMessages = {
  get ir_format_unsupported() { return messagesFor(playerMessages).irIrFormatUnsupported; },
  get ir_decode_failed() { return messagesFor(playerMessages).irIrDecodeFailed; },
  get ir_too_large() { return messagesFor(playerMessages).irIrTooLarge; },
  get ir_limit_reached() { return messagesFor(playerMessages).irIrLimitReached; },
};

function irName(text: string): string | null {
  const name = text.trim();
  return name === "" || [...name].length > 64 ? null : name;
}

/** 默认名称：文件名去掉扩展名，过长截断。 */
function nameOfFile(fileName: string): string {
  const stem = fileName.replace(/\.[^.]+$/, "").trim();
  return [...(stem === "" ? fileName : stem)].slice(0, 64).join("");
}

export function rateLabel(sampleRate: number): string {
  const khz = sampleRate / 1000;
  return `${Number.isInteger(khz) ? khz : khz.toFixed(1)} kHz`;
}

function IrRow({ file, onDelete }: { file: IrFile; onDelete: () => void }) {
  const m = useMessages(playerMessages);
  const { rename } = useIrFileActions();
  const [editing, setEditing] = useState<string | null>(null);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const name = editing === null ? null : irName(editing);
    if (name === null) return;
    if (name === file.name) {
      setEditing(null);
      return;
    }
    rename.mutate({ irId: file.irId, name }, { onSuccess: () => setEditing(null) });
  };
  if (editing !== null) {
    return (
      <li className={styles.row}>
        <form className={styles.inline} onSubmit={submit}>
          <Input compact aria-label={m.irName} value={editing} maxLength={64} autoFocus onChange={(event) => setEditing(event.target.value)} />
          <Button variant="icon" type="submit" icon={<Check size={16} />} label={m.saveName} busy={rename.isPending} />
          <Button variant="icon" icon={<X size={16} />} label={m.cancel} onClick={() => setEditing(null)} />
        </form>
        {rename.isError ? <FailureNotice error={rename.error} context="write" /> : null}
      </li>
    );
  }
  return (
    <li className={styles.row}>
      <div className={styles.text}>
        <span className={styles.name}>{file.name}</span>
        <span className={styles.meta}>{m.irMeta(rateLabel(file.sampleRate), file.channels, file.taps)}</span>
      </div>
      <Button variant="icon" icon={<Pencil size={16} />} label={m.rename} onClick={() => setEditing(file.name)} />
      <Button variant="icon" icon={<Trash2 size={16} />} label={m.delete} onClick={onDelete} />
    </li>
  );
}

function IrFilesBody() {
  const m = useMessages(playerMessages);
  const files = useIrFiles();
  const { upload, progress, cancelUpload, remove } = useIrFileActions();
  const inUse = useSettingsTarget().settings.convolution.irId;
  const [deleting, setDeleting] = useState<IrFile | null>(null);
  const [uploading, setUploading] = useState<string | null>(null);
  const picker = useRef<HTMLInputElement>(null);
  const failure = upload.isError ? failureOf(upload.error) : null;
  const pick = (file: File | undefined) => {
    if (file === undefined) return;
    setUploading(file.name);
    upload.mutate({ name: nameOfFile(file.name), file });
  };
  return (
    <div className={styles.body}>
      {files.isError ? <QueryFailure query={files} /> : null}
      {files.data?.length === 0 ? <p className={styles.meta}>{m.noIrFiles}</p> : null}
      <ul className={styles.list}>
        {files.data?.map((file) => <IrRow key={file.irId} file={file} onDelete={() => setDeleting(file)} />)}
      </ul>
      {upload.isPending ? (
        <div className={styles.progress}>
          <span className={styles.name}>{uploading}</span>
          <span className={styles.bar}><Meter label={m.uploadProgress} value={progress} max={1} /></span>
          <span className={styles.meta}>{Math.round(progress * 100)}%</span>
          <Button variant="icon" icon={<X size={16} />} label={m.cancelUpload} onClick={cancelUpload} />
        </div>
      ) : null}
      {upload.isError && failure?.kind !== "aborted" ? (
        <FailureNotice error={upload.error} context="write" messages={failure?.kind === "http" && failure.code === "ir_cfg_invalid" ? { ir_cfg_invalid: failure.message } : uploadMessages} />
      ) : null}
      <div className={styles.actions}>
        <input
          ref={picker}
          type="file"
          accept={IR_ACCEPT}
          hidden
          onChange={(event) => {
            pick(event.target.files?.[0]);
            event.target.value = "";
          }}
        />
        <Button icon={<Upload size={16} />} disabled={upload.isPending} onClick={() => picker.current?.click()}>{m.upload}</Button>
      </div>
      <ConfirmDialog
        open={deleting !== null}
        title={m.deleteIrFile}
        confirmLabel={m.delete}
        pending={remove.isPending}
        error={remove.isError ? <FailureNotice error={remove.error} context="write" /> : undefined}
        onConfirm={() => deleting !== null && remove.mutate(deleting.irId, { onSuccess: () => setDeleting(null) })}
        onCancel={() => {
          remove.reset();
          setDeleting(null);
        }}
      >
        {m.deleteIrBody(deleting?.name ?? "", deleting !== null && deleting.irId === inUse)}
      </ConfirmDialog>
    </div>
  );
}

/** IR 文件管理：上传、改名、删除。 */
export function IrFilesDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const titleId = useId();
  return (
    <ModalDialog open={open} titleId={titleId} size="md" onRequestClose={onClose}>
      <DialogHeader titleId={titleId} title={m.irFiles} onClose={onClose} />
      <DialogBody>{open ? <IrFilesBody /> : null}</DialogBody>
    </ModalDialog>
  );
}
