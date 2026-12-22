import { Search, X } from "lucide-react";
import { type FormEvent, useRef, useState } from "react";
import { Button, LoadFailure, QueryFailure, Skeleton, TextField } from "../../../shared/ui";
import { utf8ByteLength } from "../../../shared/lib/bytes";
import { albumArtistOf, albumMeta, Cover, MAX_SEARCH_BYTES, parseSearchText, type ReleaseGroupSummaryDTO, type ReleaseSummaryDTO, useAlbum, useAlbumSearchResults } from "../../catalog";
import type { ClaimSuggestionDTO } from "../api/decoders";
import { suggestionReasonText } from "../claim-text";
import styles from "./claim-target-picker.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type PickerProps = {
  suggestions: readonly ClaimSuggestionDTO[];
  /** 选中的新版本（地址里的 target）；没有时为 undefined。 */
  selectedId: string | undefined;
  onSelect: (releaseId: string) => void;
};

/** 单选项：封面、标题与说明；整块是一个 label，点哪里都选中。 */
function Option({ name, checked, onChange, release, extra, recommended = false }: { name: string; checked: boolean; onChange: () => void; release: ReleaseSummaryDTO; extra: string; recommended?: boolean }) {
  const m = useMessages(governanceMessages);
  return (
    <label className={styles.option}>
      <input type="radio" name={name} checked={checked} onChange={onChange} className={styles.radio} />
      <span className={styles.cover}>
        <Cover artwork={release.artwork} title={release.title} variant="thumb" size={40} />
      </span>
      <span className={styles.text}>
        <span className={styles.optionTitle}>
          {release.title}
          {recommended ? <span className={styles.recommended}>{m.ctRecommended}</span> : null}
        </span>
        <span className={styles.optionMeta}>
          {albumArtistOf(release)} · {albumMeta(release)}
          {extra === "" ? "" : ` · ${extra}`}
        </span>
      </span>
    </label>
  );
}

/** 推荐的发行：按旧版本最后的文件路径推荐，每项写明理由。 */
function Suggestions({ suggestions, selectedId, onSelect }: PickerProps) {
  const m = useMessages(governanceMessages);
  if (suggestions.length === 0) return <p className={styles.hint}>{m.ctNoSuggestions}</p>;
  return (
    <fieldset className={styles.group}>
      <legend className={styles.hiddenLegend}>{m.ctSuggested}</legend>
      <ul className={styles.cards}>
        {suggestions.map((suggestion, index) => (
          <li key={suggestion.release.id}>
            <Option
              recommended={index === 0}
              name="claim-target"
              checked={selectedId === suggestion.release.id}
              onChange={() => onSelect(suggestion.release.id)}
              release={suggestion.release}
              extra={[suggestion.edition, suggestionReasonText(suggestion)].filter((part) => part !== null && part !== "").join(" · ")}
            />
          </li>
        ))}
      </ul>
    </fieldset>
  );
}

/** 专辑里的版本：专辑只有一个版本时不用再选，直接选中它；有多个版本时让管理员选其中一个。 */
function GroupVersions({ group, selectedId, onSelect }: { group: ReleaseGroupSummaryDTO; selectedId: string | undefined; onSelect: (releaseId: string) => void }) {
  const m = useMessages(governanceMessages);
  const detail = useAlbum(group.id);
  if (detail.status === "error") return <QueryFailure query={detail} />;
  if (detail.data === undefined) return <Skeleton label={m.ctLoading} lines={2} />;
  return (
    <fieldset className={styles.group}>
      <legend className={styles.legend}>{m.ctChooseRelease(group.representative.title)}</legend>
      <ul className={styles.list}>
        {detail.data.releases.map((release) => (
          <li key={release.id}>
            <Option name="claim-target-version" checked={selectedId === release.id} onChange={() => onSelect(release.id)} release={release} extra="" />
          </li>
        ))}
      </ul>
    </fieldset>
  );
}

