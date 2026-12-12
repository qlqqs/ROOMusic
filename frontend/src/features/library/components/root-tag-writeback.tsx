import { Lock, Tags } from "lucide-react";
import { useState } from "react";
import { Button, ConfirmDialog, useMutationToast, useTooltip } from "../../../shared/ui";
import type { RootListItemDTO } from "../api/decoders";
import { useSaveRootTagWriteback } from "../hooks/use-root-tag-writeback";
import styles from "./root-tag-writeback.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/**
 * 目录行里“允许写入文件标签”的开关：标签图标的切换按钮，开着时是强调色浅底。打开先确认一次，关掉直接保存。
 * 程序写不进的目录（只读挂载）显示带锁的图标，不能开启，原因在悬停提示与读屏名里；已经开启的目录后来变成只读时，带锁的开关仍能关掉。停用的目录不显示。
 * 保存中显示正在保存的值；失败时弹出提示，开关回到服务器的值。
 */
export function RootTagWriteback({ root }: { root: RootListItemDTO }) {
  const m = useMessages(libraryMessages);
  const save = useSaveRootTagWriteback();
  const [confirming, setConfirming] = useState(false);
  const readOnlyTip = useTooltip(m.tagWritebackReadOnly);
  useMutationToast(save, {
    key: `root-tag-writeback:${root.id}`,
    failure: { title: m.tagWritebackSaveFailed, messages: { root_unwritable: m.tagWritebackUnwritable, root_disabled: m.tagWritebackRootDisabled } },
  });

  if (root.status !== "active") return null;
  const enabled = save.isPending ? save.variables.enabled : root.tag_writeback_enabled;
  // 只读又没开启：不能开启。已经开启的目录后来变成只读时仍能关掉，图标上叠锁说明现在写不进。
  if (!root.writable && !enabled) {
    return (
      <>
        <span className={styles.readOnly} role="img" aria-label={m.tagWritebackReadOnly} {...readOnlyTip.triggerProps}>
          <Tags size={16} aria-hidden="true" />
          <span className={styles.lock}>
            <Lock size={9} strokeWidth={2.4} aria-hidden="true" />
          </span>
        </span>
        {readOnlyTip.tooltip}
      </>
    );
  }
  return (
    <>
      <Button
        variant="icon"
        icon={
          root.writable ? (
            <Tags size={16} />
          ) : (
            <span className={styles.stack}>
              <Tags size={16} />
              <span className={styles.lock}>
                <Lock size={9} strokeWidth={2.4} aria-hidden="true" />
              </span>
            </span>
          )
        }
        label={m.tagWritebackAllow}
        tooltip={!root.writable ? m.tagWritebackOnReadOnly : enabled ? m.tagWritebackOn : m.tagWritebackAllow}
        aria-pressed={enabled}
        onClick={() => {
          if (enabled) save.mutate({ id: root.id, enabled: false });
          else setConfirming(true);
        }}
      />
      <ConfirmDialog
        open={confirming}
        title={m.tagWritebackConfirmTitle(root.name)}
        confirmLabel={m.tagWritebackConfirm}
        onConfirm={() => {
          setConfirming(false);
          save.mutate({ id: root.id, enabled: true });
        }}
        onCancel={() => setConfirming(false)}
      >
        {m.tagWritebackConfirmBody}
      </ConfirmDialog>
    </>
  );
}
