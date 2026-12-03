import { ServerOff } from "lucide-react";
import { describeFailure, type ApiFailure } from "../../shared/api";
import { Button, RequestIdButton } from "../../shared/ui";
import { AuthLayout } from "./auth-layout";
import styles from "./auth-layout.module.css";

/** 启动时无法确认服务或会话（例如 503）：卡片里的状态块，原因取自错误说明，可重试；有请求 ID 时旁边是复制按钮。 */
export function ServiceUnavailablePage({ failure, onRetry }: { failure: ApiFailure; onRetry: () => void }) {
  const description = describeFailure(failure);
  return (
    <AuthLayout title="暂时无法使用" description={<span role="alert">{description.message}</span>} icon={<ServerOff />}>
      <div className={styles.statusActions}>
        <Button variant="primary" onClick={onRetry}>重试</Button>
        {description.requestId === null ? null : <RequestIdButton requestId={description.requestId} />}
      </div>
    </AuthLayout>
  );
}
