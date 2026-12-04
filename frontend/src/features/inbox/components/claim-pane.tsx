import { failureOf, isHttpFailure } from "../../../shared/api";
import { Notice, QueryContent, Skeleton } from "../../../shared/ui";
import { ClaimDetail, useClaim, type ReleaseCommands } from "../../governance";

/**
 * 待认领的旧发行：重新扫描后不见了，你在它上面做过的修改留在原处。列出这些修改，推荐可能接替它的新发行（也可以搜索），预览后转过去。
 * 刚在这里认领完、旧发行不再需要认领时不再重复警告（顶部的结果提示已经说明）。
 */
export function ClaimPane({ releaseId, targetId, done, commands, onSelectTarget }: { releaseId: string; targetId: string | undefined; done: boolean; commands: ReleaseCommands; onSelectTarget: (target: string) => void }) {
  const claim = useClaim(releaseId);
  if (claim.status === "error" && isHttpFailure(failureOf(claim.error), 404, "not_found")) {
    return done ? null : <Notice tone="warning">此发行已无需认领。</Notice>;
  }
  return (
    <QueryContent query={claim} loading={<Skeleton label="正在加载此发行保留的修改…" lines={6} />}>
      {(data) => <ClaimDetail detail={data} targetId={targetId} onSelectTarget={onSelectTarget} commands={commands} />}
    </QueryContent>
  );
}
