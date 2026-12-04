import { Globe, MoreHorizontal } from "lucide-react";
import { Link, useNavigate } from "@tanstack/react-router";
import { Fragment } from "react";
import { FailureNotice, MenuButton, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch } from "../../../shared/ui";
import type { CurationSettingsDTO, CurationSourceDTO } from "../api/decoders";
import { capabilitiesText, isPluginSource, sourceInactiveText, writesOwnChanges } from "../curation-text";
import { useCurationSources, useSetCurationSource, useSetCurationSourceKey } from "../hooks/use-curation";
import { sourcesGroupNote, useProviderRevert } from "./provider-revert";
import { keyLabel, SourceKeyRow } from "./source-key-row";
import { requirementsMissing } from "./source-requirements";
import styles from "./curation-sections.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

const requirementNames: Record<NonNullable<CurationSourceDTO["requirements"]>[number]["kind"], string> = { get model() { return messagesFor(curationMessages).reqModel; }, get search() { return messagesFor(curationMessages).reqSearch; } };

/**
 * 一个源的说明：第一行写它提供什么；这一行自己不能用的原因另起一行、用提示色。
 * 关掉的源不写原因（开关已经说明）；依赖没配好（网络搜索要对话模型与搜索来源）时写缺什么并链接到管家设置，不再另写同义的原因。
 */
function SourceDescription({ source }: { source: CurationSourceDTO }) {
  const m = useMessages(curationMessages);
  const missing = (source.requirements ?? []).filter((requirement) => !requirement.ready).map((requirement) => requirementNames[requirement.kind]);
  const reason = source.inactive_reason === "source_disabled" || (missing.length > 0 && source.inactive_reason === "search_unconfigured") ? null : sourceInactiveText(source.inactive_reason);
  return (
    <>
      {capabilitiesText(source)}
      {reason === null ? null : <span className={styles.reason}>{reason}</span>}
      {missing.length === 0 ? null : (
        <span className={styles.reason}>
          {m.needsAgentSetup(missing.join(m.reqJoin))}<Link to="/settings/agent">{m.goToSettings}</Link>
        </span>
      )}
    </>
  );
}

/**
 * “外部源”卡片：内置的每个源一格（插件在设置 › 插件里管，见 PluginsSection）（卡片够宽时两列），说明写它提供什么，开关即改即存；各行自己不能用的原因另起一行（总开关等共同原因写在分组层面）。
 * 行尾菜单：查看来自这个源的自动修改（操作记录按来源筛选）、撤销来自它的全部自动修改（分段撤销，见 ScopeRevertDialog）；
 * 只用来识别、自己不写入的源（AcoustID）没有这个菜单。需要密钥的源开着时，下面每把密钥一行（AcoustID 在发布镜像里只有用户密钥，没有内置应用密钥的构建另有应用密钥），没填时收成“未填写 · 填写”。
 */
export function CurationSourcesSection({ settings, refresh }: { settings: CurationSettingsDTO | undefined; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const sources = useCurationSources();
  const setSource = useSetCurationSource();
  const setKey = useSetCurationSourceKey();
  const revert = useProviderRevert(refresh);
  const navigate = useNavigate();
  const note = sourcesGroupNote(settings, "sources");

  return (
    <SettingsGroup
      title={m.externalSources}
      footer={
        <>
          {setSource.isError ? <FailureNotice error={setSource.error} context="write" title={m.changeSourceFailed} /> : null}
          {setKey.isError ? <FailureNotice error={setKey.error} context="write" title={m.saveKeyFailed(setKey.variables.key === null, keyLabel(setKey.variables.id, setKey.variables.name))} /> : null}
          {revert.result}
        </>
      }
    >
      {note === null ? null : <p className={styles.groupNote}>{note}</p>}
      <QueryContent query={sources} loading={<Skeleton label={m.loadingSources} lines={3} />}>
        {(data) => (
          <div className={styles.sourceGrid} data-settings-flush="">
            {data.items.filter((source) => !isPluginSource(source)).map((source) => {
              const checked = setSource.isPending && setSource.variables.id === source.id ? setSource.variables.enabled : source.enabled;
              const actions = [
                {
                  id: "view",
                  label: m.viewChangesFrom(source.name),
                  onSelect: () => void navigate({ to: "/settings/operations", search: { provider: source.id } }),
                },
                { id: "revert", label: m.revertAllFrom(source.name), danger: true, onSelect: () => revert.ask(source) },
              ];
              const keys = checked ? (source.keys ?? []) : [];
              return (
                <Fragment key={source.id}>
                  <div className={styles.sourceCell}>
                    <SettingRow
                      label={
                        source.id === "web_search" ? (
                          <span className={styles.iconLabel}>
                            <Globe size={16} aria-hidden="true" />
                            {source.name}
                          </span>
                        ) : (
                          source.name
                        )
                      }
                      description={<SourceDescription source={source} />}
                    >
                      {({ controlId, descriptionId }) => (
                        <span className={styles.footerRow}>
                          <Switch
                            id={controlId}
                            aria-describedby={descriptionId}
                            checked={checked}
                            disabled={setSource.isPending || (requirementsMissing(source) && !checked)}
                            onChange={(enabled) => setSource.mutate({ id: source.id, enabled })}
                          />
                          {writesOwnChanges(source) ? (
                            <MenuButton label={m.moreActionsFor(source.name)} iconOnly icon={<MoreHorizontal size={18} />} actions={actions} />
                          ) : (
                            <span className={styles.menuSpacer} aria-hidden="true" />
                          )}
                        </span>
                      )}
                    </SettingRow>
                  </div>
                  {/* 密钥区单独占网格的一整行，紧跟在所属来源后面，不把同一行的另一格拉高。 */}
                  {keys.length === 0 ? null : (
                    <div className={styles.sourceKeys}>
                      {keys.map((sourceKey) => (
                        <SourceKeyRow
                          key={sourceKey.name}
                          source={source}
                          sourceKey={sourceKey}
                          busy={setKey.isPending && setKey.variables.id === source.id && setKey.variables.name === sourceKey.name}
                          onSave={(key, done) => setKey.mutate({ id: source.id, name: sourceKey.name, key }, { onSuccess: done })}
                        />
                      ))}
                    </div>
                  )}
                </Fragment>
              );
            })}
          </div>
        )}
      </QueryContent>
      {revert.dialog}
    </SettingsGroup>
  );
}
