import { useQuery } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import type { FolderListingDTO } from "../api/decoders";
import { fetchFolders } from "../api/endpoints";
import { libraryKeys } from "../query-keys";
import { textCollator } from "../../../shared/i18n";

// 后端按字节序返回；这里按名字自然排序：“Disc 2”在“Disc 10”前，不分大小写，中文按拼音。

function sorted(listing: FolderListingDTO): FolderListingDTO {
  return { ...listing, items: [...listing.items].sort((a, b) => textCollator().compare(a.name, b.name)) };
}

/** 一个文件夹的子文件夹（管理员）；path 为 null 是起点。给了 rootId 时只在这个目录之内浏览。 */
export function useFolderListing(path: string | null, rootId: string | null = null) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: libraryKeys.folders(generation, path, rootId),
    queryFn: ({ signal }) => fetchFolders(path, rootId, signal),
    select: (response) => sorted(response.data),
  });
}
