import { messagesFor } from "../../../shared/i18n";
import type { BackupSource } from "../api/decoders";
import { systemMessages } from "../messages";

export const backupSourceLabels: Record<BackupSource, string> = {
  get scheduled() { return messagesFor(systemMessages).sourceScheduled; },
  get manual() { return messagesFor(systemMessages).sourceManual; },
  get pre_migration() { return messagesFor(systemMessages).sourcePreMigration; },
  get pre_restore() { return messagesFor(systemMessages).sourcePreRestore; },
  get pre_redo() { return messagesFor(systemMessages).sourcePreRedo; },
  get uploaded() { return messagesFor(systemMessages).sourceUploaded; },
};
