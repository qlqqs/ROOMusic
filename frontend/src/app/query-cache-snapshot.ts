import type { QueryClient } from "@tanstack/react-query";
import { failureOf } from "../shared/api";
import { redactJson } from "../shared/diagnostics";

/** [功能名, 查询名]：查询键是 ["viewer", 代次, 功能名, 查询名, ...]（features/auth 的 viewerQueryKey）。 */
export type PrivateQuery = readonly [string, string];

const DATA_LIMIT = 16 * 1024;

function countOf(data: unknown): number | null {
  if (Array.isArray(data)) return data.length;
  if (typeof data === "object" && data !== null) {
    for (const key of ["items", "data", "pages"]) {
      const value = (data as Record<string, unknown>)[key];
      if (Array.isArray(value)) return value.length;
    }
  }
  return null;
}

function boundedData(data: unknown): unknown {
  const redacted = redactJson(data);
  const text = JSON.stringify(redacted) ?? "null";
  return text.length <= DATA_LIMIT ? redacted : { truncated: true, bytes: text.length, preview: text.slice(0, DATA_LIMIT) };
}

/** 现场检查的“前端缓存”项：每个查询的状态、更新时间、错误与数据（凭据屏蔽、单项有上限）；管家的对话与记忆只给键名与条数。 */
export function queryCacheSnapshot(queryClient: QueryClient, privateQueries: readonly PrivateQuery[]): unknown {
  const queries = queryClient.getQueryCache().getAll();
  return {
    total: queries.length,
    queries: queries.map((query) => {
      const { state } = query;
      const [, , domain, name] = query.queryKey;
      const privateKey = privateQueries.some(([privateDomain, privateName]) => domain === privateDomain && name === privateName);
      // 字段不叫 key：前后端的屏蔽规则都会把名为 key 的值当作凭据。
      return {
        query: query.queryKey,
        status: state.status,
        fetch_status: state.fetchStatus,
        stale: query.isStale(),
        observers: query.getObserversCount(),
        updated_at: state.dataUpdatedAt === 0 ? null : new Date(state.dataUpdatedAt).toISOString(),
        error_at: state.errorUpdatedAt === 0 ? null : new Date(state.errorUpdatedAt).toISOString(),
        failure_count: state.fetchFailureCount,
        error: state.error === null ? null : { name: state.error.name, message: state.error.message, failure: failureOf(state.error) },
        ...(privateKey ? { data_omitted: "private", count: countOf(state.data) } : { data: boundedData(state.data) }),
      };
    }),
  };
}
