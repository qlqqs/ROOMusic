// 没有标签页锁（http 加局域网地址打开）时，两个标签页之间怎样让出与接回声音。两个控制器接在同一个服务端替身上。
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError } from "../../../shared/api";
import type { FakeAudio } from "../../../test/fake-audio";
import { deviceWire, fakeZoneServer, testPlayerController } from "../../../test/fake-zones";
import { playerTrack } from "../../../test/player-data";
import type { ClaimBody } from "./api";
import type { PlayerController, ZoneApi } from "./controller";
import type { Device } from "./model";

const controllers: PlayerController[] = [];

beforeEach(() => vi.useFakeTimers());
afterEach(() => {
  for (const controller of controllers.splice(0)) controller.endSession();
  vi.useRealTimers();
});

/** 让已经发出的请求与事件都送达，不推进时间。 */
async function settle(): Promise<void> {
  for (let round = 0; round < 5; round += 1) await vi.advanceTimersByTimeAsync(0);
}

/** 输出会话随认领更替：旧会话的回报得 409，当前会话释放后设备离线、播放命令得 409；每次变化推给所有标签页。 */
function sharedServer() {
  const server = fakeZoneServer();
  const claims: ClaimBody[] = [];
  /** 认领与命令到达的先后。 */
  const arrivals: string[] = [];
  const streams = new Set<(text: string) => void>();
  let session: string | null = null;
  const device = (): Device => ({ ...server.device(), online: session !== null, outputSessionId: session });
  const refused = (code: string) => new ApiError({ kind: "http", status: 409, code, message: code, requestId: "fake" });
  const setSession = (next: string | null) => {
    session = next;
    for (const push of streams) push(`event: device\ndata: ${JSON.stringify({ device: deviceWire(device()) })}\n\n`);
  };
  const api: ZoneApi = {
    ...server.api,
    fetchSnapshot: async () => ({ serverTime: Date.now(), devices: [device()], zones: [server.zone()] }),
    claimOutput: async (deviceId, body) => {
      const result = await server.api.claimOutput(deviceId, body);
      claims.push(body);
      arrivals.push("claim");
      const sessionId = `00000000-0000-4000-8000-00000000f${String(claims.length).padStart(3, "0")}`;
      setSession(sessionId);
      return { ...result, sessionId, device: device() };
    },
    postOutputReport: async (sessionId, body) => {
      if (sessionId !== session) throw refused("output_superseded");
      return { ...await server.api.postOutputReport(sessionId, body), device: device() };
    },
    releaseOutput: (sessionId, body) => {
      server.api.releaseOutput(sessionId, body);
      if (sessionId === session) setSession(null);
    },
    sendZoneCommand: async (zoneId, command) => {
      arrivals.push(command.command);
      if (session === null) throw refused("zone_offline");
      if (command.command === "transfer") return { serverTime: Date.now(), zone: server.zone(), queueChange: null, targetZone: server.zone() };
      return server.api.sendZoneCommand(zoneId, command);
    },
    openEventStream: async (_session, signal) => new Response(new ReadableStream<Uint8Array>({
      start(sink) {
        const push = (text: string) => sink.enqueue(new TextEncoder().encode(text));
        streams.add(push);
        signal.addEventListener("abort", () => streams.delete(push), { once: true });
      },
    })),
  };
  return { server, api, claims, arrivals };
}

function openTab({ server, api }: ReturnType<typeof sharedServer>) {
  const page = { hidden: false, listeners: new Set<() => void>() };
  const { controller, audios, playing } = testPlayerController(server, { audio: true, deps: {
    api,
    visibility: {
      hidden: () => page.hidden,
      subscribe: (listener) => {
        page.listeners.add(listener);
        return () => void page.listeners.delete(listener);
      },
    },
  } });
  controllers.push(controller);
  controller.attach();
  return {
    controller,
    audios,
    playing,
    setHidden: (hidden: boolean) => {
      page.hidden = hidden;
      for (const listener of [...page.listeners]) listener();
    },
  };
}

