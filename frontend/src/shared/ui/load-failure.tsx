import { CircleAlert, CloudOff, RotateCcw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { describeError, failureOf, type FailureContext } from "../api";
import { useMessages } from "../i18n";
import { Button } from "./button";
import { FailureNotice } from "./failure-notice";
import { RequestIdButton } from "./notice";
import styles from "./load-failure.module.css";
import { uiMessages } from "./messages";

type LoadFailureProps = {
  /** 查询抛出的错误；不是 ApiError 时按未预期的错误显示。 */
  error: unknown;
  /** 重新读取；返回 promise 时按钮在它结束前显示忙碌。 */
  onRetry: () => unknown;
  /** 一句话说明没加载到什么，例如“无法加载 API 密钥”；默认“无法加载”。 */
  title?: string;
  context?: FailureContext;
  /** 按错误码覆盖后端错误的文案。 */
  messages?: Readonly<Record<string, string>>;
};

/**
 * 区块没读到数据：占住内容的位置，居中写图标、一句标题、原因和“重试”。
 * 连不上服务器用断云图标，其余用警示图标；请求 ID 由“重试”旁的图标按钮复制。错误用 role="alert"。
 * 已经有旧数据时不用它：旧数据继续显示，错误改用行内的 FailureNotice。
 */
export function LoadFailure({ error, onRetry, title, context, messages }: LoadFailureProps) {
  const m = useMessages(uiMessages);
  const failure = failureOf(error);
  const description = describeError(error, { context, messages });
  const Icon = failure?.kind === "network" ? CloudOff : CircleAlert;
  const [busy, setBusy] = useState(false);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  useEffect(() => {
    if (description.requestId) console.info(`请求 ID：${description.requestId}`);
  }, [description.requestId]);
  const retry = () => {
    const result = onRetry();
    if (!(result instanceof Promise)) return;
    setBusy(true);
    const done = () => {
      if (mounted.current) setBusy(false);
    };
    // 重试本身的失败由查询状态显示，这里只结束忙碌。
    void result.then(done, done);
  };
  return (
    <div className={styles.failure} role="alert">
      <Icon className={styles.icon} size={26} aria-hidden="true" />
      <p className={styles.title}>{title ?? m.loadFailed}</p>
      <p className={styles.message}>{description.message}</p>
      <div className={styles.actions}>
        <Button variant="primary" icon={<RotateCcw size={15} aria-hidden="true" />} busy={busy} onClick={retry}>
          {m.retry}
        </Button>
        {description.requestId ? <RequestIdButton requestId={description.requestId} /> : null}
      </div>
    </div>
  );
}

type FailedQuery = { data: unknown; error: unknown; refetch: () => unknown };

/**
 * 查询失败时二选一：还没有数据时用 LoadFailure 占住位置，有旧数据时用行内的 FailureNotice 加“重试”（旧数据照常显示在下面）。
 * 只在查询已经失败（isError）时渲染它。
 */
export function QueryFailure({ query, title, context, messages }: { query: FailedQuery; title?: string; context?: FailureContext; messages?: Readonly<Record<string, string>> }) {
  const m = useMessages(uiMessages);
  const optional = { ...(title === undefined ? {} : { title }), ...(context === undefined ? {} : { context }), ...(messages === undefined ? {} : { messages }) };
  if (query.data === undefined) return <LoadFailure error={query.error} onRetry={query.refetch} {...optional} />;
  return <FailureNotice error={query.error} {...optional} action={<Button onClick={() => void query.refetch()}>{m.retry}</Button>} />;
}
