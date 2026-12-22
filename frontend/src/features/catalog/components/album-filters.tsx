import { useNavigate } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { FilterChip, FilterField, SortMenu, type SortOption } from "../../../shared/ui";
import { utf8ByteLength } from "../../../shared/lib/bytes";
import { type AlbumSearch, MAX_SEARCH_BYTES, parseSearchText } from "../album-search";
import styles from "./album-filters.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

type AlbumSort = "title" | "added_at_desc";

const sortOptions: readonly SortOption<AlbumSort>[] = [
  { value: "title", get label() { return messagesFor(catalogMessages).sortByTitle; } },
  { value: "added_at_desc", get label() { return messagesFor(catalogMessages).sortRecent; } },
];

/** 超长的筛选词不静默丢弃：说明现状，不写进地址。 */
function validate(text: string): string | null {
  return utf8ByteLength(text.trim()) > MAX_SEARCH_BYTES ? messagesFor(catalogMessages).filterTooLong : null;
}

/**
 * 专辑列表的工具条：左边“全部 | 需要关注”两个单选胶囊（同艺人列表的角色胶囊），右边筛选与排序菜单。筛选边输入边出结果，一次输入过程只占一条历史（见 FilterField）；
 * 改任何一项都回到第 1 页，其余条件保留。输入框跟着地址走（后退、前进时回到地址里的值）。
 * 这里只筛当前列表，平时收成放大镜，不和顶栏的全库搜索（专辑、艺人、曲目一起）抢位置。end 是排序后面由页面放进来的操作（管理员的写入文件标签）。
 */
export function AlbumFilters({ search, end }: { search: AlbumSearch; end?: ReactNode }) {
  const m = useMessages(catalogMessages);
  const navigate = useNavigate();
  const go = (next: AlbumSearch, replace = false) => void navigate({ to: "/albums", search: { ...next, page: undefined }, replace });
  return (
    <div role="search" aria-label={m.filterAlbums} className={styles.toolbar}>
      <div role="group" aria-label={m.scope} className={styles.chips}>
        <FilterChip pressed={search.attention === undefined} onClick={() => go({ ...search, attention: undefined })}>
          {m.all}
        </FilterChip>
        {/* 再点一次回到全部，与“全部”效果相同。 */}
        <FilterChip pressed={search.attention === "required"} onClick={() => go({ ...search, attention: search.attention === "required" ? undefined : "required" })}>
          {m.needsAttention}
        </FilterChip>
      </div>
      <div className={styles.end}>
        <FilterField
          label={m.filterAlbums}
          placeholder={m.filterAlbumsPlaceholder}
          value={search.q}
          normalize={parseSearchText}
          validate={validate}
          onCommit={(q, mode) => go({ ...search, q }, mode === "replace")}
          collapsible
        />
        <SortMenu options={sortOptions} value={search.sort ?? "title"} onChange={(sort) => go({ ...search, sort: sort === "added_at_desc" ? sort : undefined })} />
        {end}
      </div>
    </div>
  );
}
