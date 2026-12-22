import { type FormEvent, type RefObject, useId, useRef, useState } from "react";
import { isHttpFailure } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, LoadFailure, ModalDialog, Notice, Skeleton, TextField } from "../../../shared/ui";
import { utf8ByteLength } from "../../../shared/lib/bytes";
import { albumArtistOf, albumMeta, Cover, MAX_SEARCH_BYTES, parseSearchText, type ReleaseGroupSummaryDTO, useAlbumSearchResults } from "../../catalog";
import type { ReleaseCommands, ReleaseTarget } from "../hooks/use-release-commands";
import { governanceFailureMessages } from "./governance-messages";
import styles from "./join-album-dialog.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

/** 要移动的版本：revision 是页面读到的人工修改版本号，提交时作为预期版本。 */
type MovingRelease = ReleaseTarget & { revision: number };

type JoinAlbumDialogProps = {
  open: boolean;
  release: MovingRelease;
  /** 版本现在所在的组：搜索结果里不列它。 */
  currentGroupId: string;
  commands: ReleaseCommands;
  onClose: () => void;
};

function versionsText(group: ReleaseGroupSummaryDTO): string {
  const m = messagesFor(governanceMessages);
  return group.release_count > 1 ? m.releasesSuffix(group.release_count) : "";
}

type ResultsProps = {
  query: string;
  currentGroupId: string;
  selectedId: string | null;
  disabled: boolean;
  onSelect: (group: ReleaseGroupSummaryDTO) => void;
};

/** 搜索结果：不含版本现在所在的组。只给最相关的前几张，结果更多时提示输入更精确的搜索词。 */
function SearchResults({ query, currentGroupId, selectedId, disabled, onSelect }: ResultsProps) {
  const m = useMessages(governanceMessages);
  const results = useAlbumSearchResults(query);
  if (results.data === undefined) {
    return results.isError ? (
      <LoadFailure error={results.error} onRetry={results.refetch} title={m.searchFailed} />
    ) : (
      <Skeleton label={m.searching} lines={3} />
    );
  }
  const groups = results.data.items.filter((group) => group.id !== currentGroupId);
  const more = results.data.pagination.total > results.data.items.length;
  if (groups.length === 0) {
    return <p className={styles.hint}>{more ? m.jaNoneMore : m.jaNone}</p>;
  }
  return (
    <fieldset className={styles.results} disabled={disabled}>
      <legend className={styles.legend}>{m.jaChoose}</legend>
      <ul className={styles.list}>
        {groups.map((group) => (
          <li key={group.id}>
            <label className={styles.option}>
              <input type="radio" name="join-target" checked={selectedId === group.id} onChange={() => onSelect(group)} />
              <span className={styles.cover}>
                <Cover artwork={group.representative.artwork} title={group.representative.title} variant="thumb" size={48} />
              </span>
              <span className={styles.text}>
                <span className={styles.optionTitle}>{group.representative.title}</span>{" "}
                <span className={styles.optionMeta}>
                  {albumArtistOf(group.representative)} · {albumMeta(group.representative)}
                  {versionsText(group)}
                </span>
              </span>
            </label>
          </li>
        ))}
      </ul>
      {more ? <p className={styles.hint}>{m.jaShownFirst(results.data.items.length)}</p> : null}
    </fieldset>
  );
}

type FormProps = {
  titleId: string;
  headingRef: RefObject<HTMLHeadingElement | null>;
  release: MovingRelease;
  currentGroupId: string;
  commands: ReleaseCommands;
  onClose: () => void;
};

function JoinAlbumForm({ titleId, headingRef, release, currentGroupId, commands, onClose }: FormProps) {
  const m = useMessages(governanceMessages);
  const [draft, setDraft] = useState("");
  const [query, setQuery] = useState<string | undefined>(undefined);
  const [searchError, setSearchError] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  // 选中的专辑从当前结果里取：搜索词变了、结果刷新后它不在了，就等于没有选中（不会提交一个看不见的专辑）。
  const results = useAlbumSearchResults(query);
  const selected = results.data?.items.find((group) => group.id === selectedId && group.id !== currentGroupId) ?? null;

  const commandState = commands.state;
  const pending = commandState.status === "pending" && commandState.command.kind === "join";
  const failed = commandState.status === "failed" && commandState.command.kind === "join" && commandState.command.release.id === release.id ? commandState : null;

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
    setSelectedId(null);
    commands.dismiss();
  };

  const confirm = () => {
    // 成功之后页面已经带到新的专辑（命令 hook 的 onMoved），这里只关闭对话框。
    if (failed?.uncertain) {
      commands.retry({ onSucceeded: onClose });
      return;
    }
    if (selected === null) return;
    commands.submit({ kind: "join", release, revision: release.revision, group: { id: selected.id, title: selected.representative.title } }, { onSucceeded: onClose });
  };

  return (
    <>
      <DialogHeader titleId={titleId} title={m.jaTitle} headingRef={headingRef} onClose={() => { commands.dismiss(); onClose(); }} closeDisabled={pending} />
      <DialogBody>
        <p className={styles.lead}>
          {m.jaLead(release.title)}
        </p>
        <form role="search" aria-label={m.jaSearchForm} className={styles.search} onSubmit={search}>
          <div className={styles.searchRow}>
            <div className={styles.searchField}>
              <TextField
                label={m.jaSearch}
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
        {query === undefined ? null : <SearchResults query={query} currentGroupId={currentGroupId} selectedId={selected?.id ?? null} disabled={pending} onSelect={(group) => setSelectedId(group.id)} />}
      </DialogBody>
      <DialogFooter
        divided
        notes={
          <>
            {selected === null ? null : (
              <p className={styles.preview} role="status">
                {m.jaPreview(selected.representative.title, selected.release_count)}
              </p>
            )}
            {failed === null ? null : failed.uncertain ? (
              <FailureNotice error={failed.error} context="write" messages={governanceFailureMessages} title={m.outcomeUnknown} />
            ) : isHttpFailure(failed.failure, 409, "revision_conflict") ? (
              <Notice tone="warning" title={m.jaChanged}>
                {m.jaChangedBody}
              </Notice>
            ) : (
              <FailureNotice error={failed.error} context="write" messages={governanceFailureMessages} title={m.jaFailed} />
            )}
          </>
        }
      >
        <Button
          onClick={() => {
            commands.dismiss();
            onClose();
          }}
          disabled={pending}
        >
          {m.cancel}
        </Button>
        <Button variant="primary" busy={pending} disabled={selected === null && !failed?.uncertain} onClick={confirm}>
          {pending ? m.jaJoining : failed?.uncertain ? m.jaRetry : m.jaJoin}
        </Button>
      </DialogFooter>
    </>
  );
}

/**
 * 把这个版本归入其他专辑（管理员）：按搜索词找专辑，选中后预览会和哪张专辑放在一起，确认后提交。
 * 搜索结果不含这个版本现在所在的专辑；409 与目标专辑已不存在时对话框保持打开并说明；结果不确定时“归入”变成用同一个幂等键“重试归入”。
 */
export function JoinAlbumDialog({ open, release, currentGroupId, commands, onClose }: JoinAlbumDialogProps) {
  const titleId = useId();
  // 初始焦点在标题上：对话框里的内容随搜索变化，标题是稳定的落点。
  const headingRef = useRef<HTMLHeadingElement>(null);
  const pending = commands.state.status === "pending" && commands.state.command.kind === "join";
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
      <JoinAlbumForm titleId={titleId} headingRef={headingRef} release={release} currentGroupId={currentGroupId} commands={commands} onClose={onClose} />
    </ModalDialog>
  );
}
