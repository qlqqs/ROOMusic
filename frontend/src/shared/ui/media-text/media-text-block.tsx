import { Check, ChevronDown, Copyright, Flag, Pencil, X } from "lucide-react";
import { type ReactNode, useId, useLayoutEffect, useRef, useState } from "react";
import { MAX_MEDIA_TEXT_CHARS, type MediaCitationDTO } from "../../api/media-text";
import { cx } from "../../lib/class-names";
import { CitationRows } from "./citation-rows";
import { MediaIconButton } from "./media-icon-button";
import { MediaPopover, PopoverActions, PopoverRow } from "./media-popover";
import { type MediaSource, safeUrl, sourceKindOf, sourceNameOf, sourcePartsOf } from "./media-source";
import { SourceGlyph } from "./source-glyph";
import styles from "./media-text-block.module.css";

/** 一段简介或介绍：正文与来源、许可、依据的网页。 */
export type MediaTextDTO = {
  text: string;
  lang: "zh" | "en";
  source: MediaSource;
  source_url: string | null;
  license: string | null;
  license_url: string | null;
  citations: readonly MediaCitationDTO[];
};

/** 管理员的写入（由使用方给出，这里不发请求）：保存手动文字、标记有误。 */
export type MediaTextAdmin = {
  /** 保存成功时返回 true，编辑框随之关闭；失败的说明由使用方显示。 */
  save: (text: string) => Promise<boolean>;
  saving: boolean;
  reject: () => void;
  /** 标记有误正在等待提交或已经提交、还没刷新回来：先不显示这段文字。 */
  hidden: boolean;
  /** 额外的管理员操作（模型补全）：没有文字时跟在“添加”后面，有文字时放在来源浮层里“编辑”前面。 */
  extraActions?: ReactNode;
};

/** 各处的文字：区块名、编辑时的区块名与输入框名、来源浮层名与来源图标的提示，以及各按钮的读屏名。 */
export type MediaTextLabels = {
  region: string;
  editRegion: string;
  field: string;
  sourceDialog: string;
  sourceSummary: (parts: string) => string;
  add: string;
  edit: string;
  wrong: string;
  expand: string;
  collapse: string;
  save: string;
  saving: string;
  cancel: string;
};

function Editor({ labels, initial, saving, onSave, onCancel }: { labels: MediaTextLabels; initial: string; saving: boolean; onSave: (text: string) => void; onCancel: () => void }) {
  const [text, setText] = useState(initial);
  const id = useId();
  const length = Array.from(text.trim()).length;
  const valid = length > 0 && length <= MAX_MEDIA_TEXT_CHARS;
  const save = () => {
    if (valid && !saving) onSave(text.trim());
  };
  return (
    <div className={styles.editor}>
      <textarea
        id={id}
        className={styles.textarea}
        value={text}
        aria-label={labels.field}
        aria-describedby={`${id}-count`}
        autoFocus
        onChange={(event) => setText(event.currentTarget.value)}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            event.preventDefault();
            onCancel();
          } else if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
            event.preventDefault();
            save();
          }
        }}
      />
      <div className={styles.row}>
        <span id={`${id}-count`} className={styles.count} data-over={length > MAX_MEDIA_TEXT_CHARS ? "" : undefined}>
          {length} / {MAX_MEDIA_TEXT_CHARS}
        </span>
        <span className={styles.spacer} />
        <MediaIconButton label={labels.cancel} onClick={onCancel} icon={<X size={15} aria-hidden="true" />} />
        <MediaIconButton label={saving ? labels.saving : labels.save} tone="accent" onClick={save} icon={<Check size={15} aria-hidden="true" />} />
      </div>
    </div>
  );
}

/**
 * 艺人简介与专辑介绍的共同写法：正文最多 3 行折叠，下面一行只有图标——来源（点开是来源、许可与依据的网页）、展开；
 * 管理员悬停或聚焦时再浮出“编辑”“有误”，没有文字时只有一个“添加”。编辑在原地进行。没有文字、也不是管理员时什么都不渲染。
 */
/**
 * wide：正文铺满所在栏，不限 72ch。专辑介绍用它和下方曲目表同宽、右边与时长列对齐。
 */
