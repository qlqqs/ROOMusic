import { FileText, FolderOpen } from "lucide-react";
import { type ReactNode, useEffect, useId, useRef, useState } from "react";
import { Button } from "../../../shared/ui";
import type { CorrectionSourceDTO } from "../api/decoders";
import { correctionSourceParts } from "../curation-text";
import styles from "./correction-source-popover.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 引文里修正后的值标出来（第一次出现处，按原文大小写）；找不到时整句原样显示。 */
function highlighted(quote: string, value: string): ReactNode {
  const at = value === "" ? -1 : quote.indexOf(value);
  if (at < 0) return quote;
  return (
    <>
      {quote.slice(0, at)}
      <mark>{value}</mark>
      {quote.slice(at + value.length)}
    </>
  );
}

/**
 * 一项模型修正的出处：图标按钮点开浮层，列出每一处出处的文件路径或目录、取自哪里（标签、路径段）与引文，引文里修正后的值标出来。
 * 点按钮、按 Esc 或点浮层外面关闭；Esc 关闭后焦点回到按钮。出处都是不可信文本，按文本节点显示。
 */
export function CorrectionSourcePopover({ label, sources, value }: { label: string; sources: readonly CorrectionSourceDTO[]; value: string }) {
  const m = useMessages(curationMessages);
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLSpanElement>(null);
  const id = useId();
  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.stopPropagation();
      setOpen(false);
      wrapRef.current?.querySelector("button")?.focus();
    };
    const onPointer = (event: PointerEvent) => {
      if (event.target instanceof Node && wrapRef.current?.contains(event.target)) return;
      setOpen(false);
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("pointerdown", onPointer);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("pointerdown", onPointer);
    };
  }, [open]);
  if (sources.length === 0) return null;
  return (
    <span ref={wrapRef} className={styles.wrap}>
      <Button variant="icon" icon={<FileText size={15} />} label={label} tooltip={m.viewSource} aria-expanded={open} aria-controls={open ? id : undefined} aria-haspopup="dialog" onClick={() => setOpen((current) => !current)} />
      {open ? (
        <div id={id} role="dialog" aria-label={label} className={styles.popover}>
          <ul className={styles.list}>
            {sources.map((source, index) => {
              const parts = correctionSourceParts(source);
              return (
                <li key={`${source.file_id ?? source.directory ?? ""}:${index}`} className={styles.source}>
                  {parts.path === "" ? null : (
                    <p className={styles.path}>
                      <FolderOpen size={14} aria-hidden="true" />
                      <span>{parts.path}</span>
                    </p>
                  )}
                  <p className={styles.quote}>
                    {parts.where === "" ? null : <span className={styles.where}>{parts.where}</span>}
                    <span>{m.quoteOpen}{highlighted(parts.quote, value)}{m.quoteClose}</span>
                  </p>
                </li>
              );
            })}
          </ul>
        </div>
      ) : null}
    </span>
  );
}
