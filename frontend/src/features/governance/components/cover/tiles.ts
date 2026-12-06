import { messagesFor } from "../../../../shared/i18n";
import type { ReleaseAttachmentDTO } from "../../api/decoders";
import { governanceMessages } from "../../messages";
import type { CoverTile } from "./cover-picker";

export const attachmentKey = (item: Pick<ReleaseAttachmentDTO, "root_id" | "path">) => `${item.root_id}:${item.path}`;

const dirOf = (path: string) => (path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "");

/**
 * 附图排成网格的格子：按所在目录分组，专辑文件夹（最浅的那个目录）在前，子目录写成相对专辑文件夹的“Scans/”。
 * 本地图片（还没上传）排在最前，归在第一组里。
 */
export function coverTiles(items: readonly ReleaseAttachmentDTO[], local: CoverTile | null): CoverTile[] {
  const m = messagesFor(governanceMessages);
  const base = items.map((item) => dirOf(item.path)).sort((a, b) => a.split("/").length - b.split("/").length || a.localeCompare(b))[0] ?? "";
  const labelOf = (dir: string) => (dir === base ? m.coverAlbumFolder : base !== "" && dir.startsWith(`${base}/`) ? `${dir.slice(base.length + 1)}/` : `${dir}/`);
  const tiles = items
    .map((item): CoverTile => {
      const dir = dirOf(item.path);
      return { key: attachmentKey(item), name: item.path.slice(item.path.lastIndexOf("/") + 1), dir, dirLabel: labelOf(dir), width: item.width, height: item.height, src: item.thumbnail_url };
    })
    .sort((a, b) => (a.dir === b.dir ? 0 : a.dir === base ? -1 : b.dir === base ? 1 : a.dir.localeCompare(b.dir)));
  if (local === null) return tiles;
  const first = tiles[0];
  return [{ ...local, dir: first?.dir ?? "", dirLabel: first?.dirLabel ?? "" }, ...tiles];
}
