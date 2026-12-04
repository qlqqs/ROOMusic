import { Info } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, LoadFailure, Skeleton } from "../../../shared/ui";
import type { ReleaseFieldEvidenceDTO } from "../api/decoders";
import { externalSourceName } from "../format";
import { useReleaseEvidence } from "../hooks/use-release-evidence";
import { evidenceFieldLabel, evidenceSourceLabel, fieldLayerName } from "../labels";
import styles from "./evidence-source.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

// 完整依据接口只有管理员能读：403 只会在角色刚被改动时出现，404 表示版本已经不可见。
function failureMessages() {
  const m = messagesFor(catalogMessages);
  return { forbidden: m.evidenceForbidden, not_found: m.evidenceGone } as const;
}

function layerTitle(entry: ReleaseFieldEvidenceDTO): string {
  return entry.layer === "external" ? externalSourceName(entry.source) : fieldLayerName(entry.layer);
}

/** 一层的出处，只写能回答“从哪来”的几项：来源、标签键、文件（多个时写个数）、规则、外部取回时间。 */
function LayerFacts({ entry }: { entry: ReleaseFieldEvidenceDTO }) {
  const m = useMessages(catalogMessages);
  const evidence = entry.evidence;
  const facts: [string, string][] = [];
  if (evidence.source_kind !== undefined) facts.push([m.source, evidenceSourceLabel(evidence.source_kind)]);
  const references = [...(evidence.tags ?? []), ...(evidence.sources ?? [])];
  const tags = [...new Set(references.map(({ tag }) => tag))];
  if (tags.length > 0) facts.push([m.tag, tags.join(m.listJoin)]);
  else if (evidence.field_key !== undefined) facts.push([m.field, evidence.field_key]);
  const files = new Set(references.map(({ path }) => path));
  if (evidence.path !== undefined) files.add(evidence.path);
  if (files.size === 1) facts.push([m.file, [...files][0] ?? ""]);
  else if (files.size > 1) facts.push([m.file, m.fileCount(files.size)]);
  else if (evidence.directory !== undefined) facts.push([m.directory, evidence.directory]);
  const quotes = (evidence.sources ?? []).map((source) => source.quote);
  if (quotes.length > 0) facts.push([m.quote, quotes.length === 1 ? (quotes[0] ?? "") : m.quotesMore(quotes[0] ?? "", quotes.length)]);
  if (evidence.model !== undefined) facts.push([m.model, evidence.model]);
  const rule = evidence.description ?? evidence.rule_id;
  if (rule !== undefined) facts.push([m.rule, rule]);
  if (evidence.fetched_at !== undefined) facts.push([m.fetchedAt, formatDateTime(evidence.fetched_at)]);
  return (
    <div className={styles.layer}>
      <p className={styles.layerTitle}>{layerTitle(entry)}</p>
      {facts.length === 0 ? (
        <p className={styles.none}>{m.noEvidence}</p>
      ) : (
        <dl className={styles.facts}>
          {facts.map(([term, detail]) => (
            <div key={term}>
              <dt>{term}</dt>
              <dd>{detail}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  );
}

/**
 * 一行对照的出处（管理员）：图标按钮点开浮层，按需读取这个版本的逐层依据（每个版本只读一次），列出这个字段本地与外部两层的出处。
 * 曲目层合成的行取第一首曲目。点按钮、按 Esc 或点浮层外面关闭；Esc 关闭后焦点回到按钮。
 */
export function EvidenceSourceButton({ releaseId, field, trackId }: { releaseId: string; field: string; trackId: string | undefined }) {
  const m = useMessages(catalogMessages);
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLSpanElement>(null);
  const id = useId();
  const evidence = useReleaseEvidence(releaseId, open);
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
  const entries = evidence.data?.fields.filter((entry) => entry.field === field && entry.track_id === trackId && (entry.shown || entry.valid)) ?? [];
  const label = m.evidenceOf(evidenceFieldLabel(field));
  return (
    <span className={styles.wrap} ref={wrapRef}>
      <Button variant="icon" icon={<Info size={15} />} label={label} aria-expanded={open} aria-controls={open ? id : undefined} onClick={() => setOpen((value) => !value)} />
      {open ? (
        <div id={id} role="dialog" aria-label={label} className={styles.popover}>
          {evidence.data !== undefined ? (
            <>
              {evidence.data.truncated ? <p className={styles.none}>{m.evidenceTruncated}</p> : null}
              {entries.length === 0 && !evidence.data.truncated ? <p className={styles.none}>{m.noEvidence}</p> : null}
              {entries.map((entry) => <LayerFacts key={`${entry.layer}:${entry.source ?? ""}`} entry={entry} />)}
            </>
          ) : evidence.isError ? (
            <LoadFailure error={evidence.error} messages={failureMessages()} onRetry={evidence.refetch} title={m.evidenceLoadFailed} />
          ) : (
            <Skeleton label={m.loadingEvidence} lines={3} />
          )}
        </div>
      ) : null}
    </span>
  );
}
