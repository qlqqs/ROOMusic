import { readFileSync } from "node:fs";
import type { Page } from "@playwright/test";
import type { TrackSummaryDTO } from "../../src/features/catalog/api/track-summary";
import type { Zone } from "../../src/features/player/zones/model";
import * as d from "../../src/shared/api/decode";
import type { ApiMockRoute } from "./api-mock";

const BASE = "/api/v1/me/playback";
const DEVICE = "00000000-0000-4000-8000-00000000d001";
export const MOCK_ZONE = "00000000-0000-4000-8000-00000000e001";
const SESSION = "00000000-0000-4000-8000-00000000f001";
type Entry = { entry_id: string; track: TrackSummaryDTO };
type Stream = {
  seq: number; url: string; mime_type: string; quality: "lossless";
  format: { codec: string; sample_rate: number; bit_depth: number; channels: number };
  segments: { entry_id: string; track: TrackSummaryDTO; stream_start_seconds: number; track_start_seconds: number }[];
};
const now = () => new Date().toISOString();
type Upnp = { max_sample_rate: number; format_declared: boolean; occupied_by: { user_id: string; display_name: string } | null };
type GroupMemberState = NonNullable<Zone["group"]>["members"][number]["state"];
const groupProtocolsByPriority = ["sonos", "airplay", "slimproto"] as const;
type ZoneGroupDTO = { protocol: (typeof groupProtocolsByPriority)[number]; members: { device_id: string; state: GroupMemberState }[] };
type DeviceGroupDTO = { zone_id: string; role: "leader" | "member" };
/** 每组最多 8 台（含主设备），与服务端一致。 */
const MAX_GROUP_DEVICES = 8;

