import { useNavigate } from "@tanstack/react-router";
import { FileDigit, MoreHorizontal, Puzzle, Upload } from "lucide-react";
import { useRef, useState, type ChangeEvent } from "react";
import { failureOf } from "../../../shared/api";
import { Button, ConfirmDialog, EmptyState, FactList, FailureNotice, MenuButton, QueryContent, SettingRow, SettingsGroup, Skeleton, StatusTag, Switch, useMutationToast, useTooltip, VisuallyHidden, type MenuAction } from "../../../shared/ui";
import type { CurationSourceDTO } from "../api/decoders";
import type { InstalledPluginDTO, PluginPreviewDTO } from "../api/plugins";
import { capabilitiesText, sourceInactiveText, writesOwnChanges } from "../curation-text";
import { useCurationSettings, useCurationSources, useSetCurationSource, useSetCurationSourceKey } from "../hooks/use-curation";
import { useDeletePlugin, useInstallPlugin, usePlugins, usePreviewPlugin } from "../hooks/use-plugins";
import { sourcesGroupNote, useProviderRevert } from "./provider-revert";
import { keyLabel, SourceKeyRow } from "./source-key-row";
import sectionStyles from "./curation-sections.module.css";
import styles from "./plugins-section.module.css";

const disabledText: Record<NonNullable<InstalledPluginDTO["disabled_reason"]>, string> = {
  invalid_manifest: "清单无效，已停用。请重新上传。",
  hash_changed: "插件文件已被修改，已停用。请重新上传并确认后再使用。",
};

type FileIDs = NonNullable<InstalledPluginDTO["manifest"]["file_ids"]>;

/** 声明的文件标签写法：“plID（m4a）、XYZ（flac、ogg）”。 */
function fileIDsText(ids: FileIDs): string {
  return ids.map(({ key, formats }) => `${key}（${formats.join("、")}）`).join("、");
}

/** 插件认识的文件标签：图标加键名，说法在悬停提示与读屏名里。 */
function FileIDsLine({ ids }: { ids: FileIDs }) {
  const tip = useTooltip(`读取文件中的 ${fileIDsText(ids)}，并优先按此编号匹配专辑。`);
  return (
    <span className={`${styles.line} ${styles.fileIds}`} {...tip.triggerProps} tabIndex={0}>
      <FileDigit size={13} aria-hidden="true" />
      <VisuallyHidden>文件编号：</VisuallyHidden>
      {ids.map(({ key }) => key).join("、")}
      {tip.tooltip}
    </span>
  );
}

/**
 * 一个插件的说明：版本、作者与它提供什么；它认识的文件标签；它会访问的地址；不能用的原因另起一行（停用原因、源自己的原因，关着不写）；最近一次搜索丢掉的结果。
 * 清单无效时版本与作者是占位，不显示。
 */
function PluginDescription({ plugin, source }: { plugin: InstalledPluginDTO; source: CurationSourceDTO | undefined }) {
  const invalid = plugin.disabled_reason === "invalid_manifest";
  const facts = invalid ? [] : [plugin.manifest.version, plugin.manifest.author === "" ? null : plugin.manifest.author, capabilitiesText(plugin)];
  const upstreams = source?.upstreams ?? [];
  const reason = plugin.disabled_reason !== undefined ? disabledText[plugin.disabled_reason] : source === undefined || source.inactive_reason === "source_disabled" ? null : sourceInactiveText(source.inactive_reason);
  return (
    <>
      {facts.length === 0 ? null : <span className={styles.line}>{facts.filter((part) => part !== null).join(" · ")}</span>}
      {invalid || plugin.manifest.file_ids === undefined ? null : <FileIDsLine ids={plugin.manifest.file_ids} />}
      {upstreams.length === 0 ? null : <span className={`${styles.line} ${styles.address}`}>访问 {upstreams.join("、")}</span>}
      {reason === null ? null : <span className={sectionStyles.reason}>{reason}</span>}
      {plugin.dropped_items === undefined ? null : (
        <span className={styles.line}>
          最近一次搜索丢弃 {plugin.dropped_items.count} 条格式无效的结果（{plugin.dropped_items.first_reason}）
        </span>
      )}
    </>
  );
}

