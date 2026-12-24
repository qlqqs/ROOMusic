import { useEffect, useRef, useState } from "react";
import { SettingsGroup } from "../../../shared/ui";
import type { SettingsDTO } from "../api/decoders";
import { effectiveModelOf } from "../hooks/use-steward-settings";
import { AgentSearch } from "./agent-search";
import type { CurationRows } from "./agent-settings";
import { ModelConnection } from "./model-connection";
import { ModelSetup } from "./model-setup";
import { ModelUses } from "./model-uses";
import { useModelProbe } from "./use-model-probe";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 模型标签页。显示哪一种由服务器上的设置决定，刷新后停在同一步：
 * 没有接口地址或接口类型时是连接（第一步），没有对话模型时是选模型（第二步），都有时是连接卡、模型用途与联网搜索。
 * 点“更换”回到第一步，可以取消。自动整理已启用而当前管理员还没配置好时，整理的几行单独成一组。
 */
export function AgentModel({ settings, curation }: { settings: SettingsDTO; curation?: CurationRows | undefined }) {
  const m = useMessages(stewardMessages);
  const probe = useModelProbe();
  const [replacing, setReplacing] = useState(false);
  const replaceButton = useRef<HTMLButtonElement>(null);
  const returning = useRef(false);
  const connected = settings.endpoint !== "" && (settings.overrides.protocol ?? settings.protocol) !== "";
  const ready = connected && effectiveModelOf(settings) !== "";
  const setup = replacing || !ready;

  useEffect(() => {
    // 从更换返回（取消或完成）时焦点回到“更换”。
    if (replacing) returning.current = true;
    else if (returning.current) {
      returning.current = false;
      replaceButton.current?.focus();
    }
  }, [replacing]);

  if (setup) {
    return (
      <>
        <ModelSetup
          settings={settings}
          probe={probe}
          step={replacing || !connected ? "connect" : "model"}
          replacing={replacing}
          replaceButton={replaceButton}
          onReplace={() => {
            probe.clearFailed();
            setReplacing(true);
          }}
          onDone={() => {
            probe.clearFailed();
            setReplacing(false);
          }}
        />
        {curation?.inUse === true ? <SettingsGroup title={m.modelUses}>{curation.rows}</SettingsGroup> : null}
      </>
    );
  }
  return (
    <>
      <ModelConnection
        settings={settings}
        probe={probe}
        replaceButton={replaceButton}
        onReplace={() => {
          probe.clearFailed();
          setReplacing(true);
        }}
      />
      <ModelUses settings={settings} probe={probe} curation={curation?.rows} />
      <AgentSearch settings={settings} />
    </>
  );
}