/** 只模拟现有界面用到的播放区合同（F3 可显式预置额外设备）；音频仍由原生 Audio 解码，不模拟浏览器媒体事件或计次。 */
export function zonesMock(trackOf: (id: string) => TrackSummaryDTO | undefined) {
  let registered = false;
  let counter = 0;
  let entries: Entry[] = [];
  const known = new Map<string, TrackSummaryDTO>();
  const device = {
    device_id: DEVICE, zone_id: MOCK_ZONE, name: "测试浏览器", kind: "browser", online: false, last_seen_at: now(),
    volume: 1, muted: false, output_session_id: null as string | null,
    capabilities: { stream_formats: [], max_channels: 2, dsd: "none", exclusive: false, volume: "number", group_protocols: [] as string[] },
  };
  const zone = {
    zone_id: MOCK_ZONE, device_id: DEVICE, revision: 1, queue_revision: 0, queue_length: 0,
    mode: "sequential" as Zone["mode"], intent: "pause" as Zone["intent"], status: "idle" as Zone["status"],
    settings: { leveling: "auto", gapless: true, crossfade: false, crossfade_seconds: 5, quality: "lossless", headroom: { enabled: false, db: -3, clip_indicator: false }, sample_rate: { strategy: "none", custom_rate: null as number | null, filter: "linear_precise" }, downmix: { enabled: true }, peq: { enabled: false, preamp_db: 0, bands: [] as unknown[] }, convolution: { enabled: false, ir_id: null as string | null, before_peq: false }, autoplay: true },
    current: null as Entry | null, has_next: false, fault: null, failures: [],
    position: { seconds: 0, at: now(), duration_seconds: null as number | null, seekable: false },
    stream: null as Stream | null, next_stream: null, paused_at: null as string | null, signal: null as unknown,
    event: null as { seq: number; kind: "track_started"; entry_id: string } | null,
    group: null as ZoneGroupDTO | null,
  };
  // 在组里时带 group，AirPlay 和 SlimProto 设备带同步微调。
  type MockDevice = typeof device & Partial<Upnp> & { group?: DeviceGroupDTO; sync_delay_ms?: number };
  const remotes = new Map<string, { device: MockDevice; zone: typeof zone; entries: Entry[] }>();
  const snapshot = () => ({ server_time: now(), protocol: 1,
    devices: [...(registered ? [device] : []), ...[...remotes.values()].map((row) => row.device)],
    zones: [...(registered ? [zone] : []), ...[...remotes.values()].map((row) => row.zone)],
  });
  const remoteByDevice = (deviceId: string) => [...remotes.values()].find((row) => row.device.device_id === deviceId);
  const deviceById = (deviceId: string): MockDevice | undefined =>
    registered && deviceId === DEVICE ? device : remoteByDevice(deviceId)?.device;
  const groupOf = (leader: MockDevice, members: ZoneGroupDTO["members"]): ZoneGroupDTO | null => {
    if (members.length === 0) return null;
    const protocol = groupProtocolsByPriority.find((candidate) => leader.capabilities.group_protocols.includes(candidate) &&
      members.every(({ device_id }) => deviceById(device_id)?.capabilities.group_protocols.includes(candidate) === true));
    return protocol === undefined ? null : { protocol, members };
  };
  /** 从当前成员和新设备算出加入后的编组（加入与预置共用）。 */
  const groupWithMember = (leader: { device: MockDevice; zone: typeof zone }, member: MockDevice, state: GroupMemberState) => {
    const members = leader.zone.group?.members.filter((item) => item.device_id !== member.device_id) ?? [];
    return groupOf(leader.device, [...members, { device_id: member.device_id, state }]);
  };
  const joinGroup = (leader: { device: MockDevice; zone: typeof zone }, member: MockDevice, group: ZoneGroupDTO) => {
    leader.zone.group = group;
    leader.zone.revision += 1;
    leader.device.group = { zone_id: leader.zone.zone_id, role: "leader" };
    member.group = { zone_id: leader.zone.zone_id, role: "member" };
  };
  const rowOf = (zoneId: string) => {
    if (zoneId === MOCK_ZONE) return { device: device as MockDevice, zone, entries };
    const row = remotes.get(zoneId);
    if (!row) throw new Error(`播放区夹具没有登记 ${zoneId}`);
    return row;
  };
  const replaceEntries = (row: ReturnType<typeof rowOf>, next: Entry[]) => {
    if (row.zone.zone_id === MOCK_ZONE) entries = next;
    else row.entries = next;
    row.zone.queue_length = next.length;
    row.zone.queue_revision += 1;
    row.zone.revision += 1;
  };
  const queue = () => ({ zone_id: MOCK_ZONE, queue_revision: zone.queue_revision, entries });
  const currentIndex = () => entries.findIndex((entry) => entry.entry_id === zone.current?.entry_id);
  const update = () => {
    zone.revision += 1;
    zone.queue_length = entries.length;
    zone.has_next = entries.length > 0 && (zone.mode === "repeat_all" || zone.mode === "shuffle" || currentIndex() < entries.length - 1);
  };
  const setCurrent = (entry: Entry | null, seconds = 0) => {
    zone.current = entry;
    zone.position = { seconds, at: now(), duration_seconds: entry?.track.duration_seconds ?? null, seekable: entry?.track.duration_seconds != null };
  };
  const open = (entry: Entry, seconds = 0) => {
    setCurrent(entry, seconds);
    const seq = ++counter;
    zone.stream = {
      seq, url: `${BASE}/zones/${MOCK_ZONE}/streams/${seq}`, mime_type: "audio/flac", quality: "lossless",
      format: { codec: "flac", sample_rate: 44100, bit_depth: 16, channels: 2 },
      segments: [{ entry_id: entry.entry_id, track: entry.track, stream_start_seconds: 0, track_start_seconds: seconds }],
    };
    zone.status = zone.intent === "play" ? "loading" : "paused";
  };
  const start = (entry: Entry) => {
    zone.intent = "play";
    zone.paused_at = null;
    open(entry);
    zone.event = { seq: zone.revision + 1, kind: "track_started", entry_id: entry.entry_id };
  };
  const newEntries = (ids: string[]) => ids.map((id): Entry => {
    const track = known.get(id) ?? trackOf(id);
    if (track === undefined) throw new Error(`播放区夹具没有登记曲目 ${id}`);
    return { entry_id: `00000000-0000-4000-8000-${String(++counter).padStart(12, "0")}`, track };
  });
  const command = (input: unknown) => {
    const { command: name } = d.object({ command: d.string() })(input, "$");
    let changed = false;
    switch (name) {
      case "play_tracks": {
        const body = d.object({ track_ids: d.array(d.uuid(), { max: 10_000 }), start_index: d.integer() })(input, "$");
        entries = newEntries(body.track_ids);
        const first = entries[body.start_index] ?? entries[0];
        if (first) start(first);
        changed = true;
        break;
      }
      case "play_next":
      case "enqueue": {
        const body = d.object({ track_ids: d.array(d.uuid(), { max: 10_000 }) })(input, "$");
        const added = newEntries(body.track_ids);
        entries.splice(name === "enqueue" ? entries.length : currentIndex() + 1, 0, ...added);
        if (zone.current === null) { setCurrent(entries[0] ?? null); zone.status = "paused"; }
        changed = true;
        break;
      }
      case "pause":
        zone.intent = "pause";
        zone.status = "paused";
        zone.paused_at = now();
        break;
      case "play":
        zone.intent = "play";
        if (zone.current && zone.stream === null) open(zone.current, zone.position.seconds);
        break;
      case "next":
      case "previous": {
        const entry = entries[currentIndex() + (name === "next" ? 1 : -1)];
        if (entry) start(entry);
        break;
      }
      case "seek": {
        const body = d.object({ position_seconds: d.number({ min: 0 }) })(input, "$");
        if (zone.current) open(zone.current, Math.min(body.position_seconds, zone.position.duration_seconds ?? Infinity));
        break;
      }
      case "play_entry": {
        const body = d.object({ entry_id: d.uuid() })(input, "$");
        const entry = entries.find((item) => item.entry_id === body.entry_id);
        if (entry) start(entry);
        break;
      }
      case "move_entry": {
        const body = d.object({ entry_id: d.uuid(), to_index: d.integer({ min: 0 }) })(input, "$");
        const from = entries.findIndex((item) => item.entry_id === body.entry_id);
        const entry = entries[from];
        if (entry && body.to_index < entries.length && body.to_index !== from) { entries.splice(from, 1); entries.splice(body.to_index, 0, entry); changed = true; }
        break;
      }
      case "remove_entry": {
        const body = d.object({ entry_id: d.uuid() })(input, "$");
        const from = entries.findIndex((item) => item.entry_id === body.entry_id);
        if (from < 0) break;
        entries.splice(from, 1);
        if (zone.current?.entry_id === body.entry_id) {
          const entry = entries[from] ?? null;
          setCurrent(entry);
          zone.stream = null;
          if (entry && zone.intent === "play") start(entry);
          else zone.status = entry ? "paused" : "idle";
        }
        changed = true;
        break;
      }
      case "set_mode": {
        // 播放模式是服务端的四选一（随机与循环互斥）；夹具只记下新模式，不模拟随机顺序。
        const body = d.object({ mode: d.oneOf(["sequential", "repeat_all", "repeat_one", "shuffle"] as const) })(input, "$");
        zone.mode = body.mode;
        break;
      }
      case "clear_queue":
        entries = [];
        setCurrent(null);
        zone.stream = null;
        zone.intent = "pause";
        zone.status = "idle";
        changed = true;
        break;
      default: throw new Error(`冒烟夹具尚未实现命令 ${name}`);
    }
    if (changed) zone.queue_revision += 1;
    update();
    return { server_time: now(), zone, queue_change: changed ? { kind: "replace", queue_revision: zone.queue_revision, entries } : null };
  };
  return {
    /** 预置暂停的本机队列；只测控制界面，不依赖媒体播放完成。 */
    seedLocal(track: TrackSummaryDTO) {
      known.set(track.track_id, track);
      entries = newEntries([track.track_id]);
      setCurrent(entries[0] ?? null);
      zone.status = "paused";
      zone.paused_at = now();
      zone.queue_revision += 1;
      update();
    },
    /** 预置信号路径的 wire 数据，经真实客户端解码后显示。 */
    seedSignal(signal: unknown) {
      zone.signal = structuredClone(signal);
      update();
    },
    /** 远端设备各自保有队列、设置和音量。未指定 kind 时，有局域网字段的设备为 UPnP，其余为浏览器。 */
    addDevice(options: { name: string; online: boolean; fixed?: boolean; track: TrackSummaryDTO; upnp?: Upnp; kind?: "upnp" | "slimproto" | "airplay" | "sonos"; groupProtocols?: string[]; volume?: number }) {
      const suffix = String(remotes.size + 2).padStart(3, "0");
      const deviceId = `00000000-0000-4000-8000-00000000d${suffix}`;
      const zoneId = `00000000-0000-4000-8000-00000000e${suffix}`;
      known.set(options.track.track_id, options.track);
      const remoteEntries = newEntries([options.track.track_id]);
      const remoteZone = { ...structuredClone(zone), zone_id: zoneId, device_id: deviceId,
        current: remoteEntries[0] ?? null, queue_length: remoteEntries.length,
        intent: "pause" as const, status: "paused" as const, paused_at: now(), stream: null };
      const kind = options.kind ?? (options.upnp === undefined ? "browser" : "upnp");
      const groupProtocols = options.groupProtocols ?? (kind === "slimproto" || kind === "airplay" || kind === "sonos" ? [kind] : []);
      remotes.set(zoneId, { device: { ...structuredClone(device), device_id: deviceId, zone_id: zoneId,
        name: options.name, online: options.online, kind,
        ...options.upnp,
        ...(kind === "slimproto" || kind === "airplay" ? { sync_delay_ms: 0 } : {}),
        ...(options.volume === undefined ? {} : { volume: options.volume }),
        capabilities: { ...device.capabilities, volume: options.fixed ? "fixed" : "number", group_protocols: groupProtocols } }, zone: remoteZone, entries: remoteEntries });
      return { deviceId, zoneId };
    },
    /** 预置编组：成员按给定状态挂到主设备的播放区上（模拟重启后恢复的组）。 */
    seedGroup(leaderZoneId: string, members: readonly { deviceId: string; state: GroupMemberState }[]) {
      const leader = rowOf(leaderZoneId);
      for (const { deviceId, state } of members) {
        const member = remoteByDevice(deviceId);
        if (member === undefined) throw new Error(`播放区夹具没有登记设备 ${deviceId}`);
        const group = groupWithMember(leader, member.device, state);
        if (group === null) throw new Error(`播放区夹具无法把设备 ${deviceId} 加入编组`);
        joinGroup(leader, member.device, group);
      }
    },
    /** 设备此刻的 DTO（断言写回用）。 */
    deviceOf: (deviceId: string) => structuredClone(remoteByDevice(deviceId)?.device),
    register(tracks: readonly TrackSummaryDTO[]) { for (const track of tracks) known.set(track.track_id, track); },
    queueSnapshot: () => structuredClone(queue()),
    currentTrack: () => zone.current?.track.track_id,
    streamUrl: () => zone.stream?.url,
    async handle(route: ApiMockRoute, path: string, method: string, input: unknown, viewer: { id: string; username: string }): Promise<void> {
      const json = (body: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
      const groupUnsupported = () => json({ error: { code: "group_unsupported", message: "此设备或输出不支持编组。" } }, 409);
      if (path === BASE) return json(snapshot());
      if (path === `${BASE}/events`) {
        // Playwright 的 fulfill 一次交付有限响应；每次重连仍给完整快照，后续变化由命令/回报响应传回。
        return route.fulfill({ status: 200, contentType: "text/event-stream", body: `event: snapshot\ndata: ${JSON.stringify(snapshot())}\n\n` });
      }
      if (path === `${BASE}/devices` && method === "POST") {
        registered = true;
        return json({ server_time: now(), device, zone }, 201);
      }
      if (path.endsWith("/output") && method === "POST") {
        device.online = true;
        device.output_session_id = SESSION;
        return json({ server_time: now(), protocol: 1, session_id: SESSION, device, zone });
      }
      if (path.endsWith("/release")) return route.fulfill({ status: 204 });
      const lanMatch = new RegExp(`^${BASE}/devices/([^/]+)/(activate|sample-rate|sync-delay)$`).exec(path);
      if (lanMatch !== null) {
        const renderer = deviceById(lanMatch[1] ?? "");
        if (renderer === undefined) throw new Error("设备夹具不存在");
        if (lanMatch[2] === "sync-delay" && method === "PUT") {
          const { sync_delay_ms } = d.object({ sync_delay_ms: d.integer() })(input, "$");
          if (Math.abs(sync_delay_ms) > 500) return json({ error: { code: "invalid_input", message: "同步微调超出范围" } }, 400);
          if (renderer.capabilities.group_protocols.length === 0) return groupUnsupported();
          renderer.sync_delay_ms = sync_delay_ms;
          return json({ server_time: now(), device: renderer });
        }
        if (renderer.kind === "browser") throw new Error("局域网设备夹具不存在");
        if (lanMatch[2] === "activate" && method === "POST") {
          const { takeover } = d.object({ takeover: d.boolean() })(input, "$");
          const owner = renderer.occupied_by;
          if (owner != null && owner.user_id !== viewer.id && !takeover) {
            return json({ error: { code: "device_busy", message: `${owner.display_name} 正在使用此设备。` } }, 409);
          }
          renderer.occupied_by = { user_id: viewer.id, display_name: viewer.username };
          return json({ server_time: now(), device: renderer });
        }
        if (lanMatch[2] === "sample-rate" && method === "PUT") {
          renderer.max_sample_rate = d.object({ max_sample_rate: d.integer() })(input, "$").max_sample_rate;
          return json({ server_time: now(), device: renderer });
        }
      }
      const deviceMatch = new RegExp(`^${BASE}/devices/([^/]+)$`).exec(path);
      if (deviceMatch) {
        const row = [rowOf(MOCK_ZONE), ...remotes.values()].find((item) => item.device.device_id === deviceMatch[1]);
        if (!row) throw new Error("设备夹具不存在");
        if (method === "PATCH") {
          row.device.name = d.object({ name: d.string() })(input, "$" ).name;
          return json({ server_time: now(), device: row.device });
        }
        if (method === "DELETE") {
          if (row.device.online) return json({ error: { code: "device_online", message: "设备在线" } }, 409);
          remotes.delete(row.zone.zone_id);
          return route.fulfill({ status: 204 });
        }
      }
      const groupMatch = new RegExp(`^${BASE}/zones/([^/]+)/group/(members|volume)(?:/([^/]+))?$`).exec(path);
      if (groupMatch !== null) {
        const leader = rowOf(groupMatch[1] ?? "");
        if (leader.device.capabilities.group_protocols.length === 0) return groupUnsupported();
        const members = leader.zone.group?.members ?? [];
        if (groupMatch[2] === "members" && method === "POST") {
          const { device_id, takeover } = d.object({ device_id: d.uuid(), takeover: d.boolean() })(input, "$");
          const member = deviceById(device_id);
          if (member === undefined) return json({ error: { code: "not_found", message: "设备不存在" } }, 404);
          const group = groupWithMember(leader, member, "waiting");
          if (member === leader.device || group === null) return groupUnsupported();
          if (member.group !== undefined) return json({ error: { code: "device_grouped", message: "这台设备已在组里" } }, 409);
          if (members.length + 1 >= MAX_GROUP_DEVICES) return json({ error: { code: "group_full", message: "组已满" } }, 409);
          const owner = member.occupied_by;
          if (owner != null && owner.user_id !== viewer.id && !takeover) return json({ error: { code: "device_busy", message: `${owner.display_name} 正在使用此设备。` } }, 409);
          member.occupied_by = { user_id: viewer.id, display_name: viewer.username };
          joinGroup(leader, member, group);
          return json({ server_time: now(), zone: leader.zone, device: member });
        }
        if (groupMatch[2] === "members" && method === "DELETE" && groupMatch[3] !== undefined) {
          const member = deviceById(groupMatch[3]);
          if (member === undefined) return json({ error: { code: "not_found", message: "设备不存在" } }, 404);
          if (member === leader.device || !member.capabilities.group_protocols.some((protocol) => leader.device.capabilities.group_protocols.includes(protocol))) return groupUnsupported();
          if (!members.some((item) => item.device_id === member.device_id)) return json({ error: { code: "not_found", message: "不在组里" } }, 404);
          const rest = members.filter((item) => item.device_id !== member.device_id);
          leader.zone.group = groupOf(leader.device, rest);
          leader.zone.revision += 1;
          if (rest.length === 0) delete leader.device.group;
          delete member.group;
          return json({ server_time: now(), zone: leader.zone, device: member });
        }
        if (groupMatch[2] === "volume" && method === "PUT") {
          // 组音量：可调的设备里最响的一台到 volume，其余按原比例缩放；原来都是 0 时全部设为 volume。
          const { volume } = d.object({ volume: d.number({ min: 0, max: 1 }) })(input, "$");
          const devices = [leader.device, ...members.flatMap((item) => remoteByDevice(item.device_id)?.device ?? [])];
          const adjustable = devices.filter((item) => item.capabilities.volume !== "fixed");
          const top = Math.max(0, ...adjustable.map((item) => item.volume));
          for (const item of adjustable) item.volume = top === 0 ? volume : item.volume * volume / top;
          return json({ server_time: now(), devices });
        }
      }
      const zoneMatch = new RegExp(`^${BASE}/zones/([^/]+)/(queue|commands)$`).exec(path);
      if (zoneMatch) {
        const source = rowOf(zoneMatch[1] ?? "");
        if (zoneMatch[2] === "queue") return json({ zone_id: source.zone.zone_id, queue_revision: source.zone.queue_revision, entries: source.entries });
        const name = d.object({ command: d.string() })(input, "$" ).command;
        if (name === "transfer") {
          const target = rowOf(d.object({ target_zone_id: d.uuid() })(input, "$" ).target_zone_id);
          if (!target.device.online) return json({ error: { code: "zone_offline", message: "设备离线" } }, 409);
          // 模拟控制事务已完成、渲染器尚未交付流；不伪造浏览器音频事件。
          Object.assign(target.zone, { current: source.zone.current, position: { ...source.zone.position, at: now() },
            mode: source.zone.mode, intent: "play", status: "loading", paused_at: null, stream: null });
          replaceEntries(target, source.entries);
          replaceEntries(source, []);
          Object.assign(source.zone, { current: null, stream: null, intent: "pause", status: "idle", paused_at: now() });
          return json({ server_time: now(), zone: source.zone, target_zone: target.zone,
            queue_change: { kind: "replace", queue_revision: source.zone.queue_revision, entries: [] } });
        }
        if (name === "set_settings") {
          const { settings } = d.object({ settings: d.object({
            leveling: d.optional(d.oneOf(["off", "auto", "track", "album"] as const)),
            gapless: d.optional(d.boolean()), crossfade: d.optional(d.boolean()),
            crossfade_seconds: d.optional(d.number()), quality: d.optional(d.oneOf(["lossless", "lossy"] as const)),
            headroom: d.optional(d.object({ enabled: d.boolean(), db: d.number(), clip_indicator: d.boolean() })),
            sample_rate: d.optional(d.object({ strategy: d.oneOf(["none", "max_sample_rate", "power_of_2", "custom"] as const), custom_rate: d.nullable(d.integer()), filter: d.oneOf(["linear_precise", "minimum_precise", "linear_smooth", "minimum_smooth"] as const) })),
            downmix: d.optional(d.object({ enabled: d.boolean() })),
            peq: d.optional(d.object({ enabled: d.boolean(), preamp_db: d.number(), bands: d.array((value) => value, { max: 32 }) })),
            convolution: d.optional(d.object({ enabled: d.boolean(), ir_id: d.nullable(d.uuid()), before_peq: d.boolean() })),
            autoplay: d.optional(d.boolean()),
          }) })(input, "$" );
          for (const [key, value] of Object.entries(settings)) if (value !== undefined) Object.assign(source.zone.settings, { [key]: value });
          source.zone.revision += 1;
          return json({ server_time: now(), zone: source.zone, queue_change: null });
        }
        if (source.zone.zone_id === MOCK_ZONE) return json(command(input));
      }
      if (path.endsWith("/reports")) {
        const body = d.object({ stream_seq: d.nullable(d.integer()), stream_seconds: d.number(), status: d.oneOf(["loading", "playing", "paused", "buffering"] as const) })(input, "$");
        if (body.stream_seq === zone.stream?.seq) {
          zone.status = body.status;
          zone.position.seconds = (zone.stream?.segments[0]?.track_start_seconds ?? 0) + body.stream_seconds;
          zone.position.at = now();
          update();
        }
        return json({ server_time: now(), device, zone });
      }
      throw new Error(`冒烟夹具尚未实现 ${method} ${path}`);
    },
  };
}

/** 渲染流用仓库中的合成 FLAC；不再请求曲目预检或原文件直出地址。 */
export async function installZoneAudio(page: Page, audio = readFileSync(new URL("./audio/keyboard-60s.flac", import.meta.url))) {
  await page.route("**/api/v1/me/playback/zones/*/streams/*", async (route) => {
    const range = /^bytes=(\d+)-(\d*)$/.exec(route.request().headers()["range"] ?? "");
    const start = Number(range?.[1] ?? 0);
    const end = Math.min(Number(range?.[2] || audio.length - 1), audio.length - 1);
    if (start > end) return route.fulfill({ status: 416, headers: { "Content-Range": `bytes */${audio.length}` } });
    await route.fulfill({ status: range ? 206 : 200, contentType: "audio/flac", body: audio.subarray(start, end + 1), headers: {
      "Accept-Ranges": "bytes", "Content-Length": String(end - start + 1),
      ...(range ? { "Content-Range": `bytes ${start}-${end}/${audio.length}` } : {}),
    } });
  });
}