/**
 * 插件（管理员，M8，ADR 0007；设置 › 插件）：一个插件的事都在这里做完。上传 zip 包 → 看清它会提供什么、访问哪些地址、要哪些密钥 → 确认安装；
 * 装好的插件默认不启用，每行的开关即改即存（插件就是一个外部源，开关与密钥走外部源的接口），开着时下面列它的密钥；
 * 行尾菜单查看、撤销来自它的自动修改，最后是删除。被停用的插件（文件改动过、清单无效）开关打不开，要重新上传确认。
 * 插件在沙箱里运行，只能访问它声明的地址。来源先后仍在曲库 › 外部来源，与内置来源一起排。
 */
export function PluginsSection({ refresh }: { refresh: () => void }) {
  const plugins = usePlugins();
  const sources = useCurationSources();
  const settings = useCurationSettings();
  const setSource = useSetCurationSource();
  const setKey = useSetCurationSourceKey();
  const revert = useProviderRevert(refresh);
  const navigate = useNavigate();
  const preview = usePreviewPlugin();
  const previewFailure = failureOf(preview.error);
  useMutationToast(preview, {
    failure: {
      title: "插件未通过检查",
      messages:
        previewFailure?.kind === "http"
          ? {
              invalid_plugin: `${previewFailure.message.replace(/。$/, "")}。插件包应为只包含 manifest.json 和 plugin.wasm 的 zip 文件。`,
              invalid_manifest: `${previewFailure.message.replace(/。$/, "")}。请联系插件作者更新插件。`,
            }
          : {},
    },
  });
  const remove = useDeletePlugin();
  const fileInput = useRef<HTMLInputElement>(null);
  const [deleting, setDeleting] = useState<InstalledPluginDTO | null>(null);
  const note = sourcesGroupNote(settings.data, "插件");

  function choose(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (file !== undefined) preview.mutate(file);
  }

  function row(plugin: InstalledPluginDTO) {
    const source = sources.data?.items.find(({ id }) => id === `plugin:${plugin.manifest.id}`);
    const name = plugin.manifest.name;
    const checked = source === undefined ? false : setSource.isPending && setSource.variables.id === source.id ? setSource.variables.enabled : source.enabled;
    const actions: MenuAction[] = [];
    if (source !== undefined && writesOwnChanges(plugin)) {
      actions.push(
        { id: "view", label: `查看来自 ${name} 的修改`, onSelect: () => void navigate({ to: "/settings/operations", search: { provider: source.id } }) },
        { id: "revert", label: `撤销来自 ${name} 的全部自动修改`, danger: true, onSelect: () => revert.ask(source) },
      );
    }
    actions.push({ id: "delete", label: `删除 ${name}`, danger: true, onSelect: () => setDeleting(plugin) });
    return (
      <div key={plugin.manifest.id} className={sectionStyles.sourceCell}>
        <SettingRow label={name} description={<PluginDescription plugin={plugin} source={source} />}>
          {({ controlId, descriptionId }) => (
            <span className={styles.rowEnd}>
              {plugin.disabled_reason !== undefined ? <StatusTag>需要重新确认</StatusTag> : null}
              {source === undefined ? null : (
                <Switch
                  id={controlId}
                  aria-describedby={descriptionId}
                  checked={checked}
                  disabled={setSource.isPending || (plugin.disabled_reason !== undefined && !checked)}
                  onChange={(enabled) => setSource.mutate({ id: source.id, enabled })}
                />
              )}
              <MenuButton label={`${name} 的更多操作`} iconOnly icon={<MoreHorizontal size={18} />} actions={actions} />
            </span>
          )}
        </SettingRow>
        {source !== undefined && checked
          ? source.keys?.map((sourceKey) => (
              <SourceKeyRow
                key={sourceKey.name}
                source={source}
                sourceKey={sourceKey}
                busy={setKey.isPending && setKey.variables.id === source.id && setKey.variables.name === sourceKey.name}
                onSave={(key, done) => setKey.mutate({ id: source.id, name: sourceKey.name, key }, { onSuccess: done })}
              />
            ))
          : null}
      </div>
    );
  }

  const upload = (
    <Button icon={<Upload size={16} />} busy={preview.isPending} onClick={() => fileInput.current?.click()}>
      上传插件
    </Button>
  );
  return (
    <SettingsGroup
      title="已安装"
      action={
        <>
          <input ref={fileInput} type="file" accept=".zip,application/zip" className={styles.file} tabIndex={-1} aria-hidden="true" onChange={choose} />
          {/* 有插件（或读取失败）时入口在标题右侧；还没有插件时在空状态里；加载中不放，免得读完后跳位置。 */}
          {plugins.isError || (plugins.data?.length ?? 0) > 0 ? upload : null}
        </>
      }
      footer={
        <>
          {setSource.isError ? <FailureNotice error={setSource.error} context="write" title="无法更改插件状态" /> : null}
          {setKey.isError ? <FailureNotice error={setKey.error} context="write" title={`无法${setKey.variables.key === null ? "清除" : "保存"}${keyLabel(setKey.variables.id, setKey.variables.name)}`} /> : null}
          {revert.result}
        </>
      }
    >
      <QueryContent query={plugins} loading={<Skeleton label="正在加载插件…" lines={2} />}>
        {(items) =>
          items.length === 0 ? (
            <EmptyState compact icon={<Puzzle />} title="还没有安装插件" action={upload}>
              数据来源插件可提供曲目搜索、封面、歌词和艺人信息。插件在沙箱中运行，只能访问其声明的地址。
            </EmptyState>
          ) : (
            <>
              {note === null ? null : <p className={sectionStyles.groupNote}>{note}</p>}
              <div className={styles.list} data-settings-flush="">
                {items.map(row)}
              </div>
            </>
          )
        }
      </QueryContent>
      {preview.data === undefined ? null : <InstallDialog key={preview.data.data.preview_token} preview={preview.data.data} onClose={() => preview.reset()} />}
      <ConfirmDialog
        open={deleting !== null}
        title={`删除插件“${deleting?.manifest.name ?? ""}”？`}
        confirmLabel="删除"
        pending={remove.isPending}
        error={remove.isError ? <FailureNotice error={remove.error} context="write" title="无法删除插件" /> : undefined}
        onCancel={() => {
          setDeleting(null);
          remove.reset();
        }}
        onConfirm={() => {
          if (deleting !== null) remove.mutate(deleting.manifest.id, { onSuccess: () => setDeleting(null) });
        }}
      >
        <p>插件将被停用并删除。{deleting !== null && writesOwnChanges(deleting) ? "插件已补全的信息不会自动移除。如需移除，请先在插件菜单中撤销来自它的全部自动修改。" : null}</p>
      </ConfirmDialog>
      {revert.dialog}
    </SettingsGroup>
  );
}

