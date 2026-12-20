import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { describeFailure, failureOf } from "../../../shared/api";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { ToastAction, useToastItem } from "../../../shared/ui";
import { revertOperation } from "../api/endpoints";
import { governanceFailureMessages } from "./governance-messages";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

/**
 * 提示里的“撤销”：直接撤掉这次修改，提示换成结果；撤销之后刷新页面上的数据。
 * 撤不了（之后又改过、已经撤过）时提示说明原因，并给出去操作记录的链接。
 */
export function UndoOperationButton({ operationId, onUndone }: { operationId: string; onUndone?: () => void }) {
  const m = useMessages(governanceMessages);
  const toast = useToastItem();
  const queryClient = useQueryClient();
  const [busy, setBusy] = useState(false);
  const undo = async () => {
    setBusy(true);
    try {
      await revertOperation(operationId, newIdempotencyKey());
      // 有意整体刷新：撤销的可能是任何一种操作，改动的数据散在多个页面，逐类列键容易漏。
      await queryClient.invalidateQueries();
      toast.replace({ tone: "success", message: m.uoDone });
      onUndone?.();
    } catch (error) {
      const failure = failureOf(error);
      const description = failure === null ? { message: m.unknownError, requestId: null } : describeFailure(failure, { context: "write", messages: governanceFailureMessages });
      toast.replace({
        tone: "error",
        title: m.uoFailed,
        message: description.message,
        requestId: description.requestId,
        action: <Link to="/settings/operations">{m.activityLog}</Link>,
      });
    }
  };
  return (
    <ToastAction busy={busy} onClick={() => void undo()}>
      {m.undo}
    </ToastAction>
  );
}
