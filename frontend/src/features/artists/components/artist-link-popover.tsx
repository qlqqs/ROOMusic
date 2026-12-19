import { Check, Link2, TriangleAlert, X } from "lucide-react";
import { MediaPopover } from "../../../shared/ui/media-text";
import { type ReactNode, type RefObject, useEffect, useId, useState } from "react";
import { describeFailure, failureOf } from "../../../shared/api";
import { ArtistMonogram } from "../../catalog";
import { Button, Spinner } from "../../../shared/ui";
import type { ArtistLinkPreviewDTO, ArtistLinksDTO } from "../api/decoders";
import { previewArtistLink } from "../api/endpoints";
import styles from "./artist-link-popover.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { artistMessages } from "../messages";

const MUSICBRAINZ = /^(?:https?:\/\/(?:beta\.)?musicbrainz\.org\/artist\/)?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})(?:[/?#].*)?$/i;
const WIKIDATA = /^(?:https?:\/\/(?:www\.|m\.)?wikidata\.org\/(?:wiki|entity)\/)?(Q[1-9][0-9]{0,11})(?:[/?#].*)?$/i;

/** 能识别的输入：MusicBrainz 艺人链接或 MBID、Wikidata 链接或 Q 号。识别不了时为 null。后端照同样的规则再校验一次。 */
export function linkInputOf(text: string): { source: "musicbrainz" | "wikidata"; id: string } | null {
  const value = text.trim();
  const mb = MUSICBRAINZ.exec(value);
  if (mb?.[1] !== undefined) return { source: "musicbrainz", id: mb[1].toLowerCase() };
  const wd = WIKIDATA.exec(value);
  if (wd?.[1] !== undefined) return { source: "wikidata", id: wd[1].toUpperCase() };
  return null;
}

function previewMessages(): Readonly<Record<string, string>> {
  const m = messagesFor(artistMessages);
  return { not_found: m.linkNotFound, invalid_input: m.linkInvalid, source_inactive: m.sourceInactive };
}

type Preview = { status: "idle" } | { status: "loading" } | { status: "ready"; preview: ArtistLinkPreviewDTO } | { status: "failed"; message: string };
type Result = { key: string; value: { status: "ready"; preview: ArtistLinkPreviewDTO } | { status: "failed"; message: string } };

/** 确认：小号图标按钮，肯定操作用强调色图标表达。 */
function ConfirmButton({ preview, onApply }: { preview: ArtistLinkPreviewDTO; onApply: () => void }) {
  const m = useMessages(artistMessages);
  return (
    <span className={styles.confirm}>
      <Button variant="icon" size="sm" icon={<Check size={16} />} label={preview.name_matches ? m.matchThis : m.matchAnyway} onClick={onApply} />
    </span>
  );
}

/**
 * 指定对应：输入（或粘贴）MusicBrainz / Wikidata 链接，识别后先显示骨架再显示条目——名字、简介短语、条目号与名字是否一致——点勾确认。
 * 与当前对应相同的条目不再提交。
 */
export function ArtistLinkPopover({
  artistId,
  initial,
  links,
  anchorRef,
  className,
  onApply,
  onClose,
  footer,
}: {
  artistId: string;
  initial: string;
  links: ArtistLinksDTO;
  anchorRef: RefObject<HTMLElement | null>;
  className?: string | undefined;
  onApply: (preview: ArtistLinkPreviewDTO) => Promise<boolean>;
  onClose: () => void;
  /** 浮层底部的另一种找身份的办法（艺人页传入“联网查找”）。 */
  footer?: ReactNode | undefined;
}) {
  const m = useMessages(artistMessages);
  const [text, setText] = useState(initial);
  const [result, setResult] = useState<Result | null>(null);
  const [applying, setApplying] = useState(false);
  const inputId = useId();
  const parsed = linkInputOf(text);
  const parsedKey = parsed === null ? null : `${parsed.source}:${parsed.id}`;

  // 识别出的条目还没有结果时是“读取中”；结果属于别的条目时同样当作读取中。
  const preview: Preview = parsedKey === null ? { status: "idle" } : result?.key === parsedKey ? result.value : { status: "loading" };

  useEffect(() => {
    if (parsedKey === null) return;
    const key = parsedKey;
    const controller = new AbortController();
    // 输入停顿一下再查。
    const timer = window.setTimeout(() => {
      previewArtistLink(artistId, text.trim(), controller.signal)
        .then(({ data }) => setResult({ key, value: { status: "ready", preview: data } }))
        .catch((cause: unknown) => {
          const failure = failureOf(cause);
          if (failure?.kind === "aborted") return;
          setResult({ key, value: { status: "failed", message: failure === null ? m.loadEntryFailed : describeFailure(failure, { messages: previewMessages() }).message } });
        });
    }, 250);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
    // 只在识别出的条目变化时重新查；同一条目的不同写法不重复请求。
  }, [artistId, parsedKey]); // eslint-disable-line react-hooks/exhaustive-deps

  // 预览给出的每个条目号（MBID、Q 号）都与当前对应相同时才算“已是当前对应”。
  const current = preview.status === "ready" && (preview.preview.musicbrainz === null || links.musicbrainz === preview.preview.musicbrainz) && (preview.preview.wikidata === null || links.wikidata === preview.preview.wikidata);

  return (
    <MediaPopover label={m.assignMatch} anchorRef={anchorRef} onClose={onClose} className={className}>
      <label className={styles.field} htmlFor={inputId} data-valid={parsed === null ? undefined : ""}>
        <Link2 size={15} aria-hidden="true" />
        <input
          id={inputId}
          className={styles.input}
          value={text}
          placeholder="MusicBrainz / Wikidata"
          aria-label={m.linkInput}
          autoComplete="off"
          spellCheck={false}
          onChange={(event) => setText(event.currentTarget.value)}
        />
        {text === "" ? null : (
          <Button variant="icon" size="sm" icon={<X size={14} />} label={m.clear} onClick={() => setText("")} />
        )}
      </label>
      {preview.status === "loading" ? (
        <div className={styles.candidate} aria-busy="true" aria-label={m.loadingEntry}>
          <span className={styles.skeletonDisc} />
          <span className={styles.skeletonLines}>
            <span />
            <span />
          </span>
          <span className={styles.spin}>
            <Spinner />
          </span>
        </div>
      ) : null}
      {preview.status === "failed" ? (
        <p className={styles.message} role="alert">
          {preview.message}
        </p>
      ) : null}
      {preview.status === "ready" ? (
        <div className={styles.candidate}>
          <ArtistMonogram id={preview.preview.wikidata ?? preview.preview.musicbrainz ?? preview.preview.name} name={preview.preview.name} size="medium" />
          <span className={styles.body}>
            <span className={styles.name}>{preview.preview.name}</span>
            {preview.preview.description === null ? null : <span className={styles.description}>{preview.preview.description}</span>}
            <span className={styles.ids}>
              {[preview.preview.wikidata, preview.preview.musicbrainz?.slice(0, 8)].filter((id) => id !== null && id !== undefined).join(" · ")}
              {preview.preview.name_matches ? (
                <Check className={styles.match} size={12} aria-label={m.nameMatches} />
              ) : (
                <TriangleAlert className={styles.mismatch} size={12} aria-label={m.nameDiffers} />
              )}
            </span>
          </span>
          {current ? (
            <Check className={styles.already} size={15} aria-label={m.alreadyMatched} />
          ) : applying ? (
            <span className={styles.spin}>
              <Spinner label={m.matching} />
            </span>
          ) : (
            <ConfirmButton
              preview={preview.preview}
              onApply={() => {
                setApplying(true);
                void onApply(preview.preview).finally(() => setApplying(false));
              }}
            />
          )}
        </div>
      ) : null}
      {footer}
    </MediaPopover>
  );
}
