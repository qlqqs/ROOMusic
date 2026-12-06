import { ImageUp } from "lucide-react";
import { useState } from "react";
import { useMessages } from "../../../../shared/i18n";
import { useTooltip } from "../../../../shared/ui";
import { governanceMessages } from "../../messages";
import { type CoverRelease, ReleaseCoverDialog } from "./release-cover-dialog";
import styles from "./cover-veil.module.css";

/** 专辑页封面上管理员的入口：悬停出现一层遮罩和“更换封面”图标，点击打开更换封面对话框。没有封面时遮罩是实底，盖住占位图标。 */
export function ReleaseCoverVeil({ release }: { release: CoverRelease }) {
  const m = useMessages(governanceMessages);
  const [open, setOpen] = useState(false);
  const tip = useTooltip(m.coverTitle);
  return (
    <>
      <button type="button" className={styles.veil} data-empty={release.artwork === null ? "" : undefined} aria-label={m.coverTitle} {...tip.triggerProps} onClick={() => setOpen(true)}>
        <ImageUp size={26} strokeWidth={1.5} aria-hidden="true" />
      </button>
      {tip.tooltip}
      <ReleaseCoverDialog release={release} open={open} onClose={() => setOpen(false)} />
    </>
  );
}
