import { ChevronLeft, ChevronRight } from "lucide-react";
import { type ReactNode, useId, useRef, useState } from "react";
import { pageCountOf } from "../../../shared/lib/pagination";
import { Button, DialogBody, DialogHeader, ModalDialog, QueryContent, Skeleton, StatusTag } from "../../../shared/ui";
import type { ArtistDetailDTO, ArtistNameDTO } from "../api/decoders";
import { useArtistNames } from "../hooks/use-artists";
import styles from "./artist-aliases.module.css";
import { useMessages } from "../../../shared/i18n";
import { artistMessages } from "../messages";

export type RenderArtistName = (name: ArtistNameDTO, detail: ArtistDetailDTO) => ReactNode;
export type RenderArtistAddName = (detail: ArtistDetailDTO, empty: boolean) => ReactNode;

type AliasProps = {
  detail: ArtistDetailDTO;
  /** 管理员：一个别名渲染成菜单按钮（设为主名、删除手动别名）；不给时是文字。 */
  renderName?: RenderArtistName | undefined;
  /** 管理员：行尾的“添加别名”（empty：还没有别名，写出文字）。给了就总有这一行。 */
  renderAddName?: RenderArtistAddName | undefined;
};

function NameItem({ name, detail, renderName }: { name: ArtistNameDTO; detail: ArtistDetailDTO; renderName?: RenderArtistName | undefined }) {
  return <>{renderName?.(name, detail) ?? <span className={styles.text}>{name.name}</span>}</>;
}

/**
 * 页头主名下面的“又名”一行：主名以外的写法与手动别名，主名不再重复。详情先给出的若干个直接列出，更多时行尾“还有 N 个”打开全部名字。
 * 没有别名时不出现；管理员总有这一行，用来添加别名。
 */
export function ArtistAliases({ detail, renderName, renderAddName }: AliasProps) {
  const m = useMessages(artistMessages);
  const [showAll, setShowAll] = useState(false);
  const aliases = detail.names.filter((name) => !name.is_display_name);
  const hidden = detail.names_pagination.total - detail.names.length;
  if (aliases.length === 0 && hidden <= 0 && renderAddName === undefined) return null;
  return (
    <div className={styles.line}>
      {aliases.length === 0 ? null : (
        <>
          <span className={styles.label} aria-hidden="true">
            {m.aka}
          </span>
          <ul className={styles.list} aria-label={m.aka}>
            {aliases.map((name) => (
              <li key={name.id} className={styles.item}>
                <NameItem name={name} detail={detail} renderName={renderName} />
              </li>
            ))}
          </ul>
        </>
      )}
      {hidden > 0 ? (
        <button type="button" className={styles.more} onClick={() => setShowAll(true)}>
          {m.moreCount(hidden)}
        </button>
      ) : null}
      {renderAddName?.(detail, aliases.length === 0)}
      {showAll ? <AllNamesDialog detail={detail} renderName={renderName} onClose={() => setShowAll(false)} /> : null}
    </div>
  );
}

/** 全部名字（名字多于详情给出的数量时）：分页读取，主名标出；管理员的操作与页头的别名相同。 */
function AllNamesDialog({ detail, renderName, onClose }: { detail: ArtistDetailDTO; renderName?: RenderArtistName | undefined; onClose: () => void }) {
  const m = useMessages(artistMessages);
  const titleId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const [page, setPage] = useState(1);
  const names = useArtistNames(detail.artist.id, page, true);
  const pagination = names.data?.pagination;
  const pageCount = pagination === undefined ? 1 : pageCountOf(pagination.total, pagination.page_size);
  return (
    <ModalDialog open size="md" titleId={titleId} initialFocus={headingRef} onRequestClose={onClose} closeOnBackdrop>
      <DialogHeader titleId={titleId} title={m.allNamesOf(detail.artist.name)} headingRef={headingRef} onClose={onClose} />
      <DialogBody>
        <QueryContent query={names} loading={<Skeleton label={m.loadingNames} lines={6} />}>
          {(data) => (
            <ul className={styles.all} aria-busy={names.isPlaceholderData}>
              {data.items.map((name) => (
                <li key={name.id} className={styles.row}>
                  {name.is_display_name ? <span className={styles.text}>{name.name}</span> : <NameItem name={name} detail={detail} renderName={renderName} />}
                  {name.is_display_name ? <StatusTag>{m.primaryName}</StatusTag> : null}
                </li>
              ))}
            </ul>
          )}
        </QueryContent>
        {pageCount > 1 ? (
          <div className={styles.pager}>
            <Button variant="icon" icon={<ChevronLeft size={16} />} label={m.previousPage} disabled={page <= 1} onClick={() => setPage(page - 1)} />
            <span className={styles.pageText}>
              {page} / {pageCount}
            </span>
            <Button variant="icon" icon={<ChevronRight size={16} />} label={m.nextPage} disabled={page >= pageCount} onClick={() => setPage(page + 1)} />
          </div>
        ) : null}
      </DialogBody>
    </ModalDialog>
  );
}
