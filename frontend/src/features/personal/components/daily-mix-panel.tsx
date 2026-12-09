import { Link } from "@tanstack/react-router";
import { ChevronRight, Play, RefreshCw } from "lucide-react";
import { type ReactNode, useEffect } from "react";
import {
  Button,
  failureToast,
  Panel,
  PlayButton,
  useToast,
} from "../../../shared/ui";
import { Cover, trackArtistOf, trackTitleOf } from "../../catalog";
import { useDailyMix, useRefreshDailyMix } from "../hooks/use-daily-mix";
import { usePlaylistDetail } from "../hooks/use-playlists";
import { playlistDurationText } from "../playlist-text";
import { DailyMixStamp } from "./daily-mix-stamp";
import { FreshMark } from "./fresh-mark";
import { PlaylistCover } from "./playlist-cover";
import styles from "./daily-mix-panel.module.css";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

/** 播放由 app 组合（personal 不导入 player）：从头或从某一首开始播放整份推荐。 */
export type DailyMixPlayback = {
  start: (fromTrackId: string | null) => void;
  /** 播放能力还没查好时不能按。 */
  ready: boolean;
  /** 正在读取队列的那一项：整份是 "all"，某一首是它的 ID。 */
  pending: string | null;
};

/** 概览里列出的首数：两列各 4 首，与封面同高；窄时单列只留前 4 首。 */
const SHOWN = 8;

/**
 * 概览的“每日推荐”：左边是带日期签的封面（金色播放键放整份）与曲数、时长，右边两列各 4 首，
 * 悬停一首时缩略图上出现播放键，从这首开始播放整份；你还没怎么听过的歌标金色小圆点。
 * 标题行有“换一批”与去歌单页的“全部 N 首”。区块窄于 640px 时封面缩小、列表单列只留 4 首，“全部 N 首”移到列表下方；
 * 触屏上不显示缩略图的播放遮罩，点整行从这首开始播放。
 * 没开、声音分析不可用或当天的歌不够时整块不出现。
 */
export function DailyMixPanel({
  playback,
  status,
}: {
  playback: DailyMixPlayback;
  status?: ReactNode;
}) {
  const m = useMessages(personalMessages);
  const mix = useDailyMix();
  // 封面与歌单页同一份数据（前四张不同专辑的封面），换一批后随歌单查询一起刷新。
  const playlist = usePlaylistDetail(
    mix.data?.playlist_id ?? "",
    mix.data != null,
  );
  const refresh = useRefreshDailyMix();
  const toast = useToast();
  const refreshError = refresh.error;
  const exhausted = refresh.exhausted;
  const resetRefresh = refresh.reset;
  useEffect(() => {
    if (refreshError === null && !exhausted) return;
    toast.show(
      refreshError === null
        ? { key: "daily-mix-refresh", tone: "info", message: m.dailyMixExhausted }
        : failureToast(refreshError, {
            title: m.dailyMixRefreshFailed,
            key: "daily-mix-refresh",
          }),
    );
    resetRefresh();
  }, [refreshError, exhausted, resetRefresh, toast, m]);

  const data = mix.data;
  if (data === undefined || data === null) return null;
  const [, month, day] = data.date.split("-").map(Number);
  const updated = m.dailyMixUpdated(month ?? 0, day ?? 0);
  const fresh = new Set(data.fresh_track_ids);
  const meta = m.dailyMixMeta(
    m.trackCount(data.track_count),
    playlistDurationText({
      track_count: data.track_count,
      duration_seconds: data.duration_seconds,
      unknown_duration_count: 0,
    }),
  );
  const shown = data.preview.slice(0, SHOWN);
  const rest = data.track_count - shown.length;
  const allLink = (
    <Link
      to="/me/playlists/$playlistId"
      params={{ playlistId: data.playlist_id }}
      search={{}}
      className={styles.all}
    >
      {m.dailyMixAll(data.track_count)}
      <ChevronRight size={16} aria-hidden="true" />
    </Link>
  );
  const playAll = (tone: "accent" | "ink") => (
    <PlayButton
      size="card"
      tone={tone}
      label={m.playDailyMix}
      disabled={!playback.ready}
      busy={playback.pending === "all"}
      onClick={() => playback.start(null)}
    />
  );
  return (
    <div className={styles.scope}>
      <Panel
        title={m.dailyMix}
        count={updated}
        action={
          <span className={styles.actions}>
            <span
              className={styles.legend}
              data-header-wide=""
              aria-hidden="true"
            >
              <span className={styles.legendDot} />
              {m.dailyMixFresh}
            </span>
            <Button
              variant="icon"
              icon={
                <RefreshCw
                  size={18}
                  className={refresh.pending ? styles.spinning : undefined}
                />
              }
              label={m.dailyMixRefresh}
              disabled={refresh.pending}
              onClick={refresh.refresh}
            />
            <span className={styles.headerLink} data-header-wide="">
              {allLink}
            </span>
          </span>
        }
      >
        <div className={styles.container}>
          <div className={styles.mix}>
            <div className={styles.side}>
              <div className={styles.cover}>
                <PlaylistCover
                  playlist={{
                    name: m.dailyMix,
                    cover_groups: playlist.data?.cover_groups ?? [],
                  }}
                  overlay={
                    <>
                      <DailyMixStamp date={data.date} />
                      <span className={styles.coverPlay}>
                        {playAll("accent")}
                      </span>
                    </>
                  }
                />
              </div>
              <span className={styles.meta}>{meta}</span>
              <div className={styles.narrowInfo}>
                <span className={styles.meta}>{meta}</span>
                {playAll("ink")}
              </div>
            </div>
            <div className={styles.listArea}>
              <ul
                className={styles.list}
                aria-busy={refresh.pending || undefined}
                data-dim={refresh.pending ? "" : undefined}
              >
                {shown.map((track) => {
                  const title = trackTitleOf(track);
                  return (
                    <li key={track.track_id} className={styles.row}>
                      <span className={styles.mark}>
                        {fresh.has(track.track_id) ? <FreshMark /> : null}
                      </span>
                      <span className={styles.thumb}>
                        <Cover
                          artwork={track.release.artwork}
                          title={track.release.album_title}
                          variant="thumb"
                          size={36}
                        />
                        <button
                          type="button"
                          className={styles.thumbPlay}
                          aria-label={m.playDailyMixFrom(title)}
                          disabled={!playback.ready}
                          aria-busy={
                            playback.pending === track.track_id || undefined
                          }
                          onClick={() => playback.start(track.track_id)}
                        >
                          <Play
                            size={14}
                            fill="currentColor"
                            aria-hidden="true"
                          />
                        </button>
                      </span>
                      <span className={styles.text}>
                        <span className={styles.title} title={title}>
                          {title}
                        </span>
                        <span className={styles.artist}>
                          {trackArtistOf(track)}
                        </span>
                      </span>
                    </li>
                  );
                })}
              </ul>
              <div className={styles.more}>
                <span className={styles.wideOnly}>
                  {rest > 0 ? m.dailyMixRest(rest) : null}
                </span>
                <span className={styles.narrowOnly}>{allLink}</span>
              </div>
            </div>
          </div>
          {status}
        </div>
      </Panel>
    </div>
  );
}
