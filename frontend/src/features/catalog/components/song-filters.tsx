import { useNavigate } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { FilterField, SortMenu, type SortOption } from "../../../shared/ui";
import { utf8ByteLength } from "../../../shared/lib/bytes";
import { MAX_SEARCH_BYTES, parseSearchText } from "../album-search";
import { catalogMessages } from "../messages";
import type { SongSearch, SongSort } from "../song-search";
import styles from "./song-filters.module.css";

type SortValue = "title" | SongSort;

const sortOptions: readonly SortOption<SortValue>[] = [
  { value: "title", get label() { return messagesFor(catalogMessages).sortByTitle; } },
  { value: "added_at_desc", get label() { return messagesFor(catalogMessages).sortRecent; } },
  { value: "artist", get label() { return messagesFor(catalogMessages).sortByArtist; } },
];

/** 超长的筛选词不静默丢弃：说明现状，不写进地址。 */
function validate(text: string): string | null {
  return utf8ByteLength(text.trim()) > MAX_SEARCH_BYTES ? messagesFor(catalogMessages).filterTooLong : null;
}

/**
 * 歌曲列表区块标题右侧：数量、筛选（平时收成放大镜，不和顶栏的全库搜索抢位置）与排序菜单。
 * 筛选边输入边出结果，一次输入过程只占一条历史（见 FilterField）；改任何一项都回到第 1 页，其余条件保留。
 */
export function SongFilters({ search, count }: { search: SongSearch; count: ReactNode }) {
  const m = useMessages(catalogMessages);
  const navigate = useNavigate();
  const go = (next: SongSearch, replace = false) => void navigate({ to: "/songs", search: { ...next, page: undefined }, replace });
  return (
    <div role="search" aria-label={m.filterSongs} className={styles.toolbar}>
      {count}
      <FilterField
        label={m.filterSongs}
        placeholder={m.filterSongsPlaceholder}
        value={search.q}
        normalize={parseSearchText}
        validate={validate}
        onCommit={(q, mode) => go({ ...search, q }, mode === "replace")}
        collapsible
      />
      <SortMenu options={sortOptions} value={search.sort ?? "title"} onChange={(sort) => go({ ...search, sort: sort === "title" ? undefined : sort })} />
    </div>
  );
}
