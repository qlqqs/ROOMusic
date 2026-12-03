import { execFileSync } from "node:child_process";
import { utimes, writeFile } from "node:fs/promises";
import { expect, type APIRequestContext, type APIResponse, type Page } from "@playwright/test";
import { decode as d } from "../../src/shared/api";
import { decodeReleaseDetail, decodeReleaseGroupPage } from "../../src/features/catalog/api/decoders";

export const admin = { username: "playback-admin", password: "PlaybackFixturePassword42" };
export const origin = process.env["ROOMUSIC_PLAYBACK_BASE_URL"] ?? "";
export const fixtureRoot = process.env["ROOMUSIC_PLAYBACK_FIXTURE_ROOT"] ?? "";
export const decodeID = d.defineDecoder(d.object({ id: d.uuid() }));
const decodeScan = d.defineDecoder(d.object({ id: d.uuid(), status: d.string() }));
export const decodeRoot = d.defineDecoder(d.object({ id: d.uuid(), revision: d.integer({ min: 1 }), status: d.string() }));
export const decodeSetup = d.defineDecoder(d.object({ setup_required: d.boolean() }));
export const decodeError = d.defineDecoder(d.object({ error: d.object({ code: d.string() }) }));
export async function body(response: APIResponse): Promise<unknown> {
  expect(response.ok(), `接口返回 HTTP ${response.status()}`).toBe(true);
  const input: unknown = await response.json();
  return input;
}
export async function post(api: APIRequestContext, path: string, data: unknown) {
  return api.post(path, { data, headers: { Origin: origin, "Idempotency-Key": crypto.randomUUID() } });
}
export async function login(api: APIRequestContext, credentials = admin) {
  return decodeID(await body(await post(api, "/api/v1/auth/login", credentials)));
}
export async function scan(api: APIRequestContext) {
  let scanId = "";
  // 200 会返回已有扫描，可能是目录监听发起的局部扫描。等待能新建覆盖整库的手动扫描。
  await expect.poll(async () => {
    const response = await post(api, "/api/v1/scans", {});
    if (response.status() === 200) return false;
    expect(response.status(), "启动手动扫描").toBe(202);
    scanId = decodeScan(await body(response)).id;
    return true;
  }).toBe(true);
  await expect.poll(async () => decodeScan(await body(await api.get(`/api/v1/scans/${scanId}`))).status).toBe("succeeded");
}
export async function catalog(api: APIRequestContext) {
  const groups = decodeReleaseGroupPage(await body(await api.get("/api/v1/release-groups?page_size=100")));
  return Promise.all(groups.items.map(async (group) => ({
    groupId: group.id,
    release: decodeReleaseDetail(await body(await api.get(`/api/v1/releases/${group.representative.id}`))),
  })));
}
export type Albums = Awaited<ReturnType<typeof catalog>>;

// 播放历史（阶段 P）。解码器只取测试用到的字段：listening 的解码器会连带导入带样式的应用代码，Node 里的 Playwright 不能导入它。
export const playsPath = "/api/v1/me/plays";
const decodeRecent = d.defineDecoder(
  d.object({
    has_history: d.boolean(),
    items: d.array(d.object({ group_id: d.uuid(), release: d.object({ id: d.uuid(), title: d.string() }), last_track: d.object({ id: d.uuid() }) }), { max: 8 }),
  }),
);
const decodeCleared = d.defineDecoder(d.object({ deleted: d.integer({ min: 0 }) }));
/** 当前会话用户最近播放的发行（直接读接口，不经页面）。 */
export async function recentReleases(api: APIRequestContext) {
  return decodeRecent(await body(await api.get(`${playsPath}/recent-releases`)));
}
/** 清除当前会话用户的全部播放历史，返回删除的条数。 */
export async function clearPlayHistory(api: APIRequestContext) {
  return decodeCleared(await body(await api.delete(playsPath, { headers: { Origin: origin } }))).deleted;
}
export function findTrack(albums: Albums, source: string) {
  for (const album of albums) {
    const track = album.release.media.flatMap((medium) => medium.tracks).find((item) => item.source === source);
    if (track) return { ...album, track };
  }
  throw new Error(`缺少合成素材 ${source}`);
}

// 只记录原生媒体的引用与事件，仍调用原来的 play()，不伪造时间、网络、解码或 ended。
declare global {
  interface Window {
    playbackTestMedia: HTMLMediaElement[];
    playbackTestEvents: { type: string; src: string; time: number }[];
  }
}
export async function observeMedia(page: Page) {
  await page.addInitScript(() => {
    window.playbackTestMedia = [];
    window.playbackTestEvents = [];
    const nativePlay = HTMLMediaElement.prototype.play;
    HTMLMediaElement.prototype.play = function () {
      if (!window.playbackTestMedia.includes(this)) {
        window.playbackTestMedia.push(this);
        for (const type of ["playing", "ended", "seeked", "error"]) {
          this.addEventListener(type, () => window.playbackTestEvents.push({ type, src: this.currentSrc, time: this.currentTime }));
        }
      }
      return nativePlay.call(this);
    };
  });
}
export async function mediaState(page: Page) {
  return page.evaluate(() => {
    const audio = window.playbackTestMedia.at(-1);
    return audio ? { src: audio.currentSrc, time: audio.currentTime, duration: audio.duration, paused: audio.paused, ended: audio.ended } : null;
  });
}
export async function playTrack(page: Page, item: ReturnType<typeof findTrack>) {
  await page.goto(`/albums/${item.groupId}`);
  const row = page.locator("ol > li").filter({ has: page.getByText(item.track.title, { exact: true }) });
  // 序号位的播放按钮在悬停或聚焦这一行时才显现，先悬停，不被序号层挡住。
  await row.hover();
  await row.getByRole("button", { name: "从此曲目开始播放", exact: true }).click();
  await expect.poll(async () => (await mediaState(page))?.paused).toBe(false);
}

