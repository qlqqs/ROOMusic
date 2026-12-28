import { type Column, DataTable, QueryContent, SettingsGroup, Skeleton } from "../../../shared/ui";
import { formatUpcomingTime } from "../../../shared/lib/time";
import { messagesFor, useMessages } from "../../../shared/i18n";
import type { BackgroundQueueDTO, BackgroundQueueId } from "../api/decoders";
import { useBackgroundQueues } from "../hooks/use-background-queues";
import { backgroundMessages } from "../messages";
import styles from "./background-queues-section.module.css";

type Section = { title: () => string; ids: readonly BackgroundQueueId[] };

/** 三段：自动整理的程序队列、模型（本地归组、修正、判断、整理艺人、模型补全）、音频分析。 */
const sections: readonly Section[] = [
  { title: () => messagesFor(backgroundMessages).sectionCuration, ids: ["release", "artwork", "lyrics", "artist_media", "fingerprint", "plugin_release", "album_description"] },
  { title: () => messagesFor(backgroundMessages).sectionModel, ids: ["local", "correction", "judgement", "artist_web", "description_model"] },
  { title: () => messagesFor(backgroundMessages).sectionAudio, ids: ["sonic", "loudness"] },
];

const sectionOf = Object.fromEntries(sections.flatMap((section) => section.ids.map((id) => [id, section.title]))) as Record<BackgroundQueueId, () => string>;

const queueName: Record<BackgroundQueueId, () => string> = {
  release: () => messagesFor(backgroundMessages).queueRelease,
  artwork: () => messagesFor(backgroundMessages).queueArtwork,
  lyrics: () => messagesFor(backgroundMessages).queueLyrics,
  artist_media: () => messagesFor(backgroundMessages).queueArtistMedia,
  fingerprint: () => messagesFor(backgroundMessages).queueFingerprint,
  plugin_release: () => messagesFor(backgroundMessages).queuePluginRelease,
  album_description: () => messagesFor(backgroundMessages).queueAlbumDescription,
  local: () => messagesFor(backgroundMessages).queueLocal,
  correction: () => messagesFor(backgroundMessages).queueCorrection,
  judgement: () => messagesFor(backgroundMessages).queueJudgement,
  artist_web: () => messagesFor(backgroundMessages).queueArtistWeb,
  description_model: () => messagesFor(backgroundMessages).queueDescriptionModel,
  sonic: () => messagesFor(backgroundMessages).queueSonic,
  loudness: () => messagesFor(backgroundMessages).queueLoudness,
};

/** 剩余的单位：程序队列沿用曲库里的写法只写数，其余按对象写单位。 */
function remainingText(queue: BackgroundQueueDTO): string {
  const m = messagesFor(backgroundMessages);
  if (queue.remaining === 0) return "—";
  switch (queue.id) {
    case "local":
    case "judgement":
    case "description_model":
      return m.items(queue.remaining);
    case "correction":
      return m.folders(queue.remaining);
    case "artist_web":
      return m.artists(queue.remaining);
    case "sonic":
    case "loudness":
      return m.tracks(queue.remaining);
    default:
      return m.albums(queue.remaining);
  }
}

