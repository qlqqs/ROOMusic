import { useNavigate } from "@tanstack/react-router";
import { FilterChip, FilterField, SortMenu, type SortOption } from "../../../shared/ui";
import { utf8ByteLength } from "../../../shared/lib/bytes";
import { artistFilterRoles, type ArtistRole, artistRoleLabel, MAX_SEARCH_BYTES, parseSearchText } from "../../catalog";
import type { ArtistsSearch } from "../artist-search";
import styles from "./artist-filters.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { artistMessages } from "../messages";

type ArtistSort = "name" | "album_count";

const sortOptions: readonly SortOption<ArtistSort>[] = [
  { value: "name", get label() { return messagesFor(artistMessages).sortByName; } },
  { value: "album_count", get label() { return messagesFor(artistMessages).sortByAlbums; } },
];

/** 超长的筛选词不静默丢弃：说明现状，不写进地址。 */
function validate(text: string): string | null {
  return utf8ByteLength(text.trim()) > MAX_SEARCH_BYTES ? messagesFor(artistMessages).filterTooLong : null;
}

/**
 * 艺人列表的工具条：左边一排角色胶囊（单选，“全部”与各角色），右边筛选与排序菜单。筛选平时收成放大镜（全库搜索在顶栏），
 * 边输入边出结果，一次输入过程只占一条历史（见 FilterField）；
 * 任何一项改变都回到第 1 页。地址里的 release_artist（只匹配发行艺人）没有单独的胶囊，显示在“专辑艺人”下。
 * 换成按专辑数排序时首字母不再适用（列表不分组），一起去掉。
 */
/** rail：手机上右侧有竖排的首字母索引时为真，工具条右边让出它的位置。 */
export function ArtistFilters({ search, rail = false }: { search: ArtistsSearch; rail?: boolean }) {
  const m = useMessages(artistMessages);
  const navigate = useNavigate();
  const go = (next: ArtistsSearch, replace = false) => void navigate({ to: "/artists", search: { ...next, page: undefined }, replace });
  const selected: ArtistRole | undefined = search.role === "release_artist" ? "album_artist" : search.role;
  return (
    <div role="search" aria-label={m.filterArtists} className={styles.toolbar} data-rail={rail ? "" : undefined}>
      <div role="group" aria-label={m.role} className={styles.chips}>
        <FilterChip pressed={selected === undefined} onClick={() => go({ ...search, role: undefined })}>
          {m.all}
        </FilterChip>
        {artistFilterRoles.map((role) => (
          <FilterChip key={role} pressed={selected === role} onClick={() => go({ ...search, role })}>
            {artistRoleLabel(role)}
          </FilterChip>
        ))}
      </div>
      <div className={styles.end}>
        <FilterField
          label={m.filterArtists}
          placeholder={m.filterPlaceholder}
          value={search.q}
          normalize={parseSearchText}
          validate={validate}
          onCommit={(q, mode) => go({ ...search, q }, mode === "replace")}
          collapsible
        />
        <SortMenu
          options={sortOptions}
          value={search.sort ?? "name"}
          onChange={(value) => {
            const sort = value === "album_count" ? value : undefined;
            go({ ...search, sort, initial: sort === undefined ? search.initial : undefined });
          }}
        />
      </div>
    </div>
  );
}
