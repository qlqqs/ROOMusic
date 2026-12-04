import { EyeOff } from "lucide-react";
import { useState } from "react";
import { Button, TextArea } from "../../../shared/ui";
import styles from "./dismiss-form.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 确认都不匹配：理由必填（写给以后的自己与管家看），本地文件变了才会重新识别。 */
export function DismissForm({ busy, onConfirm, onCancel }: { busy: boolean; onConfirm: (reason: string) => void; onCancel: () => void }) {
  const m = useMessages(curationMessages);
  const [reason, setReason] = useState("");
  const [error, setError] = useState<string | null>(null);
  const submit = () => {
    const trimmed = reason.trim();
    if (trimmed === "") {
      setError(m.reasonRequired);
      return;
    }
    if ([...trimmed].length > 1000) {
      setError(m.reasonTooLong);
      return;
    }
    onConfirm(trimmed);
  };
  return (
    <section className={styles.panel} aria-labelledby="dismiss-title">
      <h3 id="dismiss-title" className={styles.panelTitle}>
        <EyeOff size={16} aria-hidden="true" /> {m.confirmNoneMatch}
      </h3>
      <TextArea
        label={m.noMatchReason}
        description={m.noMatchReasonDescription}
        value={reason}
        error={error}
        rows={3}
        onChange={(event) => {
          setReason(event.target.value);
          setError(null);
        }}
      />
      <div className={styles.panelActions}>
        <Button onClick={onCancel} disabled={busy}>
          {m.cancel}
        </Button>
        <Button variant="primary" busy={busy} onClick={submit}>
          {busy ? m.saving : m.confirmNoneMatch}
        </Button>
      </div>
    </section>
  );
}
