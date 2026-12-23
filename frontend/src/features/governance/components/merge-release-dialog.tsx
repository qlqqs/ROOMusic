import { type FormEvent, type RefObject, useId, useRef, useState } from "react";
import { isHttpFailure } from "../../../shared/api";
import { formatCount } from "../../../shared/lib/number";
import { Button, DialogBody, DialogHeader, FailureNotice, LoadFailure, ModalDialog, Notice, QueryFailure, Skeleton, TextField } from "../../../shared/ui";
import { utf8ByteLength } from "../../../shared/lib/bytes";
import { albumArtistOf, albumMeta, Cover, MAX_SEARCH_BYTES, parseSearchText, type ReleaseGroupSummaryDTO, useAlbum, useAlbumSearchResults } from "../../catalog";
import type { MergePreviewDTO } from "../api/decoders";
import { useMergePreview } from "../hooks/use-merge-preview";
import type { ReleaseCommands, ReleaseTarget } from "../hooks/use-release-commands";
import { governanceFailureMessages } from "./governance-messages";
import styles from "./join-album-dialog.module.css";
import own from "./merge-release-dialog.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type MergeReleaseDialogProps = {
  open: boolean;
  /** 目标：页面正在看的版本，别的版本的碟接在它后面。 */
  release: ReleaseTarget;
  /** 目标所在的专辑：先列出这张专辑的其他版本（被扫描拆开的两半最常见的样子）。 */
  groupId: string;
  commands: ReleaseCommands;
  onClose: () => void;
};

type Version = { id: string; title: string; artist: string | null; album_artist: string | null; year: number | null; medium_count: number; track_count: number };
type VersionChoice = { id: string; title: string };

function VersionOptions({ versions, name, selectedId, disabled, legend, onSelect }: { versions: readonly Version[]; name: string; selectedId: string | null; disabled: boolean; legend: string; onSelect: (version: VersionChoice) => void }) {
  return (
    <fieldset className={styles.results} disabled={disabled}>
      <legend className={styles.legend}>{legend}</legend>
      <ul className={styles.list}>
        {versions.map((version) => (
          <li key={version.id}>
            <label className={own.version}>
              <input type="radio" name={name} checked={selectedId === version.id} onChange={() => onSelect({ id: version.id, title: version.title })} />
              <span className={styles.text}>
                <span className={styles.optionTitle}>{version.title}</span>{" "}
                <span className={styles.optionMeta}>
                  {albumArtistOf({ album_artist: version.album_artist, artist: version.artist ?? "" })} · {albumMeta(version)}
                </span>
              </span>
            </label>
          </li>
        ))}
      </ul>
    </fieldset>
  );
}

/** 这张专辑的其他版本；只有当前版本时什么也不显示。 */
function SiblingVersions({ groupId, releaseId, selectedId, disabled, onSelect }: { groupId: string; releaseId: string; selectedId: string | null; disabled: boolean; onSelect: (version: VersionChoice) => void }) {
  const m = useMessages(governanceMessages);
  const album = useAlbum(groupId);
  const siblings = album.data?.releases.filter((version) => version.id !== releaseId) ?? [];
  if (siblings.length === 0) return null;
  return <VersionOptions versions={siblings} name="merge-sibling" legend={m.mrSiblings} selectedId={selectedId} disabled={disabled} onSelect={onSelect} />;
}

/** 搜到的专辑里选一个之后，列出它的版本（不含目标本身）。 */
function AlbumVersions({ groupId, releaseId, selectedId, disabled, onSelect }: { groupId: string; releaseId: string; selectedId: string | null; disabled: boolean; onSelect: (version: VersionChoice) => void }) {
  const m = useMessages(governanceMessages);
  const album = useAlbum(groupId);
  if (album.data === undefined) {
    return album.isError ? <LoadFailure error={album.error} onRetry={album.refetch} title={m.mrLoadFailed} /> : <Skeleton label={m.mrLoading} lines={2} />;
  }
  const versions = album.data.releases.filter((version) => version.id !== releaseId);
  if (versions.length === 0) return <p className={styles.hint}>{m.mrNoOthers}</p>;
  return <VersionOptions versions={versions} name="merge-found" legend={m.mrReleasesOf(album.data.representative.title)} selectedId={selectedId} disabled={disabled} onSelect={onSelect} />;
}

