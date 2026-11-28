import { useState } from "react";

type Entry<T> = { key: string; item: T; done: boolean };

function merge<T>(previous: readonly Entry<T>[], items: readonly T[], keyOf: (item: T) => string): Entry<T>[] {
  const fresh = new Map(items.map((item) => [keyOf(item), item]));
  const merged: Entry<T>[] = [];
  // 按上一轮的顺序：还在的用新数据，不在的作为已处理留下；新出现的项排在后面。
  for (const entry of previous) {
    const current = fresh.get(entry.key);
    if (current === undefined) merged.push({ key: entry.key, item: entry.item, done: true });
    else {
      merged.push({ key: entry.key, item: current, done: false });
      fresh.delete(entry.key);
    }
  }
  for (const [key, item] of fresh) merged.push({ key, item, done: false });
  return merged;
}

/**
 * 处理完仍留在列表里：同一个列表（scope 相同，如同一筛选与页码）重新读取后，上一轮有、这一轮没有的项按原位置插回并标记 done，
 * 直到 scope 变了（换筛选、翻页）或页面卸载。用于队列页“处理后打勾变灰、不突然跳走”。
 * placeholder 为真（上一页的占位数据）时原样显示、不记录，避免旧范围的项混进新范围。
 * 按 React 的“根据上一次渲染调整状态”写法在渲染中更新，不用 effect，避免先闪一下没有它的列表。
 */
export function useStickyItems<T>(items: readonly T[] | undefined, keyOf: (item: T) => string, scope: string, placeholder = false): { item: T; done: boolean }[] {
  const [state, setState] = useState<{ scope: string; items: readonly T[] | undefined; merged: Entry<T>[] }>({ scope, items: undefined, merged: [] });
  // 换筛选、翻页时 TanStack Query 先给上一页的占位数据：照样显示（列表带 aria-busy），但不记进这一范围。
  if (placeholder) return (items ?? []).map((item) => ({ item, done: false }));
  if (state.items !== items || state.scope !== scope) {
    const merged = items === undefined ? (state.scope === scope ? state.merged : []) : merge(state.scope === scope ? state.merged : [], items, keyOf);
    setState({ scope, items, merged });
    return merged;
  }
  return state.merged;
}
