import { useId, useState } from "react";
import { failureOf } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog } from "../../../shared/ui";
import type { PeqDocument } from "./document";
import { usePeqImport, usePeqResponse } from "./hooks";
import { PeqCurve } from "./peq-curve";
import styles from "./peq.module.css";
import { useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

function Preview({ peq }: { peq: PeqDocument }) {
  const response = usePeqResponse(peq);
  return <PeqCurve curves={response.data ?? []} />;
}

/** 粘贴导入：AutoEq / Equalizer APO 的文本，预览曲线后应用。 */
export function PeqImportDialog({ open, onApply, onClose }: { open: boolean; onApply: (peq: PeqDocument) => void; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const titleId = useId();
  const textId = useId();
  const [text, setText] = useState("");
  const parsed = usePeqImport(text);
  const failure = parsed.isError ? failureOf(parsed.error) : null;
  const empty = failure?.kind === "http" && failure.code === "peq_import_empty";
  const result = text.trim() === "" ? undefined : parsed.data;
  return (
    <ModalDialog open={open} titleId={titleId} size="md" onRequestClose={onClose}>
      <DialogHeader titleId={titleId} title={m.pasteImport} onClose={onClose} />
      <DialogBody>
          <label htmlFor={textId} className={styles.label}>{m.parameters}</label>
          <textarea id={textId} className={styles.textarea} rows={8} spellCheck={false} placeholder={"Preamp: -6.2 dB\nFilter 1: ON PK Fc 105 Hz Gain 6.5 dB Q 0.70"} value={text} onChange={(event) => setText(event.target.value)} />
          {text.trim() !== "" && empty ? <p className={styles.meta}>{m.noFilters}</p> : null}
          {parsed.isError && !empty ? <FailureNotice error={parsed.error} /> : null}
          {result === undefined ? null : (
            <>
              <Preview peq={result.peq} />
              <p className={styles.meta}>
                {m.importSummary(result.peq.bands.length, result.unrecognizedLines.length)}
              </p>
            </>
          )}
      </DialogBody>
      <DialogFooter>
        <Button variant="primary" disabled={result === undefined} onClick={() => result !== undefined && onApply(result.peq)}>{m.applyImport}</Button>
      </DialogFooter>
    </ModalDialog>
  );
}