/** 状态：先按原因写具体说法，没有原因或原因不认识时写状态本身；知道何时恢复时接上恢复时刻。 */
export function queueStateText(queue: BackgroundQueueDTO): string {
  const m = messagesFor(backgroundMessages);
  const byReason: Record<Exclude<NonNullable<BackgroundQueueDTO["reason"]>, "other">, string> = {
    curation_off: m.curationOff,
    layer_off: m.layerOff,
    sonic_off: m.layerOff,
    loudness_playback: m.loudnessPlayback,
    loudness_off: m.layerOff,
    source_off: m.sourceOff,
    key_missing: m.keyMissing,
    enabler_unavailable: m.stateStopped,
    model_missing: m.modelMissing,
    curation_paused: m.curationPaused,
    layer_paused: m.statePaused,
    sonic_paused: m.statePaused,
    model_paused: m.modelPaused,
    daily_limit: m.dailyLimit,
    rate_limited: m.rateLimited(queue.source_name),
    source_unavailable: m.sourceUnavailable(queue.source_name),
    correction_rejections: m.stateAutoPaused,
    waiting_for_scan: m.waitingForScan,
    waiting_for_identification: m.waitingForIdentification,
    waiting_for_retry: m.waitingForRetry,
  };
  const byState: Record<BackgroundQueueDTO["state"], string> = {
    running: m.stateRunning,
    done: m.stateDone,
    idle: m.stateIdle,
    disabled: m.layerOff,
    stopped: m.stateStopped,
    unconfigured: m.modelMissing,
    paused: m.statePaused,
    auto_paused: m.stateAutoPaused,
    waiting: m.stateWaiting,
  };
  // 音频分析没有外部来源：source_off 表示这台服务器上的分析组件不可用。
  const audio = queue.id === "sonic" || queue.id === "loudness";
  const text = queue.reason === null || queue.reason === "other" ? byState[queue.state] : audio && queue.reason === "source_off" ? m.unavailable : byReason[queue.reason];
  return queue.retry_at === null ? text : text + m.resumeAt(formatUpcomingTime(queue.retry_at));
}

/** 预计时间：不足 1 分钟、按分钟（不足 1 小时）、按小时（不足 48 小时）、按天；没有时留空。 */
function etaText(seconds: number | null): string {
  const m = messagesFor(backgroundMessages);
  if (seconds === null) return "";
  if (seconds < 60) return m.underMinute;
  if (seconds < 3600) return m.aboutMinutes(Math.round(seconds / 60));
  if (seconds < 48 * 3600) return m.aboutHours(Math.round(seconds / 3600));
  return m.aboutDays(Math.round(seconds / 86400));
}

/** 不在运行、也没剩余要等的行用淡色：关着、未配置、已完成、未运行。 */
const quietStates = new Set<BackgroundQueueDTO["state"]>(["done", "idle", "disabled", "unconfigured", "stopped"]);

/**
 * 后台处理页最下面的“队列”：所有后台队列一张表，分自动整理、模型、音频分析三段（表内分段标题，各段共用表头、列对齐），列为队列、状态、剩余、预计。
 * 进度数字只在这里出现，上面各组只放开关与暂停。状态由后端判断，这里只按合同写成文字；修正的自动暂停用警示色。
 * 每 10 秒重读；卡片窄时每行堆叠成“标签：值”。
 */
export function BackgroundQueuesSection() {
  const m = useMessages(backgroundMessages);
  const queues = useBackgroundQueues();
  const columns: readonly Column<BackgroundQueueDTO>[] = [
    { id: "name", header: m.columnQueue, rowHeader: true, cell: (queue) => queueName[queue.id]() },
    {
      id: "state",
      header: m.columnState,
      cell: (queue) => (
        <span className={queue.state === "auto_paused" ? styles.warning : quietStates.has(queue.state) ? styles.quiet : undefined}>{queueStateText(queue)}</span>
      ),
    },
    { id: "remaining", header: m.columnRemaining, numeric: true, nowrap: true, cell: remainingText },
    { id: "eta", header: m.columnEta, numeric: true, nowrap: true, cell: (queue) => etaText(queue.eta_seconds) },
  ];
  return (
    <SettingsGroup title={m.queues}>
      <QueryContent query={queues} loading={<Skeleton label={m.loadingQueues} lines={6} />}>
        {(data) => {
          // 按三段的顺序排，段名是表里的分段标题；后端没给的行不出现。
          const rows = sections.flatMap((section) => section.ids.flatMap((id) => data.items.filter((queue) => queue.id === id)));
          return <DataTable caption={m.queuesCaption} columns={columns} rows={rows} rowKey={(queue) => queue.id} groupOf={(queue) => sectionOf[queue.id]()} />;
        }}
      </QueryContent>
    </SettingsGroup>
  );
}
