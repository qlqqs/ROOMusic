import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useSyncExternalStore } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fakeZoneServer, testPlayerController, type FakeZoneServer } from "../../../test/fake-zones";
import { installIntersectionObserver } from "../../../test/intersection-observer";
import { playerTrack } from "../../../test/player-data";
import type { PlayerController, PlayerSnapshot, ZoneApi } from "../zones/controller";
import type { QueueChange } from "../zones/model";
import { PlayerQueue } from "./player-queue";

/** 每个条目的行渲染了几次。行组件每次渲染恰好调用一次 useSortable，经 dnd-kit 上下文触发的重绘也数得到。 */
const renders = vi.hoisted(() => new Map<string, number>());

vi.mock("@dnd-kit/sortable", async (importOriginal) => {
  const original = await importOriginal<typeof import("@dnd-kit/sortable")>();
  return {
    ...original,
    useSortable: function useCountedSortable(args: Parameters<typeof original.useSortable>[0]) {
      renders.set(String(args.id), (renders.get(String(args.id)) ?? 0) + 1);
      return original.useSortable(args);
    },
  };
});
vi.mock("../player-provider", () => ({
  usePlayerEngine: function useTestPlayerEngine() { return engine; },
  usePlayerSelector: function useTestPlayerSelector<T>(select: (snapshot: PlayerSnapshot) => T) { return useSyncExternalStore(engine.subscribe, () => select(engine.getSnapshot())); },
}));

let engine: PlayerController;
let server: FakeZoneServer;

/**
 * 与真实服务端一样，加入队列与移动只回增量，响应里的对象都是新解码的：条目引用是否不变完全由 ZoneStore 决定。
 * （替身本身总是回整队，且沿用同一批对象。）
 */
function incrementalApi(fake: FakeZoneServer): ZoneApi {
  return {
    ...fake.api,
    fetchZoneQueue: async (zoneId) => structuredClone(await fake.api.fetchZoneQueue(zoneId)),
    sendZoneCommand: async (zoneId, command) => {
      const before = fake.queueIds().length;
      const result = structuredClone(await fake.api.sendZoneCommand(zoneId, command));
      const change = result.queueChange;
      if (change === null || change.kind !== "replace") return result;
      const { queueRevision } = change;
      let queueChange: QueueChange = change;
      if (command.command === "enqueue") queueChange = { queueRevision, kind: "insert", index: before, entries: change.entries.slice(before) };
      if (command.command === "move_entry") queueChange = { queueRevision, kind: "move", entryId: command.entry_id, toIndex: command.to_index };
      return { ...result, queueChange };
    },
  };
}

const queue = () => engine.getSnapshot().queue.entries;
const queueIds = () => queue().map((entry) => entry.entryId);
function idAt(index: number): string {
  const id = queueIds()[index];
  if (id === undefined) throw new Error(`队列没有下标 ${index}`);
  return id;
}
const shownIds = () => Array.from(document.querySelectorAll<HTMLElement>("li[data-entry-id]"), (row) => row.dataset.entryId ?? "");
function rowOf(entryId: string): HTMLElement {
  const row = document.querySelector<HTMLElement>(`li[data-entry-id="${entryId}"]`);
  if (row === null) throw new Error(`没有渲染条目 ${entryId}`);
  return row;
}
/** 这一段里重绘过的行；新出现的行也算。 */
function rerendered(before: ReadonlyMap<string, number>): string[] {
  return [...renders].filter(([id, count]) => count !== (before.get(id) ?? 0)).map(([id]) => id);
}

async function enqueue(names: readonly string[]) {
  const length = queue().length + names.length;
  act(() => { engine.enqueue(names.map((name) => playerTrack(name))); });
  await waitFor(() => expect(queue()).toHaveLength(length));
}
async function playAt(index: number) {
  const entryId = idAt(index);
  server.afterNext({ status: "playing" });
  act(() => { engine.playEntry(entryId); });
  await waitFor(() => expect(engine.getSnapshot()).toMatchObject({ status: "playing", current: { entryId } }));
}
/** 在下标 0 插入一首（另一个标签页先加到队尾再移到队首）。 */
async function insertAtHead(name: string) {
  await enqueue([name]);
  const entryId = idAt(queue().length - 1);
  await act(async () => { await engine.moveEntry(entryId, 0); });
  expect(idAt(0)).toBe(entryId);
}
/** 打开抽屉，等首次测量带来的渲染结束。 */
async function openQueue() {
  render(<PlayerQueue headingId="queue-heading" onClose={() => undefined} />);
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
}
function openMenu(entryId: string) {
  fireEvent.click(within(rowOf(entryId)).getByRole("button", { name: /的更多操作$/ }));
}

beforeEach(async () => {
  installIntersectionObserver();
  server = fakeZoneServer();
  engine = testPlayerController(server, { deps: { api: incrementalApi(server) } }).controller;
  engine.attach();
  await waitFor(() => expect(engine.getSnapshot().restoring).toBe(false));
});
afterEach(() => {
  engine.endSession();
  vi.unstubAllGlobals();
  renders.clear();
});

