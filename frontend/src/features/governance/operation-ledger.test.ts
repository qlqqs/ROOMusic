import { describe, expect, it } from "vitest";
import { sampleBody } from "../../test/api-samples";
import { decodeOperationPage } from "./api/decoders";
import { foldReverts, groupByDay } from "./operation-ledger";

const { items } = decodeOperationPage(sampleBody("operations/list"));
const [revert, original, older, oldest] = items;
if (revert === undefined || original === undefined || older === undefined || oldest === undefined) throw new Error("操作记录样本不完整");

describe("foldReverts", () => {
  it("同页撤销并入原记录，保留其余记录的顺序", () => {
    expect(foldReverts([revert, older, original, oldest])).toEqual([
      { item: older, revertedBy: null },
      { item: original, revertedBy: revert },
      { item: oldest, revertedBy: null },
    ]);
  });

  it("原记录不在本页时，撤销记录单独保留", () => {
    expect(foldReverts([revert, older])).toEqual([
      { item: revert, revertedBy: null },
      { item: older, revertedBy: null },
    ]);
  });

  it.each([
    { label: "仍可撤销", patch: { revertible: true } },
    { label: "已被撤销", patch: { reverted_by: older.id } },
  ])("撤销记录本身$label时保留两条", ({ patch }) => {
    const entry = { ...revert, ...patch };
    expect(foldReverts([entry, original])).toEqual([
      { item: entry, revertedBy: null },
      { item: original, revertedBy: null },
    ]);
  });
});

describe("groupByDay", () => {
  it("按当地日历日分组，将相邻的同日记录放在一起", () => {
    const latest = { ...original, created_at: "2026-01-02T01:00:00Z" };
    const sameDay = { ...older, created_at: "2026-01-01T16:00:00Z" };
    const previousDay = { ...oldest, created_at: "2026-01-01T15:59:00Z" };
    const entries = foldReverts([latest, sameDay, previousDay]);
    expect(groupByDay(entries, "Asia/Shanghai")).toEqual([
      { day: "2026-01-02", first: latest.created_at, entries: entries.slice(0, 2) },
      { day: "2026-01-01", first: previousDay.created_at, entries: entries.slice(2) },
    ]);
  });
});
