import { EyeOff } from "lucide-react";
import { useState } from "react";
import { Button, TextArea } from "../../../shared/ui";
import styles from "./dismiss-form.module.css";

/** 确认都不匹配：理由必填（写给以后的自己与管家看），本地文件变了才会重新识别。 */
export function DismissForm({ busy, onConfirm, onCancel }: { busy: boolean; onConfirm: (reason: string) => void; onCancel: () => void }) {
  const [reason, setReason] = useState("");
  const [error, setError] = useState<string | null>(null);
  const submit = () => {
    const trimmed = reason.trim();
    if (trimmed === "") {
      setError("请填写不匹配的原因。");
      return;
    }
    if ([...trimmed].length > 1000) {
      setError("原因最多 1000 字。");
      return;
    }
    onConfirm(trimmed);
  };
  return (
    <section className={styles.panel} aria-labelledby="dismiss-title">
      <h3 id="dismiss-title" className={styles.panelTitle}>
        <EyeOff size={16} aria-hidden="true" /> 确认都不匹配
      </h3>
      <TextArea
        label="不匹配的原因"
        description="例如“本地是自制合集，外部没有对应发行”。确认后所有来源都不再列为待处理，本地文件发生变化时才会重新识别。"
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
          取消
        </Button>
        <Button variant="primary" busy={busy} onClick={submit}>
          {busy ? "正在保存…" : "确认都不匹配"}
        </Button>
      </div>
    </section>
  );
}
