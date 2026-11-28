import { useCachedCount } from "../../../shared/lib/use-cached-count";
import { useViewerScope } from "../../auth";
import type { ConflictPageDTO } from "../api/decoders";
import { curationKeys } from "../query-keys";

const totalOf = (page: ConflictPageDTO) => page.summary.total;

/** 侧栏“外部匹配”旁的数字：有冲突的专辑数（冲突列表任一页的 summary，不随类别与分页变化）；本会话没有读过时为 null。 */
export function useCachedConflictCount(): number | null {
  const { generation } = useViewerScope();
  return useCachedCount(curationKeys.conflicts(generation), totalOf);
}