/**
 * 初始化管理员（需要时）、登录，并登记合成素材的目录：目录已经登记时接口返回已有目录，所以多个用例文件各自调用都安全。
 * 返回目录（含当前版本号）。
 */
export async function prepareLibrary(request: APIRequestContext) {
  const setup = decodeSetup(await body(await request.get("/api/v1/setup/status")));
  if (setup.setup_required) await body(await post(request, "/api/v1/setup/admin", admin));
  await login(request);
  return decodeRoot(await body(await post(request, "/api/v1/library-roots", { path: fixtureRoot })));
}

/** 已写完的合成素材越过扫描的两分钟静止窗口，改写时仍保留新的修改时间。 */
export async function markFixtureStable(path: string) {
  const stableTime = new Date(Date.now() - 3 * 60_000);
  await utimes(path, stableTime, stableTime);
}

export async function writeStableFixture(path: string, data: Buffer) {
  await writeFile(path, data);
  await markFixtureStable(path);
}

/** 为核对与认领预置识别终态，让数据库按实际扫描事实生成待办。 */
export function settleFixtureRecognition(releaseIds: string[]) {
  const { ROOMUSIC_PLAYBACK_DB_CONTAINER, ROOMUSIC_TEST_PG_USER, ROOMUSIC_TEST_PG_DATABASE } = process.env;
  if (!ROOMUSIC_PLAYBACK_DB_CONTAINER || !ROOMUSIC_TEST_PG_USER || !ROOMUSIC_TEST_PG_DATABASE) {
    throw new Error("缺少隔离脚本创建的测试库");
  }
  execFileSync("docker", [
    "exec", "-i", ROOMUSIC_PLAYBACK_DB_CONTAINER, "psql", "-X", "-w",
    "-U", ROOMUSIC_TEST_PG_USER, "-d", ROOMUSIC_TEST_PG_DATABASE,
    "-v", "ON_ERROR_STOP=1", "-v", `release_ids=${releaseIds.join(",")}`,
  ], {
    input: `
      INSERT INTO curation_work_states (subject, target_id, rule_version, input_digest, status, needs_work)
      SELECT 'release', id, 1, 'synthetic', 'unmatched', false
      FROM unnest(string_to_array(:'release_ids', ',')::uuid[]) AS ids(id)
      ON CONFLICT (subject, target_id) DO UPDATE SET status = EXCLUDED.status, needs_work = EXCLUDED.needs_work;
    `,
  });
}

function riffChunk(id: string, payload: Buffer): Buffer {
  const header = Buffer.alloc(8);
  header.write(id, 0, "latin1");
  header.writeUInt32LE(payload.length, 4);
  return Buffer.concat([header, payload, payload.length % 2 === 1 ? Buffer.alloc(1) : Buffer.alloc(0)]);
}

/**
 * 合成的 WAV（立体声，默认 16 位、44.1 kHz、0.2 秒），带 INFO 标签：曲名（INAM）、专辑（IPRD）、艺人（IART）。
 * fill 是音频数据每个字节的值：不同专辑用不同的值，内容指纹才互不相同；同一个路径改标签时保持 fill，
 * 扫描认为是同一首曲目只是标签变了。format 可以改位深与采样率（例如 24 位、96 kHz），版本对比据此区分音频格式。
 */
export function syntheticWav(tags: { title: string; album: string; artist: string; albumArtist?: string; trackNumber?: number; discNumber?: number }, fill: number, seconds = 0.2, format: { sampleRate?: number; bitDepth?: number } = {}): Buffer {
  const { sampleRate = 44_100, bitDepth = 16 } = format;
  const blockAlign = 2 * (bitDepth / 8); // 立体声
  const fields: [string, string][] = [["INAM", tags.title], ["IPRD", tags.album], ["IART", tags.artist]];
  if (tags.albumArtist !== undefined) fields.push(["AART", tags.albumArtist]);
  if (tags.trackNumber !== undefined) fields.push(["ITRK", String(tags.trackNumber)]);
  if (tags.discNumber !== undefined) fields.push(["DISC", String(tags.discNumber)]);
  const info = fields.map(([id, text]) => riffChunk(id, Buffer.from(`${text}\0`, "utf8")));
  const fmt = Buffer.alloc(16);
  fmt.writeUInt16LE(1, 0); // PCM
  fmt.writeUInt16LE(2, 2); // 声道
  fmt.writeUInt32LE(sampleRate, 4);
  fmt.writeUInt32LE(sampleRate * blockAlign, 8);
  fmt.writeUInt16LE(blockAlign, 12);
  fmt.writeUInt16LE(bitDepth, 14);
  const audio = Buffer.alloc(Math.round(sampleRate * seconds) * blockAlign, fill);
  const chunks = Buffer.concat([riffChunk("fmt ", fmt), riffChunk("LIST", Buffer.concat([Buffer.from("INFO", "latin1"), ...info])), riffChunk("data", audio)]);
  const header = Buffer.alloc(12);
  header.write("RIFF", 0, "latin1");
  header.writeUInt32LE(4 + chunks.length, 4);
  header.write("WAVE", 8, "latin1");
  return Buffer.concat([header, chunks]);
}
