import { failureOf, isHttpFailure } from "../../../shared/api";
import { Notice, QueryContent, Skeleton } from "../../../shared/ui";
import { ClaimDetail, type ReleaseCommands, useClaim } from "../../governance";
import { useMessages } from "../../../shared/i18n";
import { inboxMessages } from "../messages";

/**
 * 待认领的旧发行：重新扫描后不见了，你在它上面做过的修改留在原处。列出这些修改，推荐可能接替它的新发行（也可以搜索），预览后转过去。
 * 刚在这里认领完、旧发行不再需要认领时不再重复警告（顶部的结果提示已经说明）。
 */
export function ClaimPane({ releaseId, targetId, done, commands, onSelectTarget }: { releaseId: string; targetId: string | undefined; done: boolean; commands: ReleaseCommands; onSelectTarget: (target: string) => void }) {
  const m = useMessages(inboxMessages);
  const claim = useClaim(releaseId);
  if (claim.status === "error" && isHttpFailure(failureOf(claim.error), 404, "not_found")) {
    return done ? null : <Notice tone="warning">{m.noClaimNeeded}</Notice>;
  }
  return (
    <QueryContent query={claim} loading={<Skeleton label={m.loadingClaim} lines={6} />}>
      {(data) => <ClaimDetail detail={data} targetId={targetId} onSelectTarget={onSelectTarget} commands={commands} />}
    </QueryContent>
  );
}
