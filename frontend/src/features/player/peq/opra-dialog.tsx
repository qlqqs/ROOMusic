import { ChevronLeft } from "lucide-react";
import { useId, useState } from "react";
import { Button, DialogBody, DialogHeader, ModalDialog, QueryFailure, TextField } from "../../../shared/ui";
import { safeUrl } from "../../../shared/ui/media-text";
import opraLogo from "../../../assets/opra/opra-logo.png";
import type { PeqDocument } from "./document";
import { useOpraProduct, useOpraSearch } from "./hooks";
import styles from "./peq.module.css";
import { useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

const OPRA_REPOSITORY = "https://github.com/opra-project/OPRA";

/** OPRA 的署名：标识、一句简介与仓库链接（OPRA 的使用要求）。 */
function OpraAttribution() {
  const m = useMessages(playerMessages);
  return (
    <footer className={styles.attribution}>
      <img src={opraLogo} alt="OPRA" width={60} height={24} />
      <p>
        {m.opraAbout}<a href={OPRA_REPOSITORY} target="_blank" rel="noreferrer">GitHub</a>
      </p>
    </footer>
  );
}

function ProductEqs({ productId, onBack, onApply }: { productId: string; onBack: () => void; onApply: (peq: PeqDocument) => void }) {
  const m = useMessages(playerMessages);
  const product = useOpraProduct(productId);
  return (
    <div className={styles.panelBody}>
      <div className={styles.productHeader}>
        <Button variant="icon" icon={<ChevronLeft size={18} />} label={m.back} onClick={onBack} />
        {product.data === undefined ? null : <span className={styles.productName}>{product.data.product.vendor} {product.data.product.name}</span>}
      </div>
      {product.isError ? <QueryFailure query={product} /> : null}
      <ul className={styles.list}>
        {product.data?.eqs.map((eq) => {
          const link = safeUrl(eq.link);
          return (
          <li key={eq.eqId} className={styles.eq}>
            <div className={styles.eqText}>
              <strong className={styles.author}>{eq.author}</strong>
              {eq.details === "" ? null : <span className={styles.meta}>{eq.details}</span>}
              {link === null ? null : <a className={styles.meta} href={link} target="_blank" rel="noreferrer">{m.source}</a>}
            </div>
            <Button variant="primary" onClick={() => onApply(eq.peq)}>{m.apply}</Button>
          </li>
          );
        })}
      </ul>
    </div>
  );
}

function OpraBrowser({ onApply }: { onApply: (peq: PeqDocument) => void }) {
  const m = useMessages(playerMessages);
  const [query, setQuery] = useState("");
  const [productId, setProductId] = useState<string | null>(null);
  const search = useOpraSearch(query);
  if (productId !== null) return <ProductEqs productId={productId} onBack={() => setProductId(null)} onApply={onApply} />;
  return (
    <div className={styles.panelBody}>
      <TextField label={m.headphoneModel} type="search" value={query} autoComplete="off" onChange={(event) => setQuery(event.target.value)} />
      {search.isError ? <QueryFailure query={search} /> : null}
      {query.trim() !== "" && search.data?.length === 0 ? <p className={styles.meta}>{m.notFound}</p> : null}
      <ul className={styles.list}>
        {query.trim() === "" ? null : search.data?.map((product) => (
          <li key={product.productId}>
            <button type="button" className={styles.option} onClick={() => setProductId(product.productId)}>
              <span>{product.vendor} {product.name}</span>
              <span className={styles.meta}>{m.configCount(product.eqCount)}</span>
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** 耳机校正：搜索型号，选一条 OPRA 配置套用。 */
export function OpraDialog({ open, onApply, onClose }: { open: boolean; onApply: (peq: PeqDocument) => void; onClose: () => void }) {
  const m = useMessages(playerMessages);
  const titleId = useId();
  return (
    <ModalDialog open={open} titleId={titleId} size="md" onRequestClose={onClose} closeOnBackdrop>
      <DialogHeader titleId={titleId} title={m.headphoneCorrection} onClose={onClose} />
      <DialogBody>
        <OpraBrowser onApply={onApply} />
        <OpraAttribution />
      </DialogBody>
    </ModalDialog>
  );
}
