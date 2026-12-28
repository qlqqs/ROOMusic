import { decode as d } from "../../../shared/api";

// 后台处理页的队列表（GET /api/v1/admin/background/queues，design §2.5）。纯类型与解码器，接口样本测试可以直接导入。
// 固定 14 行、固定顺序；状态与原因只能是合同表里的组合，由后端判断，前端只负责显示。
export const BACKGROUND_QUEUE_IDS = ["release", "artwork", "lyrics", "artist_media", "fingerprint", "plugin_release", "album_description", "local", "correction", "judgement", "artist_web", "description_model", "sonic", "loudness"] as const;
export type BackgroundQueueId = (typeof BACKGROUND_QUEUE_IDS)[number];

export const BACKGROUND_QUEUE_STATES = ["running", "done", "idle", "disabled", "stopped", "unconfigured", "paused", "auto_paused", "waiting"] as const;
export const BACKGROUND_QUEUE_REASONS = [
  "curation_off",
  "layer_off",
  "sonic_off",
  "loudness_playback",
  "loudness_off",
  "source_off",
  "key_missing",
  "enabler_unavailable",
  "model_missing",
  "curation_paused",
  "layer_paused",
  "sonic_paused",
  "model_paused",
  "daily_limit",
  "rate_limited",
  "source_unavailable",
  "correction_rejections",
  "waiting_for_scan",
  "waiting_for_identification",
  "waiting_for_retry",
] as const;

const count = () => d.integer({ min: 0 });

const queueDecoder = d.object({
  id: d.oneOf(BACKGROUND_QUEUE_IDS),
  state: d.oneOf(BACKGROUND_QUEUE_STATES),
  reason: d.nullable(d.oneOfOrOther(BACKGROUND_QUEUE_REASONS)),
  // 原因是限流或连不上时，出问题的来源名。
  source_name: d.nullable(d.string({ min: 1, max: 200 })),
  remaining: count(),
  eta_seconds: d.nullable(count()),
  retry_at: d.nullable(d.timestamp()),
});

const queuesDecoder = d.object({ items: d.array(queueDecoder, { max: BACKGROUND_QUEUE_IDS.length }) });

export const decodeBackgroundQueues = d.defineDecoder(queuesDecoder);
export type BackgroundQueuesDTO = d.Infer<typeof queuesDecoder>;
export type BackgroundQueueDTO = BackgroundQueuesDTO["items"][number];
