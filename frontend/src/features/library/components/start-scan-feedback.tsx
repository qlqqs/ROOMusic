import { Link } from "@tanstack/react-router";
import { ToastButton, useMutationToast } from "../../../shared/ui";
import type { useBeginScan } from "../hooks/use-scan-commands";
import { scanFailureMessages } from "./root-messages";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

type StartScanFeedbackProps = Pick<ReturnType<typeof useBeginScan>, "start" | "begin">;

/**
 * “扫描改动”与“全部重新读取”的结果，弹在顶部：失败时按原来的模式重试；已有扫描在运行（200）时提示并链接到那一个。
 * 新建的扫描就地出现在扫描行里，不弹。
 */
export function StartScanFeedback({ start, begin }: StartScanFeedbackProps) {
  const m = useMessages(libraryMessages);
  useMutationToast(start, {
    key: "start-scan",
    success: (result) =>
      result.status === 200
        ? {
            tone: "info",
            message: m.scanAlreadyRunning,
            action: (
              <Link to="/settings/library/scans/$scanId" params={{ scanId: result.data.id }}>
                {m.viewThisScan}
              </Link>
            ),
          }
        : null,
    failure: { messages: scanFailureMessages, action: <ToastButton onClick={() => begin(start.variables)}>{m.retry}</ToastButton> },
  });
  return null;
}
