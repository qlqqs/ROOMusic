import { Bot, Copyright, Flag, Globe, ImagePlus, Link2, SearchCheck, User, X } from "lucide-react";
import { type DragEvent, useEffect, useRef, useState } from "react";
import { useTooltip } from "../../../shared/ui";
import type { ArtistImageDTO, ArtistLinksDTO } from "../api/decoders";
import type { ArtistMediaControls } from "../hooks/use-artist-media";
import { safeUrl, sourceKindOf, sourceNameOf, sourceSummaryOf } from "./artist-media-source";
import { SourceGlyph } from "./source-glyph";
import { ArtistCandidates } from "./artist-candidates";
import { ArtistLinkPopover, linkInputOf } from "./artist-link-popover";
import { CitationRows } from "./citation-rows";
import { ArtistMonogram } from "../../catalog";
import { MediaPopover, PopoverActions, PopoverRow } from "./media-popover";
import { MediaIconButton } from "./media-icon-button";
import styles from "./artist-portrait.module.css";
import { useMessages } from "../../../shared/i18n";
import { artistMessages } from "../messages";

type ArtistPortraitProps = {
  artist: { id: string; name: string; image: string | null };
  image: ArtistImageDTO | null;
  links: ArtistLinksDTO;
  /** 管理员的写入；普通成员为 null，只看得到图片与来源。 */
  media: ArtistMediaControls | null;
};

/** 艺人当前的外部对应：MusicBrainz 与 Wikidata 各一行外链。 */
function LinkRows({ links }: { links: ArtistLinksDTO }) {
  const m = useMessages(artistMessages);
  return (
    <>
      {links.musicbrainz === null ? null : (
        <PopoverRow icon={<Link2 size={15} aria-hidden="true" />} href={`https://musicbrainz.org/artist/${links.musicbrainz}`}>
          MusicBrainz
        </PopoverRow>
      )}
      {links.wikidata === null ? null : (
        <PopoverRow icon={<Link2 size={15} aria-hidden="true" />} href={`https://www.wikidata.org/wiki/${links.wikidata}`}>
          Wikidata {links.wikidata}
        </PopoverRow>
      )}
      {/* 对应是模型判断的同一人（ADR 0009 第 6.4 节）：写明依据，撤销在操作记录里。 */}
      {links.judged_by_model ? <PopoverRow icon={<Bot size={15} aria-hidden="true" />}>{m.judgedByModel}</PopoverRow> : null}
    </>
  );
}

/**
 * 艺人页的大圆章与来源印章：
 * - 有图片时显示图片（读不出来时退回名字圆章），右下 45° 处一枚印章，图标表示来源；点开是来源、作者、许可与外部对应。
 * - 管理员：悬停圆章出现遮罩与“加图片”图标，点击选图；把图片拖到圆章上也能上传；上传中先显示本地预览与进度弧。
 *   印章弹层底部有“图片不对”“指定对应”“更换图片”；没有图片时印章是“指定对应”。在页面任意处粘贴 MusicBrainz 或 Wikidata 链接直接打开指定对应。
 * - 网络搜索（管理员）：排队或处理中时圆章外一圈缓慢转动的细弧，没有图片时印章是地球；有候选等你确认时印章是金底地球加提示点，
 *   点开列出候选，逐个打勾采纳，或“都不是”。
 */
