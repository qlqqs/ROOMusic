import type { ReactNode } from "react";
import { Button } from "./button";
import { FailureNotice } from "./failure-notice";
import { LoadFailure } from "./load-failure";
import { useMessages } from "../i18n";
import { uiMessages } from "./messages";

/** 查询结果的最小结构形状：shared/ui 不依赖具体的查询库。 */
export type QuerySource<T> = {
  status: "pending" | "error" | "success";
  data: T | undefined;
  error: unknown;
  refetch: () => unknown;
};

type QueryContentProps<T> = {
  query: QuerySource<T>;
  /** 首次加载的占位（保留区块结构，不画成空库）。 */
  loading: ReactNode;
  children: (data: T) => ReactNode;
};

/**
 * 数据区块的四种状态：首次加载、失败、成功、以及“刷新失败但还有旧数据”。
 * 没有数据而失败时由 LoadFailure 占住区块的位置并给出重试；有旧数据时继续显示旧数据，行内错误与重试在其上方。
 */
export function QueryContent<T>({ query, loading, children }: QueryContentProps<T>) {
  const m = useMessages(uiMessages);
  const retry = (
    <Button onClick={() => void query.refetch()}>{m.retry}</Button>
  );
  if (query.status === "pending") return <>{loading}</>;
  if (query.status === "error") {
    if (query.data === undefined) return <LoadFailure error={query.error} onRetry={query.refetch} />;
    return (
      <>
        <FailureNotice error={query.error} action={retry} />
        {children(query.data)}
      </>
    );
  }
  return query.data === undefined ? null : <>{children(query.data)}</>;
}