function InstallDialog({ preview, onClose }: { preview: PluginPreviewDTO; onClose: () => void }) {
  const install = useInstallPlugin();
  const { manifest } = preview;
  return (
    <ConfirmDialog
      open
      title={`安装插件“${manifest.name}”？`}
      confirmLabel="安装"
      pending={install.isPending}
      error={install.isError ? <FailureNotice error={install.error} context="write" /> : undefined}
      onCancel={onClose}
      onConfirm={() => install.mutate(preview.preview_token, { onSuccess: onClose })}
    >
      <FactList
        items={[
          { label: "作者与版本", value: `${manifest.author === "" ? "未署名" : manifest.author} · ${manifest.version}` },
          { label: "提供", value: capabilitiesText(preview) },
          ...(manifest.file_ids === undefined ? [] : [{ label: "读取的文件标签", value: `${fileIDsText(manifest.file_ids)}。安装后，会在后台重新读取这些格式的文件。` }]),
          {
            label: "会访问",
            value:
              manifest.upstreams.length === 0 ? (
                "不访问任何地址"
              ) : (
                <ul className={styles.addresses}>
                  {manifest.upstreams.map((upstream) => (
                    <li key={upstream.id} className={styles.address}>
                      {upstream.base_url}
                    </li>
                  ))}
                </ul>
              ),
          },
          { label: "需要的密钥", value: manifest.keys.length === 0 ? "不需要" : manifest.keys.map((key) => (key.optional === true ? `${key.name}（可选）` : key.name)).join("、") },
          { label: "文件指纹", value: <span className={styles.address}>{preview.sha256.slice(0, 12)}</span> },
        ]}
      />
      <p className={styles.note}>插件由第三方编写。安装后默认停用，在插件列表中启用后才会使用。密钥由服务器附加到请求中，插件无法读取。</p>
    </ConfirmDialog>
  );
}
