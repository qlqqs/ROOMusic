import { useNavigate } from "@tanstack/react-router";
import { CornerDownLeft, History, Play, Search, Trash2, X } from "lucide-react";
import { type KeyboardEvent, type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { cx } from "../../../shared/lib/class-names";
import { formatDuration } from "../../../shared/lib/duration";
import { Button, StatusTag, VisuallyHidden } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { albumArtistOf, artistMetaText, ArtistMonogram, Cover, Equalizer, trackArtistOf, trackTitleOf } from "../../catalog";
import type { SearchAlbumItemDTO, SearchArtistItemDTO, SearchTrackItemDTO } from "../api/decoders";
import { useSearchSuggestions } from "../hooks/use-search-suggestions";
import { matchNote } from "../match-note";
import { useRecentSearches } from "../recent-searches";
import { draftQueryOf, searchPageFor } from "../search-params";
import styles from "./global-search-box.module.css";
import { useMessages } from "../../../shared/i18n";
import { searchMessages } from "../messages";

/** 输入稍停多久才给建议。 */
export const SUGGESTION_DEBOUNCE_MS = 250;

/** 外壳的“/”快捷键据此找到当前看得见的搜索框（输入框带 data-global-search 属性）。 */
export const GLOBAL_SEARCH_INPUT_SELECTOR = "input[data-global-search]";

/** 建议里每类最多显示几条：浮层不超过一屏，曲目多给一条（最常直接播放）。 */
export const SUGGESTION_SHOWN = { artists: 3, albums: 3, tracks: 4 } as const;

type Option =
  | { kind: "recent"; q: string }
  | { kind: "artist"; item: SearchArtistItemDTO }
  | { kind: "album"; item: SearchAlbumItemDTO }
  | { kind: "track"; item: SearchTrackItemDTO }
  | { kind: "all"; q: string };

/** 正在播放的曲目（由 app 从播放器读出）：建议里同一首的封面上显示音柱。 */
export type SearchNowPlaying = { trackId: string; playing: boolean } | null;

type GlobalSearchBoxProps = {
  /** 地址里当前的查询词（在结果页时）；变化时输入框跟着地址走，没有提交的草稿不写进地址。 */
  currentQuery: string | undefined;
  /** 导航之后调用（窄屏搜索层借此关闭）。 */
  onNavigate?: (() => void) | undefined;
  /**
   * 直接播放一首建议里的曲目（由 app 组合播放器：search 不导入 player）；结果由 app 用顶部提示说明。
   * 不给时建议里没有播放键，Shift+Enter 与 Enter 相同。
   */
  onPlayTrack?: ((item: SearchTrackItemDTO) => void) | undefined;
  /** 正在播放的曲目，给了 onPlayTrack 时一起给。 */
  nowPlaying?: SearchNowPlaying | undefined;
  /**
   * popover：宽屏顶栏，建议浮在输入框下方（fixed 定位，不被滚动区裁掉），失去焦点时收起；
   * sheet：窄屏整屏搜索层，建议铺在输入框下方的普通流里，Esc 交给外面的对话框关闭。
   */
  layout?: "popover" | "sheet";
  className?: string | undefined;
};

type PopupPosition = { left: number; top: number; width: number; maxHeight: number };

/** 建议浮层的位置：与输入框同宽（顶栏的输入框聚焦时会展开），至少 380px，并留在窗口内。 */
function popupPositionOf(anchor: HTMLElement): PopupPosition {
  const rect = anchor.getBoundingClientRect();
  const width = Math.min(Math.max(rect.width, 380), window.innerWidth - 16);
  const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
  const top = rect.bottom + 6;
  return { left, top, width, maxHeight: Math.max(200, window.innerHeight - top - 12) };
}

/**
 * 全局搜索框（ARIA 组合框）：空着时列出这台浏览器上的最近搜索；输入稍停（250 ms，输入法组合中不查询）给出艺人（就绪时）、专辑与曲目各前几条建议，
 * 每条带缩略图，最后一项是固定在底部的“查看全部结果”。焦点始终留在输入框里：上下键移动，Enter 打开选中的建议、没有选中时进入结果页，
 * 选中曲目时 Shift+Enter 直接播放（浮层不关），选中最近搜索时 Delete 删掉它，Esc 收起，收起后再按一次清空输入。
 * 行尾的播放键、删除键只给指针用（不可聚焦、对读屏隐藏），键盘用上面的快捷键，读屏从输入框的 aria-keyshortcuts 与说明得知。
 */
export function GlobalSearchBox({ currentQuery, onNavigate, onPlayTrack, nowPlaying = null, layout = "popover", className }: GlobalSearchBoxProps) {
  const m = useMessages(searchMessages);
  const navigate = useNavigate();
  const { viewer } = useViewerScope();
  const recent = useRecentSearches(viewer.id);
  const inputId = useId();
  const listboxId = useId();
  const statusId = useId();
  const hintId = useId();
  const anchorRef = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const [draft, setDraft] = useState(currentQuery ?? "");
  const [syncedQuery, setSyncedQuery] = useState(currentQuery);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const [composing, setComposing] = useState(false);
  const [debounced, setDebounced] = useState<string | null>(null);
  const [tooLong, setTooLong] = useState(false);
  const [position, setPosition] = useState<PopupPosition | null>(null);
  const sheet = layout === "sheet";

  // 地址里的查询词变了（后退、前进、换词）：输入框回到地址里的值。“按属性重置状态”的写法，不需要 effect。
  if (syncedQuery !== currentQuery) {
    setSyncedQuery(currentQuery);
    setDraft(currentQuery ?? "");
    setTooLong(false);
  }

  const draftQuery = draftQueryOf(draft);
  const readyQuery = draftQuery.kind === "ready" ? draftQuery.q : null;

  useEffect(() => {
    if (composing) return;
    const timer = window.setTimeout(() => setDebounced(readyQuery), SUGGESTION_DEBOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [readyQuery, composing]);

  const showRecent = draftQuery.kind === "empty" && recent.list.length > 0;
  const showPopup = (sheet || open) && (readyQuery !== null || showRecent);
  const suggestions = useSearchSuggestions(showPopup && readyQuery !== null ? debounced : null);
  const data = readyQuery === null ? undefined : suggestions.data;
  // 防抖还没到、或新词的结果还没回来时，旧建议仍显示，但标为正在更新。
  const settled = data !== undefined && debounced === readyQuery && !suggestions.isPlaceholderData;
  const loading = readyQuery !== null && !settled && !suggestions.isError;
  const artistOptions = (data?.artists.items ?? []).slice(0, SUGGESTION_SHOWN.artists).map((item): Option => ({ kind: "artist", item }));
  const albumOptions = (data?.albums.items ?? []).slice(0, SUGGESTION_SHOWN.albums).map((item): Option => ({ kind: "album", item }));
  const trackOptions = (data?.tracks.items ?? []).slice(0, SUGGESTION_SHOWN.tracks).map((item): Option => ({ kind: "track", item }));
  const recentOptions = showRecent ? recent.list.map((q): Option => ({ kind: "recent", q })) : [];
  const options: Option[] = [...recentOptions, ...artistOptions, ...albumOptions, ...trackOptions];
  const hasAny = artistOptions.length + albumOptions.length + trackOptions.length > 0 || data?.artists.has_more === true || data?.albums.has_more === true || data?.tracks.has_more === true;
  if (readyQuery !== null && (hasAny || suggestions.isError || !settled)) options.push({ kind: "all", q: readyQuery });
  const activeIndex = active < options.length ? active : -1;
  const activeOption = showPopup && activeIndex >= 0 ? options[activeIndex] : undefined;

  useLayoutEffect(() => {
    if (!showPopup || sheet) return;
    const anchor = anchorRef.current;
    if (anchor === null) return;
    const update = () => setPosition(popupPositionOf(anchor));
    update();
    window.addEventListener("resize", update);
    document.addEventListener("scroll", update, true);
    // 顶栏的输入框聚焦时会展开：宽度变了，浮层跟着变。
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(update);
    observer?.observe(anchor);
    return () => {
      window.removeEventListener("resize", update);
      document.removeEventListener("scroll", update, true);
      observer?.disconnect();
    };
  }, [showPopup, sheet]);

  // 键盘移动选中项时，让它留在滚动区里看得见的位置。
  useEffect(() => {
    if (activeIndex < 0) return;
    const element = listRef.current?.querySelector(`[data-option-index="${activeIndex}"]`);
    if (element instanceof HTMLElement && typeof element.scrollIntoView === "function") element.scrollIntoView({ block: "nearest" });
  }, [activeIndex]);

  function close() {
    setOpen(false);
    setActive(-1);
  }

  function go(q: string) {
    recent.remember(q);
    close();
    void navigate({ to: "/search", search: searchPageFor(q) });
    onNavigate?.();
  }

  function submit() {
    const query = draftQueryOf(draft);
    if (query.kind === "empty") return;
    if (query.kind === "too_long") {
      setTooLong(true);
      return;
    }
    go(query.q);
  }

  function play(item: SearchTrackItemDTO) {
    if (onPlayTrack === undefined) return;
    if (readyQuery !== null) recent.remember(readyQuery);
    onPlayTrack(item);
  }

  function choose(option: Option, shift = false) {
    if (option.kind === "all" || option.kind === "recent") {
      if (option.kind === "recent") setDraft(option.q);
      go(option.q);
      return;
    }
    if (option.kind === "track" && shift && onPlayTrack !== undefined) {
      play(option.item);
      return;
    }
    if (readyQuery !== null) recent.remember(readyQuery);
    close();
    if (option.kind === "artist") {
      void navigate({ to: "/artists/$artistId", params: { artistId: option.item.artist.id } });
    } else if (option.kind === "album") {
      const { group, matched_release_id: releaseId } = option.item;
      void navigate({ to: "/albums/$groupId", params: { groupId: group.id }, search: { release: releaseId === group.representative.id ? undefined : releaseId } });
    } else {
      const { item } = option;
      // 打开曲目当前所在的发行，并定位到这一首（滚到、短暂高亮、焦点放在这一行）；不直接播放，不打断正在听的队列。
      void navigate({ to: "/albums/$groupId", params: { groupId: item.group_id }, search: { release: item.release.id, track: item.track_id } });
    }
    onNavigate?.();
  }

  function removeRecent(q: string) {
    recent.remove(q);
    setActive((index) => Math.min(index, recent.list.length - 2));
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || composing) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (!showPopup) {
        setOpen(true);
        return;
      }
      if (options.length === 0) return;
      const step = event.key === "ArrowDown" ? 1 : -1;
      setActive((activeIndex + step + options.length + (activeIndex < 0 && step < 0 ? 1 : 0)) % options.length);
    } else if (event.key === "Enter") {
      event.preventDefault();
      if (activeOption === undefined) submit();
      else choose(activeOption, event.shiftKey);
    } else if (event.key === "Delete" && activeOption?.kind === "recent") {
      event.preventDefault();
      removeRecent(activeOption.q);
    } else if (event.key === "Escape") {
      // 整屏搜索层里 Esc 交给对话框关闭。
      if (sheet) return;
      if (showPopup) {
        event.preventDefault();
        close();
      } else if (draft !== "") {
        event.preventDefault();
        setDraft("");
        setTooLong(false);
      }
    }
  }

  const optionId = (index: number) => `${listboxId}-${index}`;

  function optionProps(index: number, extra?: string) {
    const selected = index === activeIndex;
    return {
      id: optionId(index),
      role: "option" as const,
      "aria-selected": selected,
      "data-option-index": index,
      className: cx(styles.option, extra, selected && styles.active),
      onMouseDown: (event: { preventDefault: () => void }) => event.preventDefault(),
      onMouseMove: () => {
        if (index !== activeIndex) setActive(index);
      },
      onClick: () => choose(options[index] as Option),
    };
  }

  /** 行尾只给指针的小按钮：不可聚焦、对读屏隐藏（键盘有快捷键），点它不触发整行。 */
  function pointerButton(label: string, icon: ReactNode, onPress: () => void, extra?: string) {
    return (
      <span
        className={cx(styles.rowButton, extra)}
        aria-hidden="true"
        title={label}
        onClick={(event) => {
          event.stopPropagation();
          onPress();
        }}
      >
        {icon}
      </span>
    );
  }

  function renderOption(option: Option, index: number): ReactNode {
    if (option.kind === "recent") {
      return (
        <div key={`recent-${option.q}`} {...optionProps(index, styles.recent)}>
          <History size={16} aria-hidden="true" className={styles.recentIcon} />
          <span className={cx(styles.primary, styles.single)}>{option.q}</span>
          {pointerButton(m.removeRecent(option.q), <X size={14} />, () => removeRecent(option.q), styles.remove)}
        </div>
      );
    }
    if (option.kind === "all") {
      return (
        <div key="all" {...optionProps(index, styles.all)}>
          <Search size={16} aria-hidden="true" className={styles.allIcon} />
          <span className={cx(styles.primary, styles.single)}>{m.viewAllFor(option.q)}</span>
          <CornerDownLeft size={14} aria-hidden="true" className={styles.enterIcon} />
        </div>
      );
    }
    if (option.kind === "artist") {
      const { artist } = option.item;
      const meta = artistMetaText(artist);
      const note = matchNote(option.item.match, [artist.name]);
      return (
        <div key={`artist-${artist.id}`} {...optionProps(index)}>
          <ArtistMonogram id={artist.id} name={artist.name} image={artist.image} />
          <span className={styles.text}>
            <span className={styles.primary}>{artist.name}</span>
            {meta === "" ? null : <span className={styles.secondary}>{meta}</span>}
            {note === null ? null : <span className={styles.note}>{note}</span>}
          </span>
        </div>
      );
    }
    if (option.kind === "album") {
      const { group } = option.item;
      const release = group.representative;
      const artist = albumArtistOf(release);
      const note = matchNote(option.item.match, [release.album_title, artist]);
      return (
        <div key={`album-${group.id}`} {...optionProps(index)}>
          <span className={styles.thumb}>
            <Cover artwork={release.artwork} title={release.album_title} variant="thumb" />
          </span>
          <span className={styles.text}>
            <span className={styles.primary}>{release.album_title}</span>
            <span className={styles.secondary}>{artist}</span>
            {note === null ? null : <span className={styles.note}>{note}</span>}
          </span>
          {group.release_count > 1 ? (
            <span className={styles.tail}>
              <StatusTag>{m.versions(group.release_count)}</StatusTag>
            </span>
          ) : null}
        </div>
      );
    }
    const { item } = option;
    const title = trackTitleOf(item);
    const artist = trackArtistOf(item);
    const note = matchNote(item.match, [title, artist, item.release.album_title]);
    const current = nowPlaying !== null && nowPlaying.trackId === item.track_id;
    return (
      <div key={`track-${item.track_id}`} {...optionProps(index)} data-current={current ? "" : undefined}>
        <span className={styles.thumb}>
          <Cover artwork={item.release.artwork} title={item.release.album_title} variant="thumb" />
          {current ? (
            <span className={styles.nowPlaying}>
              <Equalizer playing={nowPlaying.playing} />
            </span>
          ) : null}
        </span>
        <span className={styles.text}>
          <span className={styles.primary}>{title}</span>
          <span className={styles.secondary}>
            {artist} · {item.release.album_title}
          </span>
          {note === null ? null : <span className={styles.note}>{note}</span>}
        </span>
        <span className={styles.tail}>
          <span className={styles.duration}>{formatDuration(item.duration_seconds)}</span>
          {onPlayTrack === undefined || !item.present ? null : pointerButton(m.playTrack(title), <Play size={14} />, () => play(item), styles.play)}
        </span>
      </div>
    );
  }

  let statusText = "";
  if (showPopup && readyQuery !== null) {
    if (suggestions.isError) statusText = m.suggestFailed;
    else if (!settled && options.length <= 1) statusText = m.searching;
    else if (settled && !hasAny) statusText = m.noMatches;
  }
  const suggestionCount = artistOptions.length + albumOptions.length + trackOptions.length;
  // 读屏只在建议稳定后播报一次（条数或没有结果），输入过程中不逐字打扰。
  const announced = !showPopup || readyQuery === null ? "" : suggestions.isError ? statusText : !settled ? "" : hasAny ? m.suggestionCount(suggestionCount) : statusText;
  const allOption = options.at(-1)?.kind === "all" ? options.at(-1) : undefined;
  const firstTrack = recentOptions.length + artistOptions.length + albumOptions.length;
  const keyHints =
    readyQuery === null ? (
      <>
        <KeyHint keys="↑↓">{m.keySelect}</KeyHint>
        <KeyHint keys="Enter">{m.keySearch}</KeyHint>
        <KeyHint keys="Delete">{m.keyDelete}</KeyHint>
      </>
    ) : (
      <>
        <KeyHint keys="↑↓">{m.keySelect}</KeyHint>
        <KeyHint keys="Enter">{m.keyOpen}</KeyHint>
        {activeOption?.kind === "track" && onPlayTrack !== undefined ? <KeyHint keys="Shift Enter">{m.keyPlay}</KeyHint> : null}
        <KeyHint keys="Esc">{m.keyClose}</KeyHint>
      </>
    );

  const popup = (
    <div
      className={cx(styles.popup, sheet && styles.sheetPopup)}
      data-stale={loading && options.length > 1 ? "" : undefined}
      hidden={!showPopup || (!sheet && position === null)}
      style={sheet || position === null ? undefined : { left: position.left, top: position.top, width: position.width, maxHeight: position.maxHeight }}
    >
      <div className={styles.progress} data-active={loading ? "" : undefined} aria-hidden="true" />
      {showRecent ? (
        <div className={styles.recentHead}>
          <span id={`${listboxId}-recent`}>{m.recentSearches}</span>
          <Button variant="icon" icon={<Trash2 size={15} />} label={m.clearRecent} onMouseDown={(event) => event.preventDefault()} onClick={() => {
            recent.clear();
            setActive(-1);
          }} />
        </div>
      ) : null}
      {statusText === "" ? null : (
        <p className={styles.status} aria-hidden="true">
          {statusText}
        </p>
      )}
      <div
        id={listboxId}
        role="listbox"
        aria-label={showRecent ? m.recentSearches : m.suggestions}
        aria-busy={loading ? true : undefined}
        className={styles.listbox}
      >
        <div ref={listRef} className={styles.scroll}>
          {recentOptions.map((option, index) => renderOption(option, index))}
          {artistOptions.length === 0 ? null : (
            <OptionGroup label={m.artistsLabel} sheet={sheet}>
              {artistOptions.map((option, index) => renderOption(option, recentOptions.length + index))}
            </OptionGroup>
          )}
          {albumOptions.length === 0 ? null : (
            <OptionGroup label={m.albumsLabel} sheet={sheet}>
              {albumOptions.map((option, index) => renderOption(option, recentOptions.length + artistOptions.length + index))}
            </OptionGroup>
          )}
          {trackOptions.length === 0 ? null : (
            <OptionGroup label={m.tracksLabel} sheet={sheet}>
              {trackOptions.map((option, index) => renderOption(option, firstTrack + index))}
            </OptionGroup>
          )}
        </div>
        {allOption === undefined ? null : <div className={styles.allRow}>{renderOption(allOption, options.length - 1)}</div>}
      </div>
      {options.length === 0 ? null : (
        <div className={styles.keys} aria-hidden="true">
          {keyHints}
        </div>
      )}
    </div>
  );

  return (
    <div
      className={cx(styles.box, sheet && styles.sheet, className)}
      onBlur={(event) => {
        if (sheet) return;
        if (!(event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget))) close();
      }}
    >
      <form
        role="search"
        aria-label={m.globalSearch}
        onSubmit={(event) => {
          event.preventDefault();
          submit();
        }}
      >
        <label htmlFor={inputId} className={styles.label}>
          {m.search}
        </label>
        <div ref={anchorRef} className={styles.field}>
          <Search size={16} aria-hidden="true" className={styles.icon} />
          <input
            id={inputId}
            data-global-search=""
            className={styles.input}
            type="text"
            inputMode="search"
            enterKeyHint="search"
            autoComplete="off"
            spellCheck={false}
            placeholder={m.placeholder}
            role="combobox"
            aria-expanded={showPopup}
            aria-controls={listboxId}
            aria-autocomplete="list"
            aria-activedescendant={activeOption === undefined ? undefined : optionId(activeIndex)}
            aria-describedby={tooLong ? statusId : onPlayTrack === undefined ? undefined : hintId}
            aria-invalid={tooLong ? true : undefined}
            aria-keyshortcuts={sheet ? undefined : "/"}
            value={draft}
            onChange={(event) => {
              setDraft(event.target.value);
              setTooLong(false);
              setActive(-1);
              setOpen(true);
            }}
            onFocus={() => setOpen(true)}
            onClick={() => setOpen(true)}
            onKeyDown={onKeyDown}
            onCompositionStart={() => setComposing(true)}
            onCompositionEnd={() => setComposing(false)}
          />
          {draft === "" ? (
            // 外壳的“/”快捷键（app-shell）：只在宽屏的精确指针设备上、输入框为空且没有焦点时提示（触屏与窄屏不提示）；读屏从 aria-keyshortcuts 得知。
            sheet ? null : (
              <kbd className={styles.shortcut} aria-hidden="true">
                /
              </kbd>
            )
          ) : (
            <span className={styles.clear}>
              <Button
                variant="icon"
                icon={<X size={16} />}
                label={m.clearQuery}
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => {
                  setDraft("");
                  setTooLong(false);
                  setActive(-1);
                  setOpen(true);
                  anchorRef.current?.querySelector("input")?.focus();
                }}
              />
            </span>
          )}
        </div>
        {tooLong ? (
          <p id={statusId} className={styles.error}>
            {m.queryTooLong}
          </p>
        ) : null}
      </form>
      <VisuallyHidden>
        <span id={hintId}>{m.keyboardHint}</span>
        <span role="status">{announced}</span>
      </VisuallyHidden>
      {popup}
    </div>
  );
}

function KeyHint({ keys, children }: { keys: string; children: ReactNode }) {
  return (
    <span className={styles.keyHint}>
      <kbd>{keys}</kbd>
      {children}
    </span>
  );
}

/** 一类建议：宽屏浮层里类别名在左侧窄栏、只写在第一行旁边；整屏搜索层里是组标题。 */
function OptionGroup({ label, sheet, children }: { label: string; sheet: boolean; children: ReactNode }) {
  const id = useId();
  return (
    <div role="group" aria-labelledby={id} className={cx(styles.group, sheet && styles.groupStacked)}>
      <div id={id} role="presentation" className={styles.groupLabel}>
        {label}
      </div>
      {children}
    </div>
  );
}
