import { calendarDayKey } from "../../shared/lib/time";
import type { OperationItemDTO } from "./api/decoders";

/** 账簿里的一条：记录本身，以及并进来的那条撤销记录（同一页里撤销了它的记录）。 */
export type LedgerEntry = { item: OperationItemDTO; revertedBy: OperationItemDTO | null };

/** 同一个本地日历日的记录；day 是 `YYYY-MM-DD`，first 是这一天任意一条的时间（用来写“今天”“昨天”）。 */
export type LedgerDay = { day: string; first: string; entries: LedgerEntry[] };

/**
 * 撤销记录并进被撤销的记录：两条在同一页、撤销记录本身不能再撤销也没有被撤销时，撤销记录不单独成行，挂在原记录下面。
 * 原记录在别的页，或撤销记录自己还能操作（可撤销、已被撤销）时照常单独一行，不把可点的“撤销”藏起来。顺序保持接口给的倒序。
 */
export function foldReverts(items: readonly OperationItemDTO[]): LedgerEntry[] {
  const byId = new Map(items.map((item) => [item.id, item]));
  const folded = new Map<string, OperationItemDTO>();
  for (const item of items) {
    if (item.type !== "revert" || item.reverts === null || item.revertible || item.reverted_by !== null) continue;
    const original = byId.get(item.reverts);
    if (original !== undefined && original.reverted_by === item.id) folded.set(original.id, item);
  }
  const hidden = new Set([...folded.values()].map((item) => item.id));
  return items.filter((item) => !hidden.has(item.id)).map((item) => ({ item, revertedBy: folded.get(item.id) ?? null }));
}

/** 按本地日历日把相邻的记录分组，保持原有顺序（接口已按时间倒序）。 */
export function groupByDay(entries: readonly LedgerEntry[], timeZone?: string): LedgerDay[] {
  const days: LedgerDay[] = [];
  for (const entry of entries) {
    const day = calendarDayKey(entry.item.created_at, timeZone) ?? "";
    const last = days.at(-1);
    if (last !== undefined && last.day === day) last.entries.push(entry);
    else days.push({ day, first: entry.item.created_at, entries: [entry] });
  }
  return days;
}
