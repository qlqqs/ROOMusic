import { ArrowLeft } from "lucide-react";
import type { MusicBrainzNameDTO } from "../../catalog";
import { Button, FailureNotice } from "../../../shared/ui";
import { useAdoptMusicBrainzNames } from "../hooks/use-match-decisions";
import styles from "./adopt-names-button.module.css";
import { messagesFor } from "../../../shared/i18n";
import { curationMessages } from "../messages";

const failureMessages = { get revision_conflict() { return messagesFor(curationMessages).adoptRevisionConflict; }, get item_stale() { return messagesFor(curationMessages).adoptItemStale; } } as const;

/**
 * 取值来历一行里的“采用外部写法”（管理员）：一项走单条采用，多项（曲目层合成的一行）整组采用，写入同一批，可在修改记录里整批撤销。
 * 只有图标，label 是读屏名与悬停提示；成功后页面刷新，这一行随之消失或换边；失败就近提示。
 */
export function AdoptNamesButton({ releaseId, names, label, refresh }: { releaseId: string; names: readonly MusicBrainzNameDTO[]; label: string; refresh: () => void }) {
  const adopt = useAdoptMusicBrainzNames(releaseId, refresh);
  return (
    <span className={styles.wrap}>
      <Button
        variant="icon"
        size="sm"
        icon={<ArrowLeft size={16} />}
        label={label}
        busy={adopt.isPending}
        disabled={adopt.isSuccess}
        onClick={() => adopt.mutate(names.map((name) => ({ targetId: name.target_id, field: name.field, basisOperationId: name.basis_operation_id, revision: name.revision })))}
      />
      {/* 按钮在一列很窄的格子里：失败提示浮在按钮下方，不撑开对照表。 */}
      {adopt.isError ? (
        <span className={styles.failure}>
          <FailureNotice error={adopt.error} context="write" messages={failureMessages} />
        </span>
      ) : null}
    </span>
  );
}
