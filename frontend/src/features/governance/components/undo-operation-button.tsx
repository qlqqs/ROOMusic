import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { describeFailure, failureOf } from "../../../shared/api";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { ToastAction, useToastItem } from "../../../shared/ui";
import { revertOperation } from "../api/endpoints";
import { governanceFailureMessages } from "./governance-messages";

/**
 * 提示里的“撤销”：直接撤掉这次修改，提示换成结果；撤销之后刷新页面上的数据。
 * 撤不了（之后又改过、已经撤过）时提示说明原因，并给出去操作记录的链接。
 */
export function UndoOperationButton({ operationId, onUndone }: { operationId: string; onUndone?: () => void }) {
  const toast = useToastItem();
  const queryClient = useQueryClient();
  const [busy, setBusy] = useState(false);
  const undo = async () => {
    setBusy(true);
    try {
      await revertOperation(operationId, newIdempotencyKey());
      await queryClient.invalidateQueries();
      toast.replace({ tone: "success", message: "已撤销" });
      onUndone?.();
    } catch (error) {
      const failure = failureOf(error);
      const description = failure === null ? { message: "发生未知错误，请刷新页面后重试。", requestId: null } : describeFailure(failure, { context: "write", messages: governanceFailureMessages });
      toast.replace({
        tone: "error",
        title: "无法撤销",
        message: description.message,
        requestId: description.requestId,
        action: <Link to="/settings/operations">操作记录</Link>,
      });
    }
  };
  return (
    <ToastAction busy={busy} onClick={() => void undo()}>
      撤销
    </ToastAction>
  );
}