function SearchResults({ query, currentGroupId, selectedId, disabled, onSelect }: { query: string; currentGroupId: string; selectedId: string | null; disabled: boolean; onSelect: (group: ReleaseGroupSummaryDTO) => void }) {
  const m = useMessages(governanceMessages);
  const results = useAlbumSearchResults(query);
  if (results.data === undefined) {
    return results.isError ? <LoadFailure error={results.error} onRetry={results.refetch} title={m.searchFailed} /> : <Skeleton label={m.searching} lines={3} />;
  }
  const groups = results.data.items.filter((group) => group.id !== currentGroupId);
  if (groups.length === 0) return <p className={styles.hint}>{m.mrNoAlbums}</p>;
  return (
    <fieldset className={styles.results} disabled={disabled}>
      <legend className={styles.legend}>{m.chooseAlbum}</legend>
      <ul className={styles.list}>
        {groups.map((group) => (
          <li key={group.id}>
            <label className={styles.option}>
              <input type="radio" name="merge-album" checked={selectedId === group.id} onChange={() => onSelect(group)} />
              <span className={styles.cover}>
                <Cover artwork={group.representative.artwork} title={group.representative.title} variant="thumb" size={48} />
              </span>
              <span className={styles.text}>
                <span className={styles.optionTitle}>{group.representative.title}</span>{" "}
                <span className={styles.optionMeta}>
                  {albumArtistOf(group.representative)} · {albumMeta(group.representative)}
                  {group.release_count > 1 ? m.releasesSuffix(group.release_count) : ""}
                </span>
              </span>
            </label>
          </li>
        ))}
      </ul>
    </fieldset>
  );
}

/** 合并期间不生效、撤销之后恢复的来源上的内容；没有时是 null。 */
function hiddenText(preview: MergePreviewDTO): string | null {
  const m = messagesFor(governanceMessages);
  const { hidden } = preview;
  const parts = [
    hidden.corrections === 0 ? null : m.mrCorrections(formatCount(hidden.corrections)),
    hidden.reviews === 0 ? null : m.mrReviews(formatCount(hidden.reviews)),
    hidden.default_version ? m.mrDefault : null,
    hidden.external_artwork ? m.mrArtwork : null,
    hidden.links === 0 ? null : m.mrLinks,
    hidden.artist_overrides === 0 ? null : m.mrArtists,
  ].filter((part) => part !== null);
  return parts.length === 0 ? null : m.mrHidden(preview.source.title, parts.join(m.listJoin));
}

/** 一碟的说明：“第 2 碟 · 来自《…》 · 12 首”；碟有自己的标题时写上（扫描给没有标题的碟记的是“Medium”）。 */
function mediumText(medium: MergePreviewDTO["media"][number], preview: MergePreviewDTO): string {
  const m = messagesFor(governanceMessages);
  const from = medium.from_release === preview.source.id ? preview.source.title : preview.target.title;
  const title = medium.title === "" || medium.title === "Medium" ? "" : medium.title;
  return m.mrMedium(medium.position_after, title, from, formatCount(medium.track_count));
}

function MergePreview({ release, source, commands, onClose }: { release: ReleaseTarget; source: VersionChoice; commands: ReleaseCommands; onClose: () => void }) {
  const m = useMessages(governanceMessages);
  const preview = useMergePreview(release.id, source.id);
  const state = commands.state;
  const pending = state.status === "pending" && state.command.kind === "merge";
  const failed = state.status === "failed" && state.command.kind === "merge" ? state : null;
  if (preview.status === "error") {
    return <QueryFailure query={preview} messages={governanceFailureMessages} title={m.mrCannot} />;
  }
  if (preview.data === undefined) return <Skeleton label={m.mrPreviewing} lines={4} />;
  const data = preview.data;
  const hidden = hiddenText(data);
  const confirm = () => {
    if (failed?.uncertain) {
      commands.retry({ onSucceeded: onClose });
      return;
    }
    commands.submit({ kind: "merge", release, source: { id: data.source.id, title: data.source.title }, token: data.token }, { onSucceeded: onClose });
  };
  return (
    <section className={own.preview} aria-labelledby="merge-preview-title">
      <h3 id="merge-preview-title" className={own.previewTitle}>
        {m.mrAfter(data.target.title)}
      </h3>
      <ol className={own.media} aria-label={m.mrMedia}>
        {data.media.map((medium) => (
          <li key={medium.medium_id} data-source={medium.from_release === data.source.id ? "" : undefined}>
            {mediumText(medium, data)}
          </li>
        ))}
      </ol>
      <ul className={own.notes}>
        <li>{m.mrSourceGone(data.source.title)}</li>
        {hidden === null ? null : <li>{hidden}</li>}
        {data.favorites_moved === 0 ? null : <li>{m.mrFavorites(data.source.title, formatCount(data.favorites_moved))}</li>}
        <li>{m.mrUndoHint}</li>
      </ul>
      {failed === null ? null : failed.uncertain ? (
        <FailureNotice error={failed.error} context="write" messages={governanceFailureMessages} title={m.outcomeUnknown} />
      ) : isHttpFailure(failed.failure, 409, "merge_changed") ? (
        <Notice tone="warning" title={m.mrChanged}>
          {m.mrChangedBody}
        </Notice>
      ) : (
        <FailureNotice error={failed.error} context="write" messages={governanceFailureMessages} title={m.mrFailed} />
      )}
      <div className={styles.actions}>
        <Button
          onClick={() => {
            commands.dismiss();
            onClose();
          }}
          disabled={pending}
        >
          {m.cancel}
        </Button>
        <Button variant="primary" busy={pending} onClick={confirm}>
          {pending ? m.mrMerging : failed?.uncertain ? m.mrRetry : m.mrConfirm(data.source.title)}
        </Button>
      </div>
    </section>
  );
}

