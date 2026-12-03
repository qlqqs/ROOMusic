import { useState } from "react";
import { fetchOperations } from "../../governance/api/endpoints";
import type { CurationSettingsDTO, CurationSourceDTO } from "../api/decoders";
import { useScopeRevert } from "../hooks/use-scope-revert";
import { ScopeRevertDialog, ScopeRevertResult, type ScopeRevertTarget } from "./scope-revert-dialog";

/** 分组层面的说明：总开关关着、打开它的管理员不可用或已暂停时，这一组的源都不会被后台使用；noun 是这一组的叫法（外部源、插件）。 */
export function sourcesGroupNote(settings: CurationSettingsDTO | undefined, noun: string): string | null {
  if (settings === undefined) return null;
  if (!settings.enabled) return `自动整理未启用，后台不会使用任何${noun}。`;
  if (settings.inactive_reason === "enabler_unavailable") return `启用自动整理的管理员已不可用，后台不会使用任何${noun}。`;
  if (settings.paused) return `自动整理已暂停，后台暂时不会使用${noun}。`;
  return null;
}

/**
 * 按来源撤销（外部源与插件共用）：ask 先打开确认框，再去读来自它的自动修改条数（只用来说明影响范围，读不到时写“全部”）；
 * dialog 是确认框，result 是就近显示的结果，由调用方放在卡片里。
 */
export function useProviderRevert(refresh: () => void) {
  const revert = useScopeRevert(refresh);
  const [target, setTarget] = useState<ScopeRevertTarget | null>(null);

  const ask = (source: Pick<CurationSourceDTO, "id" | "name" | "enabled">) => {
    revert.reset();
    const base = { scope: { kind: "provider" as const, provider: source.id }, name: source.name, sourceEnabled: source.enabled };
    setTarget({ ...base, total: null });
    void fetchOperations({ page: 1, pageSize: 1, provider: source.id })
      .then((response) => setTarget((current) => (current !== null && current.scope.kind === "provider" && current.scope.provider === source.id ? { ...base, total: response.data.pagination.total } : current)))
      .catch(() => undefined);
  };

  const dialog = (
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
  );

  return { ask, dialog, result: <ScopeRevertResult state={revert.state} /> };
}