export function ArtistPortrait({ artist, image, links, media }: ArtistPortraitProps) {
  const m = useMessages(artistMessages);
  const [popover, setPopover] = useState<null | "source" | "link" | "candidates">(null);
  const [pastedLink, setPastedLink] = useState("");
  const [dropping, setDropping] = useState(false);
  const sealRef = useRef<HTMLButtonElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const shown = media?.hidden.image ? null : image;
  const upload = media?.upload ?? { status: "idle" as const };
  const resource = upload.status === "uploading" ? null : (shown?.resource ?? (media?.hidden.image ? null : artist.image));
  const webState = media?.webSearch?.state ?? "none";
  const candidates = webState === "waiting_human" ? (media?.webSearch?.candidates ?? []) : [];
  const searching = webState === "queued" || webState === "running";
  // “联网查找”：整理用的模型和网页搜索都配好才出现，排队或查找中时不可再点（ADR 0009 第 7 节，只在点了才查）。
  const webSearch = media?.webSearch ?? null;
  const queue = webSearch?.queue ?? null;
  const lookup =
    media !== null && webSearch !== null && webSearch.configured ? (
      <MediaIconButton label={m.searchIdentity} icon={<SearchCheck size={15} aria-hidden="true" />} disabled={!webSearch.can_start || media.startingWebSearch} onClick={() => void media.startWebSearch()} />
    ) : null;
  // 印章的模式：有候选待确认优先；其次是联网查找中（只在点了“联网查找”或“整理艺人”后才有，点完立刻看得到进展）；再次是图片来源；
  // 都没有时管理员看到“指定对应”。
  const seal = candidates.length > 0 ? "pending" : searching ? "searching" : shown !== null ? "source" : media !== null ? "link" : null;
  const sealLabel =
    seal === "pending"
      ? m.candidatesWaiting(candidates.length)
      : seal === "source" && shown !== null
        ? sourceSummaryOf("image", shown)
        : seal === "searching"
          ? webState === "running"
            ? m.searchingWeb
            : queue === null
              ? m.queuedSearch
              : m.queuedSearchAt(queue.position, queue.total)
          : m.assignMatch;
  const sealTip = useTooltip(popover === null ? sealLabel : undefined);
  const veilTip = useTooltip(shown === null ? m.uploadImage : m.replaceImage);

  // 管理员在页面任意处粘贴可识别的链接：打开指定对应并带上它（输入框、文本框里的粘贴照常）。
  useEffect(() => {
    if (media === null) return;
    const onPaste = (event: ClipboardEvent) => {
      const target = event.target as HTMLElement | null;
      if (target?.closest("input, textarea, [contenteditable='true']")) return;
      const text = event.clipboardData?.getData("text").trim() ?? "";
      if (linkInputOf(text) === null) return;
      event.preventDefault();
      setPastedLink(text);
      setPopover("link");
    };
    document.addEventListener("paste", onPaste);
    return () => document.removeEventListener("paste", onPaste);
  }, [media]);

  const chooseFile = () => {
    setPopover(null);
    fileRef.current?.click();
  };
  const onDrag = (event: DragEvent) => {
    if (media === null || !event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
    setDropping(true);
  };
  const onDrop = (event: DragEvent) => {
    if (media === null) return;
    event.preventDefault();
    setDropping(false);
    const file = event.dataTransfer.files[0];
    if (file !== undefined) media.uploadImage(file);
  };

  const closePopover = () => setPopover(null);
  // 点开印章：有候选时看候选；有图片时（查找中也一样）看图片来源；否则指定对应。
  const sealPopover = seal === "pending" ? "candidates" : shown !== null && seal !== null ? "source" : "link";

  return (
    <div
      className={styles.portrait}
      data-drop={dropping ? "" : undefined}
      onDragEnter={onDrag}
      onDragOver={onDrag}
      onDragLeave={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDropping(false);
      }}
      onDrop={onDrop}
    >
      <div className={styles.disc}>
        {(searching || media?.deciding === true) && upload.status === "idle" ? (
        <svg className={styles.ring} data-indeterminate="" viewBox="0 0 100 100" aria-hidden="true">
          <circle className={styles.track} cx="50" cy="50" r="48" pathLength={100} />
          <circle className={styles.arc} cx="50" cy="50" r="48" pathLength={100} />
        </svg>
      ) : null}
      {upload.status === "uploading" ? (
          <span className={styles.preview} aria-hidden="true">
            <img src={upload.preview} alt="" />
          </span>
        ) : (
          <ArtistMonogram id={artist.id} name={artist.name} image={resource} size="large" />
        )}
        {media === null ? null : (
          <>
            <button type="button" className={styles.veil} aria-label={shown === null ? m.uploadImage : m.replaceImage} onClick={chooseFile} {...veilTip.triggerProps}>
              <ImagePlus size={26} aria-hidden="true" />
            </button>
            {veilTip.tooltip}
            <input
              ref={fileRef}
              className={styles.file}
              type="file"
              accept="image/jpeg,image/png,image/webp"
              tabIndex={-1}
              aria-hidden="true"
              onChange={(event) => {
                const file = event.currentTarget.files?.[0];
                event.currentTarget.value = "";
                if (file !== undefined) media.uploadImage(file);
              }}
            />
          </>
        )}
      </div>
      {upload.status === "uploading" ? (
        <svg className={styles.ring} data-indeterminate={upload.progress === null ? "" : undefined} viewBox="0 0 100 100" role="progressbar" aria-label={m.uploadingImage} aria-valuemin={0} aria-valuemax={100} {...(upload.progress === null ? {} : { "aria-valuenow": Math.round(upload.progress * 100) })}>
          <circle className={styles.track} cx="50" cy="50" r="48" pathLength={100} />
          <circle className={styles.arc} cx="50" cy="50" r="48" pathLength={100} style={{ strokeDashoffset: upload.progress === null ? undefined : 100 - upload.progress * 100 }} />
        </svg>
      ) : null}
      {seal !== null ? (
        <>
          <button
            ref={sealRef}
            type="button"
            className={styles.seal}
            data-kind={seal === "source" && shown !== null ? sourceKindOf(shown.source) : seal}
            aria-label={sealLabel}
            aria-expanded={popover !== null}
            aria-haspopup="dialog"
            onClick={() => setPopover((current) => (current === null ? sealPopover : null))}
            {...sealTip.triggerProps}
          >
            {seal === "source" && shown !== null ? <SourceGlyph source={shown.source} size={15} /> : seal === "link" ? <Link2 size={15} aria-hidden="true" /> : <Globe size={15} aria-hidden="true" />}
          </button>
          {sealTip.tooltip}
        </>
      ) : null}
      {popover === "candidates" && media !== null && candidates.length > 0 ? (
        <MediaPopover label={m.identityCandidates} anchorRef={sealRef} onClose={closePopover} className={styles.popover}>
          <ArtistCandidates
            candidates={candidates}
            deciding={media.deciding}
            onAccept={(candidate) => {
              void media.decideCandidates([candidate.exception_id], "accept").then((ok) => {
                if (ok) setPopover(null);
              });
            }}
          />
          <PopoverActions
            start={
              <MediaIconButton
                label={m.noneOfThese}
                tone="danger"
                disabled={media.deciding}
                icon={<X size={15} aria-hidden="true" />}
                onClick={() => {
                  void media.decideCandidates(
                    candidates.map((candidate) => candidate.exception_id),
                    "decline",
                  ).then((ok) => {
                    if (ok) setPopover(null);
                  });
                }}
              />
            }
            end={
              <>
                <MediaIconButton label={m.assignMatch} icon={<Link2 size={15} aria-hidden="true" />} onClick={() => setPopover("link")} />
                <MediaIconButton label={shown === null ? m.uploadImage : m.replaceImage} icon={<ImagePlus size={15} aria-hidden="true" />} onClick={chooseFile} />
              </>
            }
          />
        </MediaPopover>
      ) : null}
      {popover === "source" && shown !== null ? (
        <MediaPopover label={m.imageSourceLabel} anchorRef={sealRef} onClose={closePopover} className={styles.popover}>
          <PopoverRow icon={<SourceGlyph source={shown.source} size={15} />} href={safeUrl(shown.source_url)}>
            {sourceNameOf(shown.source)}
          </PopoverRow>
          <CitationRows citations={shown.citations} />
          {shown.author === null ? null : <PopoverRow icon={<User size={15} aria-hidden="true" />}>{shown.author}</PopoverRow>}
          {shown.license === null ? null : (
            <PopoverRow icon={<Copyright size={15} aria-hidden="true" />} href={safeUrl(shown.license_url)}>
              {shown.license}
            </PopoverRow>
          )}
          <LinkRows links={links} />
          {media === null ? null : (
            <PopoverActions
              start={
                <>
                  <MediaIconButton
                    label={m.imageWrong}
                    tone="danger"
                    icon={<Flag size={15} aria-hidden="true" />}
                    onClick={() => {
                      setPopover(null);
                      media.reject("image");
                    }}
                  />
                  <MediaIconButton label={m.assignMatch} icon={<Link2 size={15} aria-hidden="true" />} onClick={() => setPopover("link")} />
                  {lookup}
                </>
              }
              end={<MediaIconButton label={m.replaceImage} icon={<ImagePlus size={15} aria-hidden="true" />} onClick={chooseFile} />}
            />
          )}
        </MediaPopover>
      ) : null}
      {popover === "link" && media !== null ? (
        <ArtistLinkPopover
          key={pastedLink}
          artistId={artist.id}
          initial={pastedLink}
          links={links}
          anchorRef={sealRef}
          className={styles.popover}
          onApply={async (preview) => {
            const ok = await media.applyLink(preview);
            if (ok) setPopover(null);
            return ok;
          }}
          onClose={() => {
            setPopover(null);
            setPastedLink("");
          }}
          footer={lookup === null ? undefined : <PopoverActions start={lookup} />}
        />
      ) : null}
    </div>
  );
}
