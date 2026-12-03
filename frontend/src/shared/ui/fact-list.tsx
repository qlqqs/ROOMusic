import type { ReactNode } from "react";
import styles from "./fact-list.module.css";

export type Fact = { label: string; value: ReactNode; key?: string };

/** 一组“名称：值”，用描述列表表达。plain 用在详情与说明里，ledger 用在成列的统计与账目里。 */
export function FactList({ items, variant = "plain" }: { items: readonly Fact[]; variant?: "plain" | "ledger" }) {
  return (
    <dl className={styles[variant]}>
      {items.map((item) => (
        <div key={item.key ?? item.label} className={styles.row}>
          <dt className={styles.label}>{item.label}</dt>
          <dd className={styles.value}>{item.value}</dd>
        </div>
      ))}
    </dl>
  );
}
