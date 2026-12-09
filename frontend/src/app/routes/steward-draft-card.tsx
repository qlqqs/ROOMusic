import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Check, ChevronDown, ListEnd, ListMusic } from "lucide-react";
import { useId, useState, useSyncExternalStore } from "react";
import { useViewerScope, viewerQueryKey } from "../../features/auth";
import { Cover, fetchTrackSummaries, trackArtistOf, trackTitleOf, type TrackSummaryDTO } from "../../features/catalog";
import { CreatePlaylistDialog } from "../../features/personal";
import { usePlaybackCapabilities, usePlayerEngine, type PlayerTrack } from "../../features/player";
import type { StewardDraftPlaylist } from "../../features/steward";
import { useMessages } from "../../shared/i18n";
import { formatDuration, formatSpokenDuration } from "../../shared/lib/duration";
import { Button, FailureNotice, PlayButton, useToast } from "../../shared/ui";
import { stewardDraftMessages } from "./steward-draft-messages";
import { queueFullText } from "./track-actions";
import { playerTrackOfSummary, unplayableReason } from "./track-playback";
import styles from "./steward-draft-card.module.css";

// 管家给出的歌单草稿卡（由 app 组合：steward 不导入 catalog、personal 与 player）。
// 工具结果只有曲目 ID，曲目详情由卡片按 ID 读；保存后的歌单记在这台浏览器上（按草稿 ID 与版本），刷新后仍显示“已保存”。

/** 列表先显示的首数，其余收起，免得一张卡占满对话。 */
const SHOWN = 6;
const toastKey = "steward-draft";

export function renderStewardDraftPlaylist(draft: StewardDraftPlaylist) {
  return draft.supersededBy === null ? <DraftCard draft={draft} /> : <SupersededDraft draft={draft} supersededBy={draft.supersededBy} />;
}

/** 同一份草稿的旧版本收成一行，点开还能看。 */
function SupersededDraft({ draft, supersededBy }: { draft: StewardDraftPlaylist; supersededBy: number }) {
  const m = useMessages(stewardDraftMessages);
  const [open, setOpen] = useState(false);
  const bodyId = useId();
  return (
    <div className={styles.superseded} data-open={open ? "" : undefined}>
      <button type="button" className={styles.supersededLine} aria-expanded={open} aria-controls={bodyId} onClick={() => setOpen((value) => !value)}>
        <ListMusic size={14} aria-hidden="true" />
        <span className={styles.supersededText}>{m.superseded(draft.title, draft.version, supersededBy)}</span>
        <ChevronDown className={styles.chevron} size={14} aria-hidden="true" />
      </button>
      {open ? (
        <div id={bodyId}>
          <DraftCard draft={draft} />
        </div>
      ) : null}
    </div>
  );
}

