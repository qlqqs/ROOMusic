import { Check, ChevronDown, Copyright, Flag, Pencil, X } from "lucide-react";
import { type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { MAX_MEDIA_TEXT_CHARS, MEDIA_LANGS, type MediaCitationDTO, type MediaLang } from "../../api/media-text";
import { currentLocale, useMessages } from "../../i18n";
import { cx } from "../../lib/class-names";
import { ConfirmDialog } from "../confirm-dialog";
import { VisuallyHidden } from "../visually-hidden";
import { CitationRows } from "./citation-rows";
import { MediaIconButton } from "./media-icon-button";
import { MediaPopover, PopoverActions, PopoverRow } from "./media-popover";
import { type MediaSource, safeUrl, sourceKindOf, sourceNameOf, sourcePartsOf } from "./media-source";
import { mediaTextMessages } from "./messages";
import { SourceGlyph } from "./source-glyph";
import styles from "./media-text-block.module.css";

/** 一段简介或介绍：正文与来源、许可、依据的网页。中文、英文各存一份，这里是正在显示的那份。 */
export type MediaTextDTO = {
  text: string;
  lang: MediaLang;
  source: MediaSource;
  source_url: string | null;
  license: string | null;
  license_url: string | null;
  citations: readonly MediaCitationDTO[];
};

/** 管理员的写入与读取（由使用方给出，这里不发请求）：按语言保存手动文字、读某种语言的那份、标记有误。 */
export type MediaTextAdmin = {
  /** 保存这种语言的手动文字，成功时返回 true；失败的说明由使用方显示。 */
  save: (text: string, lang: MediaLang) => Promise<boolean>;
  saving: boolean;
  /** 读这种语言当前的那份正文（不换成另一种语言），没有时为 null，读不到时 reject。会被重复调用，由使用方缓存。 */
  load: (lang: MediaLang) => Promise<string | null>;
  /** 标记正在显示的那份有误，lang 是它的语言。 */
  reject: (lang: MediaLang) => void;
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

const otherLang = (lang: MediaLang): MediaLang => (lang === "zh" ? "en" : "zh");
const htmlLang = (lang: MediaLang) => (lang === "zh" ? "zh-CN" : "en");

/** 一种语言的草稿：base 是读到或刚保存的正文，text 是正在改的，两者不同就是有没保存的修改。 */
type Draft = { base: string; text: string };
type Drafts = Partial<Record<MediaLang, Draft>>;
const isDirty = (draft: Draft | undefined) => draft !== undefined && draft.text.trim() !== draft.base.trim();

/**
 * 编辑框：上方是“中文 / English”，默认是打开时显示的那份的语言。另一种语言在打开时就先读，第一次切过去用它当前的那份预填，
 * 读不到就退回原来的语言并说明。两种语言的草稿各自保留，保存只写当前语言；另一种语言还有没保存的修改时，保存后切过去接着改，不悄悄丢掉。
 * 保存返回之前不能改字、不能切语言：否则这段时间里的修改会随编辑框关闭而丢失。
 * 任一种语言有没保存的修改时，Esc 与取消按钮都先确认再丢弃；没有修改就直接关闭。
 */
function Editor({ labels, initial, admin, onClose }: { labels: MediaTextLabels; initial: { lang: MediaLang; text: string }; admin: MediaTextAdmin; onClose: () => void }) {
  const m = useMessages(mediaTextMessages);
  const [lang, setLang] = useState(initial.lang);
  const [drafts, setDrafts] = useState<Drafts>(() => ({ [initial.lang]: { base: initial.text, text: initial.text } }));
  const [failed, setFailed] = useState<MediaLang | null>(null);
  const [confirmingDiscard, setConfirmingDiscard] = useState(false);
  const fieldRef = useRef<HTMLTextAreaElement>(null);
  const id = useId();
  const { load, saving } = admin;
  const draft = drafts[lang];
  const loaded = draft !== undefined;
  const text = draft?.text ?? "";
  const length = Array.from(text.trim()).length;
  const valid = loaded && length > 0 && length <= MAX_MEDIA_TEXT_CHARS;
  const requestClose = () => {
    if (MEDIA_LANGS.some((value) => isDirty(drafts[value]))) setConfirmingDiscard(true);
    else onClose();
  };

  // 打开时先读另一种语言，切过去不用等；这次读不到不提示，切过去时再读一次。
  const prefetched = useRef(false);
  useEffect(() => {
    if (prefetched.current) return;
    prefetched.current = true;
    load(otherLang(initial.lang)).catch(() => undefined);
  }, [load, initial.lang]);

  useEffect(() => {
    if (loaded) return;
    let live = true;
    load(lang).then(
      (value) => {
        if (live) setDrafts((current) => (current[lang] === undefined ? { ...current, [lang]: { base: value ?? "", text: value ?? "" } } : current));
      },
      () => {
        if (!live) return;
        setFailed(lang);
        setLang(otherLang(lang));
      },
    );
    return () => {
      live = false;
    };
  }, [lang, loaded, load]);

  const save = () => {
    if (!valid || saving) return;
    const value = text.trim();
    const saved = lang;
    const next = otherLang(saved);
    const continueWith = isDirty(drafts[next]);
    void admin.save(value, saved).then((ok) => {
      if (!ok) return;
      if (!continueWith) {
        onClose();
        return;
      }
      setDrafts((current) => ({ ...current, [saved]: { base: value, text: value } }));
      setLang(next);
      fieldRef.current?.focus();
    });
  };
  return (
    <div className={styles.editor}>
      <div role="radiogroup" aria-label={m.language} className={styles.langs}>
        {MEDIA_LANGS.map((value) => {
          const unsaved = value !== lang && isDirty(drafts[value]);
          return (
            <label key={value} className={styles.lang}>
              <input
                type="radio"
                name={`${id}-lang`}
                checked={value === lang}
                disabled={saving}
                onChange={() => {
                  setFailed(null);
                  setLang(value);
                }}
              />
              <span lang={htmlLang(value)}>{value === "zh" ? m.languageZh : m.languageEn}</span>
              {unsaved ? (
                <>
                  <span className={styles.unsaved} aria-hidden="true" />
                  <VisuallyHidden>{m.unsaved}</VisuallyHidden>
                </>
              ) : null}
            </label>
          );
        })}
      </div>
      <textarea
        ref={fieldRef}
        id={id}
        className={styles.textarea}
        lang={htmlLang(lang)}
        value={text}
        readOnly={!loaded || saving}
        placeholder={loaded ? undefined : m.loading}
        aria-busy={loaded ? undefined : true}
        aria-label={labels.field}
        aria-describedby={`${id}-count`}
        autoFocus
        onChange={(event) => {
          const value = event.currentTarget.value;
          setDrafts((current) => {
            const previous = current[lang];
            return previous === undefined ? current : { ...current, [lang]: { ...previous, text: value } };
          });
        }}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            event.preventDefault();
            requestClose();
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
        {failed === null ? null : (
          <span role="alert" className={styles.failed}>
            {m.loadFailed(failed)}
          </span>
        )}
        <span className={styles.spacer} />
        <MediaIconButton label={labels.cancel} onClick={requestClose} icon={<X size={15} aria-hidden="true" />} />
        <MediaIconButton label={saving ? labels.saving : labels.save} tone="accent" onClick={save} icon={<Check size={15} aria-hidden="true" />} />
      </div>
      <ConfirmDialog open={confirmingDiscard} title={m.discardTitle} confirmLabel={m.discard} tone="danger" onConfirm={onClose} onCancel={() => setConfirmingDiscard(false)}>
        {m.discardBody}
      </ConfirmDialog>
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
          initial={{ lang: shown?.lang ?? (currentLocale() === "en" ? "en" : "zh"), text: shown?.text ?? "" }}
          admin={admin}
          onClose={() => setEditing(false)}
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
      <p ref={textRef} className={styles.text} lang={htmlLang(shown.lang)} data-expanded={expanded ? "" : undefined}>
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
                        admin.reject(shown.lang);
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
            <MediaIconButton label={labels.wrong} tone="danger" onClick={() => admin.reject(shown.lang)} icon={<Flag size={14} aria-hidden="true" />} />
          </span>
        )}
      </div>
    </section>
  );
}