function MergeReleaseForm({ titleId, headingRef, release, groupId, commands, onClose }: Omit<MergeReleaseDialogProps, "open"> & { titleId: string; headingRef: RefObject<HTMLHeadingElement | null> }) {
  const m = useMessages(governanceMessages);
  const [source, setSource] = useState<VersionChoice | null>(null);
  const [draft, setDraft] = useState("");
  const [query, setQuery] = useState<string | undefined>(undefined);
  const [searchError, setSearchError] = useState<string | null>(null);
  const [albumId, setAlbumId] = useState<string | null>(null);
  const pending = commands.state.status === "pending" && commands.state.command.kind === "merge";
  const choose = (version: VersionChoice) => {
    commands.dismiss();
    setSource(version);
  };

  const search = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (utf8ByteLength(draft.trim()) > MAX_SEARCH_BYTES) {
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
    setAlbumId(null);
  };

  return (
    <>
      <DialogHeader titleId={titleId} title={m.mrTitle} headingRef={headingRef} onClose={() => { commands.dismiss(); onClose(); }} closeDisabled={pending} />
      <DialogBody>
      <p className={styles.lead}>{m.mrLead(release.title)}</p>
      <SiblingVersions groupId={groupId} releaseId={release.id} selectedId={source?.id ?? null} disabled={pending} onSelect={choose} />
      <form role="search" aria-label={m.mrSearchForm} className={styles.search} onSubmit={search}>
        <div className={styles.searchRow}>
          <div className={styles.searchField}>
            <TextField
              label={m.mrSearchLabel}
              type="text"
              inputMode="search"
              enterKeyHint="search"
              autoComplete="off"
              value={draft}
              error={searchError}
              disabled={pending}
              onChange={(event) => setDraft(event.target.value)}
            />
          </div>
          <div className={styles.searchButton}>
            <Button type="submit" disabled={pending}>
              {m.search}
            </Button>
          </div>
        </div>
      </form>
      {query === undefined ? null : <SearchResults query={query} currentGroupId={groupId} selectedId={albumId} disabled={pending} onSelect={(group) => setAlbumId(group.id)} />}
      {albumId === null ? null : <AlbumVersions groupId={albumId} releaseId={release.id} selectedId={source?.id ?? null} disabled={pending} onSelect={choose} />}
      {source === null ? (
        <div className={styles.actions}>
          <Button onClick={onClose}>{m.cancel}</Button>
        </div>
      ) : (
        <MergePreview release={release} source={source} commands={commands} onClose={onClose} />
      )}
      </DialogBody>
    </>
  );
}

/**
 * 把另一个版本整张并入当前版本（M7 H，管理员）：先列出这张专辑的其他版本，也可以搜索别的专辑再选版本；选中后显示并入后的碟序、
 * 合并期间不生效的内容与收藏的去向，确认后提交。预览之后有扫描或修改（409 merge_changed）时预览随刷新重新读取；结果不确定时按钮变成用同一个键重试。
 */
export function MergeReleaseDialog({ open, release, groupId, commands, onClose }: MergeReleaseDialogProps) {
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const pending = commands.state.status === "pending" && commands.state.command.kind === "merge";
  return (
    <ModalDialog
      open={open}
      titleId={titleId}
      initialFocus={headingRef}
      size="lg"
      onRequestClose={() => {
        if (!pending) onClose();
      }}
    >
      <MergeReleaseForm titleId={titleId} headingRef={headingRef} release={release} groupId={groupId} commands={commands} onClose={onClose} />
    </ModalDialog>
  );
}
