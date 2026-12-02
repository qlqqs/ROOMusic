import { useCallback, useSyncExternalStore } from "react";

// 最近搜索：每个账号在这台浏览器上的最近几个搜索词，只存在 localStorage，不上传。同一浏览器上的家庭成员各看各的。
// 存储不可用（隐私模式、被禁用、配额满）时读出空列表、写入静默放弃，搜索本身不受影响。

/** 最多记几条。 */
export const MAX_RECENT_SEARCHES = 6;

const KEY_PREFIX = "roomusic:recent-searches:";

function keyOf(userId: string): string {
  return `${KEY_PREFIX}${userId}`;
}

function storage(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

/** 读出某个账号的最近搜索：不是字符串数组的内容当作空。 */
export function readRecentSearches(userId: string): readonly string[] {
  try {
    const raw = storage()?.getItem(keyOf(userId));
    if (raw == null) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((value): value is string => typeof value === "string" && value.trim() !== "").slice(0, MAX_RECENT_SEARCHES);
  } catch {
    return [];
  }
}

/** 把一个搜索词放到最前：不分大小写去重，超过上限的旧词丢掉。纯函数。 */
export function withRecentSearch(list: readonly string[], q: string): readonly string[] {
  const folded = q.toLocaleLowerCase();
  return [q, ...list.filter((item) => item.toLocaleLowerCase() !== folded)].slice(0, MAX_RECENT_SEARCHES);
}

const listeners = new Set<() => void>();
// useSyncExternalStore 要求快照在内容不变时是同一个引用：按账号缓存上一次读到的数组与原始字符串。
const snapshots = new Map<string, { raw: string | null; list: readonly string[] }>();

function rawOf(userId: string): string | null {
  try {
    return storage()?.getItem(keyOf(userId)) ?? null;
  } catch {
    return null;
  }
}

function snapshotOf(userId: string): readonly string[] {
  const raw = rawOf(userId);
  const cached = snapshots.get(userId);
  if (cached !== undefined && cached.raw === raw) return cached.list;
  const list = readRecentSearches(userId);
  snapshots.set(userId, { raw, list });
  return list;
}

function write(userId: string, list: readonly string[]) {
  try {
    const target = storage();
    if (target === null) return;
    if (list.length === 0) target.removeItem(keyOf(userId));
    else target.setItem(keyOf(userId), JSON.stringify(list));
  } catch {
    // 写不进去就算了：最近搜索只是便利，不影响搜索。
  }
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  // 别的标签页改了同一个键时也跟着变。
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key.startsWith(KEY_PREFIX)) listener();
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", onStorage);
  };
}

const EMPTY: readonly string[] = [];

export type RecentSearches = {
  list: readonly string[];
  remember: (q: string) => void;
  remove: (q: string) => void;
  clear: () => void;
};

/** 当前账号的最近搜索与三个修改动作。userId 为 null（还没有账号）时是空列表，动作什么都不做。 */
export function useRecentSearches(userId: string | null): RecentSearches {
  const list = useSyncExternalStore(
    subscribe,
    () => (userId === null ? EMPTY : snapshotOf(userId)),
    () => EMPTY,
  );
  const remember = useCallback((q: string) => {
    if (userId !== null && q.trim() !== "") write(userId, withRecentSearch(readRecentSearches(userId), q.trim()));
  }, [userId]);
  const remove = useCallback((q: string) => {
    if (userId !== null) write(userId, readRecentSearches(userId).filter((item) => item !== q));
  }, [userId]);
  const clear = useCallback(() => {
    if (userId !== null) write(userId, []);
  }, [userId]);
  return { list, remember, remove, clear };
}
