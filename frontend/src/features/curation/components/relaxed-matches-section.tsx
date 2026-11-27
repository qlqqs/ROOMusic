import { Link, useNavigate } from "@tanstack/react-router";
import { Layers } from "lucide-react";
import { useRef } from "react";
import { pageCountOf } from "../../../shared/lib/pagination";
import { formatDateTime } from "../../../shared/lib/time";
import { FilterChip, Pagination, QueryContent, SettingsGroup, Skeleton, VisuallyHidden } from "../../../shared/ui";
import type { RelaxedMatchDTO, RelaxedScope } from "../api/decoders";
import { matchConflictText } from "../curation-text";
import { useRelaxedMatches } from "../hooks/use-relaxed-matches";
import { RELAXED_SECTION_ID } from "./relaxed-matches-row";
import styles from "./curation-sections.module.css";

/** 一张的说明：认到哪一级、接受了哪些差异（同组几版都对得上、没有差异时写这一句）、查询时间。 */
function matchDetails(item: RelaxedMatchDTO): string {
  const level = item.level === "release" ? "认到版本" : "认到组";
  const differences = item.accepted_differences.length === 0 ? "同组几版都对得上" : `接受的差异：${[...new Set(item.accepted_differences.map(matchConflictText))].join("、")}`;
  return `${level} · ${differences} · ${formatDateTime(item.checked_at)} 查询`;
}

/**
 * 整理页的“放宽规则匹配的专辑”（design 1.7）：按查询时间从新到旧，可以只看版本存疑的；点专辑名打开这一版的详情逐张核对。
 * scope 与 page 来自地址（全部、第 1 页时没有参数）；整批撤销在进度一节的“放宽规则匹配”一行。
 */
export function RelaxedMatchesSection({ scope, page }: { scope: RelaxedScope; page: number }) {
  const matches = useRelaxedMatches(scope, page);
  const heading = useRef<HTMLHeadingElement>(null);
  const navigate = useNavigate();
  const choose = (next: RelaxedScope) =>
    void navigate({ to: "/settings/curation", search: (previous) => ({ ...previous, relaxed_scope: next === "all" ? undefined : next, relaxed_page: undefined }), replace: true, resetScroll: false });
  return (
    <div id={RELAXED_SECTION_ID}>
      <SettingsGroup
        title="放宽规则匹配的专辑"
        headingRef={heading}
        action={
          <span className={styles.chips} role="group" aria-label="范围">
            <FilterChip pressed={scope === "all"} onClick={() => choose("all")}>
              全部
            </FilterChip>
            <FilterChip pressed={scope === "version_uncertain"} onClick={() => choose("version_uncertain")}>
              版本存疑
            </FilterChip>
          </span>
        }
        footer={
          matches.data === undefined ? null : (
            <Pagination
              label="放宽规则匹配的专辑分页"
              page={matches.data.pagination.page}
              pageCount={pageCountOf(matches.data.pagination.total, matches.data.pagination.page_size)}
              renderLink={(targetPage, props) => (
                <Link to="/settings/curation" search={(previous) => ({ ...previous, relaxed_page: targetPage > 1 ? targetPage : undefined })} resetScroll={false} {...props} />
              )}
            />
          )
        }
      >
        <QueryContent query={matches} loading={<Skeleton label="正在加载放宽规则匹配的专辑" lines={3} />}>
          {(data) =>
            data.items.length === 0 ? (
              <p className={styles.groupNote}>{scope === "all" ? "没有按放宽规则认到的专辑。" : "没有版本存疑的专辑。"}</p>
            ) : (
              <ul className={styles.linkList}>
                {data.items.map((item) => (
                  <li key={item.release_id}>
                    <p>
                      <Link to="/albums/$groupId" params={{ groupId: item.group_id }} search={{ release: item.release_id }}>
                        <strong>{item.title === "" ? "（无标题）" : item.title}</strong>
                      </Link>
                      {item.version_uncertain ? (
                        <>
                          <Layers size={14} aria-hidden="true" className={styles.mark} />
                          <VisuallyHidden>，版本存疑</VisuallyHidden>
                        </>
                      ) : null}
                      <span className={styles.meta}>
                        {item.artist === "" ? "" : ` · ${item.artist}`} · {matchDetails(item)}
                      </span>
                    </p>
                  </li>
                ))}
              </ul>
            )
          }
        </QueryContent>
      </SettingsGroup>
    </div>
  );
}