/** 第一页正在出声，随后打开第二页接走输出。 */
async function twoTabs() {
  const shared = sharedServer();
  const first = openTab(shared);
  await settle();
  first.controller.playTracks([playerTrack("一")]);
  await settle();
  const audio = first.playing();
  if (audio === undefined) throw new Error("第一页没有在放的元素");
  audio.beginPlaying();
  audio.tick(12);
  await settle();
  const second = openTab(shared);
  await settle();
  expect(shared.claims).toHaveLength(2);
  return { ...shared, first, second, audio };
}

const isSounding = (audio: FakeAudio | undefined) => audio !== undefined && !audio.paused;

it("第二页接走输出时，第一页立即停声，之后不去抢正在出声的那页", async () => {
  const { claims, first, second, audio } = await twoTabs();
  expect(audio.paused).toBe(true);
  expect(audio.src).toBe("");
  expect(isSounding(second.playing())).toBe(true);

  await vi.advanceTimersByTimeAsync(60_000);
  expect(claims).toHaveLength(2);
  expect(isSounding(second.playing())).toBe(true);
  expect(first.controller.getSnapshot().device?.online).toBe(true);
});

it("第二页关掉后，第一页等满 5 秒接回并接着放", async () => {
  const { claims, first, second } = await twoTabs();
  second.controller.endSession();
  await settle();
  await vi.advanceTimersByTimeAsync(4_999);
  expect(claims).toHaveLength(2);

  await vi.advanceTimersByTimeAsync(1);
  await settle();
  expect(claims).toHaveLength(3);
  expect(claims[2]).toMatchObject({ takeover: true, playing: null });
  expect(isSounding(first.playing())).toBe(true);

  await vi.advanceTimersByTimeAsync(60_000);
  expect(claims).toHaveLength(3);
});

it("页面在后台时不接回，重新可见后再等满 5 秒", async () => {
  const { claims, first, second } = await twoTabs();
  first.setHidden(true);
  second.controller.endSession();
  await settle();
  await vi.advanceTimersByTimeAsync(20_000);
  expect(claims).toHaveLength(2);

  first.setHidden(false);
  await vi.advanceTimersByTimeAsync(4_999);
  expect(claims).toHaveLength(2);
  await vi.advanceTimersByTimeAsync(1);
  expect(claims).toHaveLength(3);
});

it("等待接回时点播放：在这次点击里建好并解锁元素，先认领再发命令，不提示设备离线", async () => {
  const { claims, arrivals, first, second } = await twoTabs();
  second.controller.endSession();
  await settle();
  const before = first.audios.length;
  first.controller.playTracks([playerTrack("二")]);
  const created = first.audios.slice(before);
  expect(created).toHaveLength(2);
  expect(created.map((audio) => audio.playCalls)).toEqual([1, 1]);

  await settle();
  expect(arrivals.slice(-2)).toEqual(["claim", "play_tracks"]);
  // 要放什么由这条命令决定，不让服务端先把原来那首放起来。
  expect(claims[2]).toMatchObject({ takeover: false, playing: null });
  expect(first.controller.getSnapshot()).toMatchObject({ rejection: null, current: { track: { trackId: "track-二" } } });
  expect(isSounding(first.playing())).toBe(true);

  await vi.advanceTimersByTimeAsync(60_000);
  expect(claims).toHaveLength(3);
});

it("另一页正在出声时点播放只发命令，声音留在那一页", async () => {
  const { claims, arrivals, first, second } = await twoTabs();
  first.controller.play();
  await settle();
  expect(arrivals.at(-1)).toBe("play");
  expect(claims).toHaveLength(2);
  expect(isSounding(first.playing())).toBe(false);
  expect(second.controller.getSnapshot().rejection).toBeNull();
});

it("等待接回时把别的设备的播放转到本机：先认领再转移", async () => {
  const { arrivals, first, second } = await twoTabs();
  second.controller.endSession();
  await settle();
  const local = first.controller.getSnapshot().zone?.zoneId ?? "";
  await first.controller.transfer("00000000-0000-4000-8000-00000000e009", local);
  expect(arrivals.slice(-2)).toEqual(["claim", "transfer"]);
});

it.each(["detach", "endSession"] as const)("等待接回时 %s 会放弃等待", async (leave) => {
  const { claims, first, second } = await twoTabs();
  second.controller.endSession();
  await settle();
  first.controller[leave]();
  await vi.advanceTimersByTimeAsync(10_000);
  expect(claims).toHaveLength(2);
  expect(vi.getTimerCount()).toBe(0);
});