/** 搜索结果：只给最相关的前几张；选中一张专辑后再选它的版本。 */
function SearchResults({ query, selectedId, onSelect }: { query: string; selectedId: string | undefined; onSelect: (releaseId: string) => void }) {
  const m = useMessages(governanceMessages);
  const results = useAlbumSearchResults(query);
  const [groupId, setGroupId] = useState<string | null>(null);
  if (results.data === undefined) {
    return results.isError ? <LoadFailure error={results.error} onRetry={results.refetch} title={m.searchFailed} /> : <Skeleton label={m.searching} lines={3} />;
  }
  const groups = results.data.items;
  const more = results.data.pagination.total > groups.length;
  if (groups.length === 0) return <p className={styles.hint}>{m.ctNoMatch}</p>;
  const chosen = groups.find((group) => group.id === groupId) ?? null;
  return (
    <>
      <fieldset className={styles.group}>
        <legend className={styles.legend}>{m.chooseAlbum}</legend>
        <ul className={styles.list}>
          {groups.map((group) => (
            <li key={group.id}>
              <Option
                name="claim-search-album"
                checked={groupId === group.id}
                onChange={() => {
                  setGroupId(group.id);
                  // 专辑只有一个版本：不用再选，直接选中它。
                  if (group.release_count === 1) onSelect(group.representative.id);
                }}
                release={group.representative}
                extra={group.release_count > 1 ? m.releasesCount(group.release_count) : ""}
              />
            </li>
          ))}
        </ul>
        {more ? <p className={styles.hint}>{m.jaShownFirst(groups.length)}</p> : null}
      </fieldset>
      {chosen !== null && chosen.release_count > 1 ? <GroupVersions group={chosen} selectedId={selectedId} onSelect={onSelect} /> : null}
    </>
  );
}

/**
 * 选择接替旧版本的新版本：先是按文件路径与目录推荐的发行（单选），然后是“搜索其他版本”——按搜索词找专辑（与“归入其他专辑”同一个搜索），
 * 选中专辑后再选它的版本（专辑只有一个版本就直接选中）。别的目录、别的扫描目录里的版本都能这样选到。选择写进地址，由调用方持有。
 */
export function ClaimTargetPicker({ suggestions, selectedId, onSelect }: PickerProps) {
  const m = useMessages(governanceMessages);
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState("");
  const [query, setQuery] = useState<string | undefined>(undefined);
  const [searchError, setSearchError] = useState<string | null>(null);
  const toggleRef = useRef<HTMLDivElement>(null);

  const search = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const bytes = utf8ByteLength(draft.trim());
    if (bytes > MAX_SEARCH_BYTES) {
      setSearchError(m.queryTooLong);
      return;
    }
    const text = parseSearchText(draft);
    if (text === undefined) {
      setSearchError(m.queryEmpty);
      return;
    }
    setSearchError(null);
    setQuery(text);
  };
  const close = () => {
    setOpen(false);
    setQuery(undefined);
    toggleRef.current?.querySelector("button")?.focus();
  };

  return (
    <div className={styles.picker}>
      <div className={styles.toolbar} ref={toggleRef}>
        <span className={styles.legend}>{suggestions.length === 0 ? m.ctNoneSuggested : m.ctSuggested}</span>
        <Button
          variant="icon"
          icon={open ? <X size={16} /> : <Search size={16} />}
          label={open ? m.ctCollapse : m.ctSearchOther}
          aria-expanded={open}
          onClick={() => (open ? close() : setOpen(true))}
        />
      </div>
      {open ? (
        <form
          role="search"
          aria-label={m.ctSearchOther}
          className={styles.search}
          onSubmit={search}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              event.stopPropagation();
              close();
            }
          }}
        >
          <div className={styles.searchRow}>
            <div className={styles.searchField}>
              <TextField
                label={m.ctSearchOther}
                type="text"
                inputMode="search"
                enterKeyHint="search"
                autoComplete="off"
                autoFocus
                value={draft}
                error={searchError}
                onChange={(event) => setDraft(event.target.value)}
              />
            </div>
            <div className={styles.searchButton}>
              <Button type="submit">{m.search}</Button>
            </div>
          </div>
        </form>
      ) : null}
      {open && query !== undefined ? <SearchResults key={query} query={query} selectedId={selectedId} onSelect={onSelect} /> : null}
      <Suggestions suggestions={suggestions} selectedId={selectedId} onSelect={onSelect} />
    </div>
  );
}
