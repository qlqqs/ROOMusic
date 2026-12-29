import { decode as d } from "../../../../shared/api";
import { boundedPaginationDecoder } from "../decoders";
import { trackSummaryDecoder } from "../track-summary";

// 歌曲列表（GET /api/v1/tracks）与它的播放全部 / 随机播放候选（GET /api/v1/tracks/queue）。
// 全库能播放的曲目，覆盖专辑的所有发行；文件缺失的曲目不在其中。计数对不上的响应整体拒绝。

/** 播放全部、随机播放一次最多的曲目（与队列上限一致）。 */
export const SONG_QUEUE_LIMIT = 10_000;

function checked<T>(decoder: d.Decoder<T>, check: (value: T) => string | null): d.Decoder<T> {
  return (input, path) => {
    const value = decoder(input, path);
    const problem = check(value);
    if (problem !== null) throw new d.DecodeError(path, problem);
    return value;
  };
}

const songPageDecoder = checked(
  d.object({
    items: d.array(trackSummaryDecoder, { max: 100 }),
    pagination: boundedPaginationDecoder,
  }),
  (page) => {
    if (page.items.length > page.pagination.page_size) return "items 多于 page_size";
    if (page.items.length > page.pagination.total) return "items 多于 total";
    if (page.items.some((item) => !item.present)) return "列表里有文件缺失的曲目";
    return null;
  },
);

// order=list 按列表当前的筛选与排序取前 10,000 首；order=random 按 seed 在全部候选里打乱后取前 10,000 首。
const songQueueDecoder = checked(
  d.object({
    order: d.oneOf(["list", "random"]),
    seed: d.nullable(d.uuid()),
    items: d.array(trackSummaryDecoder, { max: SONG_QUEUE_LIMIT }),
    total: d.integer({ min: 0 }),
    returned: d.integer({ min: 0 }),
    limit: d.literal(SONG_QUEUE_LIMIT),
    truncated: d.boolean(),
  }),
  (queue) => {
    if (queue.returned !== queue.items.length) return "returned 与 items 的数量不一致";
    if (queue.returned !== Math.min(queue.total, SONG_QUEUE_LIMIT)) return "returned 应为 min(total, 10000)";
    if (queue.truncated !== queue.total > SONG_QUEUE_LIMIT) return "truncated 与计数不一致";
    if ((queue.order === "random") !== (queue.seed !== null)) return "seed 与 order 不一致";
    if (queue.items.some((item) => !item.present)) return "候选里有文件缺失的曲目";
    return null;
  },
);

export const decodeSongPage = d.defineDecoder(songPageDecoder);
export const decodeSongQueue = d.defineDecoder(songQueueDecoder);
export type SongPageDTO = d.Infer<typeof songPageDecoder>;
export type SongQueueDTO = d.Infer<typeof songQueueDecoder>;

/** 播放全部（list，按列表当前的筛选与排序）或随机播放（random，带一个随机的 seed）。 */
export type SongQueueOrder = { kind: "list" } | { kind: "random"; seed: string };