export function MediaTextBlock({ media, admin, labels, wide = false }: { media: MediaTextDTO | null; admin: MediaTextAdmin | null; labels: MediaTextLabels; wide?: boolean }) {
  const textRef = useRef<HTMLParagraphElement>(null);
  const sourceRef = useRef<HTMLButtonElement>(null);
  const [expanded, setExpanded] = useState(false);
  const [overflowing, setOverflowing] = useState(false);
  const [editing, setEditing] = useState(false);
  const [popover, setPopover] = useState(false);
  const shown = admin?.hidden ? null : media;
  const text = shown?.text ?? null;
  const block = cx(styles.block, wide && styles.wide);

  // 折叠时内容高于显示高度才给“展开”；宽度变化（转屏、拖窗口）后重新判断。
  useLayoutEffect(() => {
    const element = textRef.current;
    if (element === null || expanded) return;
    const measure = () => setOverflowing(element.scrollHeight > element.clientHeight + 1);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [text, expanded]);

  if (editing && admin !== null) {
    return (
      <section className={block} aria-label={labels.editRegion}>
        <Editor
          labels={labels}
          initial={shown?.text ?? ""}
          saving={admin.saving}
          onCancel={() => setEditing(false)}
          onSave={(value) => {
            void admin.save(value).then((ok) => {
              if (ok) setEditing(false);
            });
          }}
        />
      </section>
    );
  }
  if (shown === null) {
    if (admin === null) return null;
    return (
      <section className={block} aria-label={labels.region}>
        <div className={styles.row}>
          <MediaIconButton label={labels.add} onClick={() => setEditing(true)} icon={<Pencil size={14} aria-hidden="true" />} />
          {admin.extraActions}
        </div>
      </section>
    );
  }
  return (
    <section className={block} aria-label={labels.region}>
      <p ref={textRef} className={styles.text} lang={shown.lang === "zh" ? "zh-CN" : "en"} data-expanded={expanded ? "" : undefined}>
        {shown.text}
      </p>
      <div className={styles.row}>
        <span className={styles.anchor}>
          <MediaIconButton
            label={labels.sourceSummary(sourcePartsOf(shown))}
            buttonRef={sourceRef}
            expanded={popover}
            tone={sourceKindOf(shown.source) === "web" ? "accent" : undefined}
            onClick={() => setPopover((value) => !value)}
            icon={<SourceGlyph source={shown.source} size={14} />}
          />
          {popover ? (
            <MediaPopover label={labels.sourceDialog} anchorRef={sourceRef} onClose={() => setPopover(false)} className={styles.popover}>
              <PopoverRow icon={<SourceGlyph source={shown.source} size={15} />} href={safeUrl(shown.source_url)}>
                {sourceNameOf(shown.source)}
              </PopoverRow>
              {shown.license === null ? null : (
                <PopoverRow icon={<Copyright size={15} aria-hidden="true" />} href={safeUrl(shown.license_url)}>
                  {shown.license}
                </PopoverRow>
              )}
              <CitationRows citations={shown.citations} />
              {admin === null ? null : (
                <PopoverActions
                  start={
                    <MediaIconButton
                      label={labels.wrong}
                      tone="danger"
                      onClick={() => {
                        setPopover(false);
                        admin.reject();
                      }}
                      icon={<Flag size={15} aria-hidden="true" />}
                    />
                  }
                  end={
                    <>
                      {admin.extraActions}
                      <MediaIconButton
                        label={labels.edit}
                        onClick={() => {
                          setPopover(false);
                          setEditing(true);
                        }}
                        icon={<Pencil size={15} aria-hidden="true" />}
                      />
                    </>
                  }
                />
              )}
            </MediaPopover>
          ) : null}
        </span>
        {overflowing || expanded ? (
          <span className={styles.chevron} data-expanded={expanded ? "" : undefined}>
            <MediaIconButton label={expanded ? labels.collapse : labels.expand} expanded={expanded} onClick={() => setExpanded((value) => !value)} icon={<ChevronDown size={15} aria-hidden="true" />} />
          </span>
        ) : null}
        {admin === null ? null : (
          <span className={styles.admin}>
            <MediaIconButton label={labels.edit} onClick={() => setEditing(true)} icon={<Pencil size={14} aria-hidden="true" />} />
            <MediaIconButton label={labels.wrong} tone="danger" onClick={admin.reject} icon={<Flag size={14} aria-hidden="true" />} />
          </span>
        )}
      </div>
    </section>
  );
}
