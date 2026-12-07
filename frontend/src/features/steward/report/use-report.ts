import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { stewardKeys } from "../query-keys";
import type { ReportDTO } from "./decoders";
import { closeReport, fetchReport, markReportOpened } from "./endpoints";

/**
 * 一份报告的当前状态：先用手上的快照（工具结果或待处理条目），挂载时再读一次最新的（复查可能已经更新或关闭了它）。
 * 打开 GitHub、关闭之后用返回的报告替换缓存，onChanged 让调用方刷新自己的列表。
 */
export function useReport(snapshot: ReportDTO, onChanged?: () => void) {
  const { generation } = useViewerScope();
  const client = useQueryClient();
  const key = stewardKeys.report(generation, snapshot.id);
  const query = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => fetchReport(snapshot.id, signal),
    select: (response) => response.data,
    initialData: { status: 200, data: snapshot },
    initialDataUpdatedAt: 0,
    staleTime: 0,
  });
  const settle = (response: { status: number; data: ReportDTO }) => {
    client.setQueryData(key, response);
    onChanged?.();
  };
  const opened = useMutation({ mutationFn: () => markReportOpened(snapshot.id), onSuccess: settle });
  const closed = useMutation({ mutationFn: () => closeReport(snapshot.id), onSuccess: settle });
  return { report: query.data, opened, closed };
}