function DraftCard({ draft }: { draft: StewardDraftPlaylist }) {
  const m = useMessages(stewardDraftMessages);
  const summaries = useDraftSummaries(draft);
  const [saved, setSaved] = useSavedPlaylist(draft.key);
  const [expanded, setExpanded] = useState(false);
  const [diffOpen, setDiffOpen] = useState(true);
  const [saving, setSaving] = useState(false);
  const titleId = useId();
  const diffId = useId();
  const byId = summaries.data;
  const tracks = byId === undefined ? [] : draft.trackIds.flatMap((id) => byId.get(id) ?? []);
  const missing = byId === undefined ? 0 : draft.trackIds.length - tracks.length;
  const change = changeOf(draft);
  const rest = tracks.length - SHOWN;
  const shown = expanded ? tracks : tracks.slice(0, SHOWN);
  return (
    <section className={styles.card} data-draft={saved === null ? "" : undefined} aria-labelledby={titleId}>
      <header className={styles.head}>
        <ListMusic className={styles.headIcon} size={16} aria-hidden="true" />
        <h3 id={titleId} className={styles.title}>
          <span className={styles.titleText}>{draft.title}</span>{" "}
          <span className={styles.version}>{m.version(draft.version)}</span>
        </h3>
        <p className={styles.meta}>
          <span>{m.meta(draft.trackIds.length, formatSpokenDuration(draft.durationSeconds))}</span>
          {change === null ? null : (
            <span className={styles.change} aria-label={m.change(draft.version - 1, change.added.length, change.removed.length)}>
              <span data-kind="add" aria-hidden="true">+{change.added.length}</span>
              <span data-kind="del" aria-hidden="true">−{change.removed.length}</span>
            </span>
          )}
          {missing > 0 ? <span>{m.missing(missing)}</span> : null}
        </p>
      </header>
      {draft.note === "" ? null : <p className={styles.note}>{draft.note}</p>}
      {summaries.isError ? (
        <div className={styles.failure}>
          <FailureNotice error={summaries.error} context="read" title={m.loadFailed} action={<Button onClick={() => void summaries.refetch()}>{m.retry}</Button>} />
        </div>
      ) : null}
      {change === null || byId === undefined ? null : (
        <>
          <button type="button" className={styles.section} aria-expanded={diffOpen} aria-controls={diffId} onClick={() => setDiffOpen((value) => !value)}>
            <span>{m.changeHead(draft.version - 1)}</span>
            <ChevronDown className={styles.chevron} size={13} aria-hidden="true" />
          </button>
          {diffOpen ? (
            <ul id={diffId} className={styles.list}>
              {change.removed.flatMap((id) => byId.get(id) ?? []).map((track) => <TrackRow key={`-${track.track_id}`} track={track} kind="del" />)}
              {change.added.flatMap((id) => byId.get(id) ?? []).map((track) => <TrackRow key={`+${track.track_id}`} track={track} kind="add" />)}
            </ul>
          ) : null}
          <p className={styles.section} data-static="">{m.allTracks}</p>
        </>
      )}
      <ul className={styles.list} aria-busy={summaries.isPending} data-loading={summaries.isPending ? "" : undefined}>
        {summaries.isPending
          ? Array.from({ length: Math.min(SHOWN, draft.trackIds.length) }, (_, index) => <li key={index} className={styles.placeholder} aria-hidden="true" />)
          : shown.map((track) => <TrackRow key={track.track_id} track={track} kind={null} />)}
      </ul>
      {rest > 0 ? (
        <button type="button" className={styles.expand} aria-expanded={expanded} onClick={() => setExpanded((value) => !value)}>
          <ChevronDown className={styles.chevron} size={14} aria-hidden="true" />
          {expanded ? m.showLess : m.showRest(rest)}
        </button>
      ) : null}
      <footer className={styles.footer}>
        <DraftPlayback draft={draft} tracks={byId === undefined ? null : tracks} />
        <span className={styles.spacer} />
        {saved === null ? (
          <Button icon={<ListMusic size={16} />} disabled={byId === undefined} onClick={() => setSaving(true)}>
            {m.save}
          </Button>
        ) : (
          <span className={styles.saved}>
            <Check size={16} aria-hidden="true" />
            {m.savedAs}
            <Link to="/me/playlists/$playlistId" params={{ playlistId: saved.id }} search={{}} className={styles.savedLink}>
              {saved.name}
            </Link>
          </span>
        )}
      </footer>
      {saving ? (
        <CreatePlaylistDialog
          open
          title={m.saveTitle}
          initialName={draft.title}
          trackIds={tracks.map((track) => track.track_id)}
          submitLabel={m.save}
          onCreated={(result) => {
            setSaving(false);
            setSaved({ id: result.playlist.id, name: result.playlist.name });
          }}
          onClose={() => setSaving(false)}
        />
      ) : null}
    </section>
  );
}

function TrackRow({ track, kind }: { track: TrackSummaryDTO; kind: "add" | "del" | null }) {
  const title = trackTitleOf(track);
  return (
    <li className={styles.row} data-kind={kind ?? undefined}>
      <span className={styles.thumb}>
        <Cover artwork={track.release.artwork} title={title} variant="thumb" />
      </span>
      <span className={styles.rowText}>
        <span className={styles.rowTitle}>{title}</span>
        <span className={styles.rowArtist}>{trackArtistOf(track)}</span>
      </span>
      <span className={styles.duration}>{formatDuration(track.duration_seconds)}</span>
    </li>
  );
}