describe("长队列里各行的重绘", () => {
  const TOTAL = 300;
  const CURRENT = 150;
  /** 300 首、正在播放第 151 首：渲染当前行和“接下来”的前 100 行。返回当前条目、已渲染的行与此刻的计数。 */
  async function openLongQueue() {
    await enqueue(Array.from({ length: TOTAL }, (_, index) => String(index + 1)));
    await playAt(CURRENT);
    await openQueue();
    const shown = shownIds();
    expect(shown).toEqual(queueIds().slice(CURRENT, CURRENT + 101));
    expect(shown.every((id) => (renders.get(id) ?? 0) > 0)).toBe(true);
    return { current: idAt(CURRENT), shown, before: new Map(renders) };
  }

  it("播放与暂停只重绘当前行", async () => {
    const { current, before } = await openLongQueue();
    act(() => { engine.pause(); });
    await waitFor(() => expect(engine.getSnapshot().status).toBe("paused"));
    expect(rerendered(before)).toEqual([current]);
    const paused = new Map(renders);
    server.afterNext({ status: "playing" });
    act(() => { engine.play(); });
    await waitFor(() => expect(engine.getSnapshot().status).toBe("playing"));
    expect(rerendered(paused)).toEqual([current]);
  });

  it("某一条播放失败只重绘这一行", async () => {
    const { before } = await openLongQueue();
    const failed = idAt(CURRENT + 5);
    server.afterNext({ failures: { [failed]: "decode_failed" } });
    act(() => { engine.setMode("repeat_all"); });
    await waitFor(() => expect(within(rowOf(failed)).getByText("此曲目解码失败")).toBeTruthy());
    expect(rerendered(before)).toEqual([failed]);
  });

  it("往队尾追加不重绘已渲染的行，头部统计更新", async () => {
    const { shown, before } = await openLongQueue();
    expect(screen.getByText(/^300 首 · /)).toBeTruthy();
    await enqueue(["301", "302", "303"]);
    expect(screen.getByText(/^303 首 · /)).toBeTruthy();
    expect(shownIds()).toEqual(shown);
    expect(rerendered(before)).toEqual([]);
  });

  it("在收起的“已播放”里插入不重绘“接下来”的行", async () => {
    const { shown, before } = await openLongQueue();
    await insertAtHead("新");
    expect(screen.getByRole("button", { name: `已播放 ${CURRENT + 1} 首` })).toBeTruthy();
    expect(shownIds()).toEqual(shown);
    expect(rerendered(before)).toEqual([]);
  });

  it("抽屉不订阅的变化（音量、静音）不重绘任何行", async () => {
    const { before } = await openLongQueue();
    act(() => { engine.setVolume(0.3); });
    act(() => { engine.setMuted(true); });
    expect(engine.getSnapshot()).toMatchObject({ volume: 0.3, muted: true });
    expect(rerendered(before)).toEqual([]);
  });

  it.each([
    { label: "下移", delta: 1 },
    { label: "上移", delta: -1 },
  ])("队首插入之后，没有重绘的行“$label”按插入后的顺序计算目标", async ({ label, delta }) => {
    const { before } = await openLongQueue();
    const oldIndex = CURRENT + 10;
    const entryId = idAt(oldIndex);
    await insertAtHead("新");
    expect(rerendered(before)).toEqual([]);
    const moveEntry = vi.spyOn(engine, "moveEntry");
    openMenu(entryId);
    fireEvent.click(screen.getByRole("menuitem", { name: label }));
    const target = oldIndex + 1 + delta;
    expect(moveEntry.mock.calls).toEqual([[entryId, target]]);
    // 服务端结果到达前先按本地顺序显示，到达后一致。
    expect(shownIds().indexOf(entryId)).toBe(10 + delta);
    await act(async () => { await moveEntry.mock.results[0]?.value; });
    expect(idAt(target)).toBe(entryId);
    expect(shownIds().indexOf(entryId)).toBe(10 + delta);
  });
});

it("短队列往队尾追加后，原来的最后一行可以下移，队首行仍不能上移", async () => {
  await enqueue(["1", "2", "3"]);
  await openQueue();
  const [first, last] = [idAt(0), idAt(2)];
  const disabled = (entryId: string, label: string) => {
    openMenu(entryId);
    const value = screen.getByRole("menuitem", { name: label }).hasAttribute("disabled");
    fireEvent.keyDown(screen.getByRole("menuitem", { name: label }), { key: "Escape" });
    expect(screen.queryByRole("menuitem")).toBeNull();
    return value;
  };
  expect(disabled(last, "下移")).toBe(true);
  expect(disabled(first, "上移")).toBe(true);
  await enqueue(["4"]);
  expect(disabled(idAt(3), "下移")).toBe(true);
  expect(disabled(first, "上移")).toBe(true);
  expect(disabled(last, "下移")).toBe(false);
  openMenu(last);
  fireEvent.click(screen.getByRole("menuitem", { name: "下移" }));
  await waitFor(() => expect(idAt(3)).toBe(last));
  expect(server.commands.at(-1)).toEqual({ command: "move_entry", entry_id: last, to_index: 3 });
});
