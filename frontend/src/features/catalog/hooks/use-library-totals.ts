import { useQuery } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchLibraryTotals } from "../api/endpoints";
import { catalogKeys } from "../query-keys";

/** 概览用的专辑数与需要关注的专辑数，一次请求取两个数。 */
export function useLibraryTotals() {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: catalogKeys.totals(generation),
    queryFn: ({ signal }) => fetchLibraryTotals(signal),
    select: (response) => response.data,
  });
}