/** 播放（替换当前播放区的队列）与加入队列：只放在场、这里能播放的曲目。 */
function DraftPlayback({ draft, tracks }: { draft: StewardDraftPlaylist; tracks: readonly TrackSummaryDTO[] | null }) {
  const m = useMessages(stewardDraftMessages);
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const toast = useToast();
  const table = capability.data;
  const ready = tracks !== null && table !== undefined;
  function playable(): PlayerTrack[] {
    if (tracks === null || table === undefined) return [];
    return tracks.flatMap((item) => {
      const track = playerTrackOfSummary(item);
      return unplayableReason(track, item.present, table) === null ? [track] : [];
    });
  }
  function run(kind: "play" | "enqueue") {
    const list = playable();
    const skipped = (tracks?.length ?? 0) - list.length;
    if (list.length === 0) {
      toast.show({ key: toastKey, tone: "warning", message: m.nothingPlayable });
      return;
    }
    const result = kind === "play" ? engine.playTracks(list) : engine.enqueue(list);
    if (result === "queue_full") {
      toast.show({ key: toastKey, tone: "warning", message: queueFullText() });
      return;
    }
    if (kind === "play") {
      toast.show({ key: toastKey, tone: skipped > 0 ? "warning" : "info", message: skipped > 0 ? m.playingPart(list.length, skipped) : m.playing(list.length) });
    } else {
      toast.show({ key: toastKey, tone: skipped > 0 ? "warning" : "info", message: skipped > 0 ? m.enqueuedPart(list.length, skipped) : m.enqueued(list.length) });
    }
  }
  return (
    <>
      <PlayButton size="bar" tone="ink" label={m.play(draft.title)} disabled={!ready} busy={tracks === null} onClick={() => run("play")} />
      <Button variant="icon" icon={<ListEnd size={18} />} label={m.enqueue(draft.title)} disabled={!ready} onClick={() => run("enqueue")} />
    </>
  );
}

/** 这一版加入与去掉的曲目；第 1 版或只改了顺序、标题时没有。 */
function changeOf(draft: StewardDraftPlaylist): { added: string[]; removed: string[] } | null {
  if (draft.previousTrackIds === null) return null;
  const before = new Set(draft.previousTrackIds);
  const after = new Set(draft.trackIds);
  const added = draft.trackIds.filter((id) => !before.has(id));
  const removed = draft.previousTrackIds.filter((id) => !after.has(id));
  return added.length === 0 && removed.length === 0 ? null : { added, removed };
}

/** 这一版与上一版涉及的所有曲目的摘要，按 ID 索引；草稿是对话里的定稿，读一次就够。 */
function useDraftSummaries(draft: StewardDraftPlaylist) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: viewerQueryKey(generation, "steward", "draft-tracks", draft.key),
    queryFn: async ({ signal }) => {
      const ids = [...new Set([...draft.trackIds, ...(draft.previousTrackIds ?? [])])];
      const response = await fetchTrackSummaries(ids, signal);
      return new Map(response.data.items.map((item) => [item.track_id, item]));
    },
    staleTime: Number.POSITIVE_INFINITY,
  });
}

type SavedPlaylist = { id: string; name: string };

const savedPrefix = "roomusic:steward-draft-saved:";
const savedListeners = new Set<() => void>();

function storage(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

function readSaved(key: string): string | null {
  try {
    return storage()?.getItem(savedPrefix + key) ?? null;
  } catch {
    return null;
  }
}

function parseSaved(raw: string | null): SavedPlaylist | null {
  if (raw === null) return null;
  try {
    const value: unknown = JSON.parse(raw);
    if (typeof value !== "object" || value === null) return null;
    const { id, name } = value as Record<string, unknown>;
    return typeof id === "string" && typeof name === "string" ? { id, name } : null;
  } catch {
    return null;
  }
}

/** 这版草稿保存成的歌单（这台浏览器上记的）；存储不可用时只在这次页面里记住。 */
function useSavedPlaylist(key: string): [SavedPlaylist | null, (value: SavedPlaylist) => void] {
  const [local, setLocal] = useState<SavedPlaylist | null>(null);
  const raw = useSyncExternalStore(
    (listener) => {
      savedListeners.add(listener);
      return () => savedListeners.delete(listener);
    },
    () => readSaved(key),
  );
  function save(value: SavedPlaylist) {
    setLocal(value);
    try {
      storage()?.setItem(savedPrefix + key, JSON.stringify(value));
    } catch {
      // 存不下时这次页面里照样显示“已保存”。
    }
    for (const listener of savedListeners) listener();
  }
  return [local ?? parseSaved(raw), save];
}
