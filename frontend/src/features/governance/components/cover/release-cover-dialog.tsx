import { ImagePlus, RotateCcw } from "lucide-react";
import { type DragEvent, useId, useState } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, ModalDialog, Skeleton, StatusTag, useToast } from "../../../../shared/ui";
import { Cover } from "../../../catalog";
import type { ArtworkDTO } from "../../../catalog/api/decoders";
import { type ArtworkChange, useReleaseArtworkWrite, useReleaseAttachments } from "../../hooks/use-release-artwork";
import { useMessages } from "../../../../shared/i18n";
import { governanceMessages } from "../../messages";
import { CoverPicker } from "./cover-picker";
import { LOCAL_KEY, useLocalImage } from "./local-image";
import { attachmentKey, coverTiles } from "./tiles";
import styles from "./release-cover-dialog.module.css";

export type CoverRelease = { id: string; title: string; artwork: ArtworkDTO | null };

/**
 * 更换封面：左边是现在的封面（标出没有封面或手动设定），右边是文件夹里的图片与“上传图片”格子；也可以把图片拖进对话框或粘贴。
 * 选一张后“设为封面”，双击直接设定；手动设过时左下角可以“恢复自动”。结果用顶部提示，带“撤销”。
 */
export function ReleaseCoverDialog({ release, open, onClose }: { release: CoverRelease; open: boolean; onClose: () => void }) {
  const titleId = useId();
  // 内容只在打开时挂载：关上再打开从头开始（不留上次的选择与本地图片），附图列表也重新读。
  return (
    <ModalDialog open={open} titleId={titleId} onRequestClose={onClose} size="lg">
      {open ? <CoverDialogContent release={release} titleId={titleId} onClose={onClose} /> : null}
    </ModalDialog>
  );
}

function CoverDialogContent({ release, titleId, onClose }: { release: CoverRelease; titleId: string; onClose: () => void }) {
  const m = useMessages(governanceMessages);
  const toast = useToast();
  const attachments = useReleaseAttachments(release.id, true);
  const write = useReleaseArtworkWrite(release.id, onClose);
  const [selected, setSelected] = useState<string | null>(null);
  const [drop, setDrop] = useState(false);
  const { local, take } = useLocalImage(
    true,
    (message) => toast.show({ key: `cover:${release.id}`, tone: "error", message }),
    () => setSelected(LOCAL_KEY),
  );
  const data = attachments.data;
  const items = data?.items ?? [];
  const tiles = coverTiles(items, local?.tile ?? null);
  const manualKey = data === undefined || data.manual_path === null ? null : (items.find((item) => item.path === data.manual_path) ?? null);
  const currentKey = manualKey === null ? null : attachmentKey(manualKey);
  const changeOf = (key: string): ArtworkChange | null => {
    if (key === LOCAL_KEY) return local === null ? null : { kind: "upload", file: local.file };
    const item = items.find((entry) => attachmentKey(entry) === key);
    return item === undefined ? null : { kind: "attachment", rootId: item.root_id, path: item.path };
  };
  const submit = (change: ArtworkChange | null) => {
    if (change === null || data === undefined || write.isPending) return;
    write.mutate({ change, revision: data.revision });
  };
  const onDrag = (event: DragEvent) => {
    if (![...event.dataTransfer.types].includes("Files")) return;
    event.preventDefault();
    setDrop(true);
  };
  const onDrop = (event: DragEvent) => {
    event.preventDefault();
    setDrop(false);
    const file = [...event.dataTransfer.files].find((item) => item.type.startsWith("image/"));
    if (file !== undefined) take(file);
  };
  const changed = selected !== null && selected !== currentKey;
  const manual = data !== undefined && data.manual_ref !== null;
  return (
    <>
      <DialogHeader titleId={titleId} title={m.coverTitle} onClose={onClose} />
      <DialogBody>
        <div
          className={styles.layout}
          data-drop={drop ? "" : undefined}
          onDragEnter={onDrag}
          onDragOver={onDrag}
          onDragLeave={(event) => {
            if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDrop(false);
          }}
          onDrop={onDrop}
        >
          {drop ? (
            <div className={styles.dropHint} aria-hidden="true">
              <ImagePlus size={32} strokeWidth={1.5} />
            </div>
          ) : null}
          <figure className={styles.now} aria-label={m.coverCurrent}>
            <span className={styles.nowFrame}>
              <Cover artwork={release.artwork} title={release.title} variant="card" />
            </span>
            <figcaption className={styles.caption}>
              {release.artwork === null ? <StatusTag tone="outline">{m.coverNone}</StatusTag> : manual ? <StatusTag tone="accent">{m.coverManual}</StatusTag> : null}
            </figcaption>
          </figure>
          <div className={styles.choices}>
            {attachments.isPending ? (
              <Skeleton label={m.coverLoading} lines={3} />
            ) : (
              <>
                {items.length === 0 && local === null ? <p className={styles.emptyText}>{m.coverNoImages}</p> : null}
                <CoverPicker tiles={tiles} selected={selected} current={currentKey} onSelect={setSelected} onConfirm={(key) => submit(changeOf(key))} onFile={take} />
              </>
            )}
          </div>
        </div>
      </DialogBody>
      <DialogFooter
        status={
          manual ? (
            <Button variant="secondary" icon={<RotateCcw size={16} />} tooltip={m.coverResetHint} disabled={write.isPending} onClick={() => submit({ kind: "clear" })}>
              {m.coverReset}
            </Button>
          ) : undefined
        }
      >
        <Button variant="secondary" onClick={onClose}>
          {m.cancel}
        </Button>
        <Button variant="primary" disabled={!changed || data === undefined} busy={write.isPending} onClick={() => selected !== null && submit(changeOf(selected))}>
          {m.coverSet}
        </Button>
      </DialogFooter>
    </>
  );
}
