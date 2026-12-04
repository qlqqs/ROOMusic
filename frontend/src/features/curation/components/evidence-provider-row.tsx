import { BookOpenCheck, Globe, MoreHorizontal } from "lucide-react";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { MenuButton, SettingRow } from "../../../shared/ui";
import { sourceName } from "../../governance";
import { useEvidenceCount } from "../hooks/use-curation";
import { useScopeRevert } from "../hooks/use-scope-revert";
import { IconCount, IconCounts } from "./icon-counts";
import { ScopeRevertDialog, ScopeRevertResult, type ScopeRevertTarget } from "./scope-revert-dialog";
import styles from "./curation-sections.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

// 模型依据库内写法或带引用的网页写入的修改（整理链 E）单独列出：它们没有外部源的结构佐证，最值得回头看一眼。
const PROVIDERS = [
  { id: "library_evidence", icon: <BookOpenCheck size={16} aria-hidden="true" /> },
  { id: "web_search", icon: <Globe size={16} aria-hidden="true" /> },
] as const;

/**
 * “依据库内或网页写入”一行：两种来源各写条数（操作记录按来源筛选的总数，含撤销记录），
 * 行尾菜单查看各自的改动或整批撤销（分段撤销，同外部源那一块）。
 */
export function EvidenceProviderRow({ refresh }: { refresh: () => void }) {
  const m = useMessages(curationMessages);
  const navigate = useNavigate();
  const revert = useScopeRevert(refresh);
  const [target, setTarget] = useState<ScopeRevertTarget | null>(null);
  const counts = { library_evidence: useEvidenceCount("library_evidence"), web_search: useEvidenceCount("web_search") };

  const actions = PROVIDERS.flatMap((provider) => {
    const name = sourceName(provider.id);
    return [
      { id: `view-${provider.id}`, label: m.viewChangesBasedOn(name), onSelect: () => void navigate({ to: "/settings/operations", search: { provider: provider.id } }) },
      {
        id: `revert-${provider.id}`,
        label: m.revertAllBasedOn(name),
        danger: true,
        onSelect: () => {
          revert.reset();
          setTarget({ scope: { kind: "provider", provider: provider.id }, name, sourceEnabled: true, total: counts[provider.id].data ?? null });
        },
      },
    ];
  });

  return (
    <>
      <SettingRow label={m.evidenceWrites} description={m.evidenceWritesDescription} plainLabel>
        <span className={styles.footerRow}>
          <IconCounts>
            {PROVIDERS.map((provider) => {
              const count = counts[provider.id].data;
              const name = sourceName(provider.id);
              return count === undefined ? (
                <span key={provider.id} className={styles.iconCount} data-zero="" title={name} role="img" aria-label={m.loadingNamed(name)}>
                  {provider.icon}
                  <span aria-hidden="true">…</span>
                </span>
              ) : (
                <IconCount key={provider.id} icon={provider.icon} label={name} count={count} unit={m.countUnit} />
              );
            })}
          </IconCounts>
          <MenuButton label={m.evidenceWritesMore} iconOnly icon={<MoreHorizontal size={18} />} actions={actions} />
        </span>
      </SettingRow>
      <ScopeRevertResult state={revert.state} />
      <ScopeRevertDialog
        target={target}
        state={revert.state}
        onConfirm={() => {
          if (target !== null) revert.start(target.scope);
        }}
        onResume={revert.resume}
        onCancel={() => {
          setTarget(null);
          if (revert.state.phase !== "running") revert.reset();
        }}
      />
    </>
  );
}
