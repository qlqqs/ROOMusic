import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect } from "react";
import { useViewerScope } from "../../auth";
import { formatCount } from "../../../shared/lib/number";
import { useToast } from "../../../shared/ui";
import { libraryKeys } from "../query-keys";
import type { FinishedBatch } from "../upload-queue";
import { uploadQueue } from "../upload-store";

/** “2 个文件夹 · 3 个零散文件 · 24 首”：没有的部分不写。 */
function uploadedParts(batch: FinishedBatch): string[] {
  const parts: string[] = [];
  if (batch.folders > 0) parts.push(`${formatCount(batch.folders)} 个文件夹`);
  if (batch.looseFiles > 0) parts.push(`${formatCount(batch.looseFiles)} 个零散文件`);
  parts.push(`${formatCount(batch.tracks)} 首`);
  return parts;
}

/**
 * 一批上传结束时弹出结果（在哪个页面都弹），并刷新上传目录的状态、最近上传与目录列表。挂在已登录布局里；
 * 会话结束时布局卸载，未完成的上传随之取消。
 */
export function UploadToasts() {
  const toaster = useToast();
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();

  useEffect(() => {
    const off = uploadQueue.onFinished((batch) => {
      void queryClient.invalidateQueries({ queryKey: libraryKeys.uploads(generation) });
      void queryClient.invalidateQueries({ queryKey: libraryKeys.roots(generation) });
      toaster.show(
        batch.tracks === 0
          ? { key: "upload-finished", tone: "info", message: "上传完成，没有新的曲目：目录里已有这些文件。" }
          : {
              key: "upload-finished",
              tone: "success",
              message: `已上传 ${uploadedParts(batch).join(" · ")}${batch.scanId === null ? "" : "，正在扫描"}`,
              ...(batch.scanId === null
                ? {}
                : {
                    action: (
                      <Link to="/settings/library/scans/$scanId" params={{ scanId: batch.scanId }}>
                        查看
                      </Link>
                    ),
                  }),
            },
      );
    });
    return () => {
      off();
      if (uploadQueue.snapshot().batchId !== null) void uploadQueue.cancelAll().catch(() => undefined);
    };
  }, [toaster, queryClient, generation]);

  return null;
}
