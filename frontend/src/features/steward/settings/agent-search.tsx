import { useId, useRef, useState, type FormEvent } from "react";
import { Button, Notice, SecretField, SettingRow, SettingsGroup, StatusTag, useMutationToast } from "../../../shared/ui";
import { effectiveNativeSearch, type NativeSearchSupport, type SearchSource, type SettingsDTO } from "../api/decoders";
import { useProbePending, useSaveSearchSettings, useTestSearch, useUpdateSettings } from "../hooks/use-agent-settings";
import { searchFailureMessages, searchTestFailureText } from "./settings-messages";
import styles from "./settings.module.css";

/** “模型自带”这一项的说明：可以选时说明用法，不能选时说明原因与去哪里改。 */
function nativeDescription(native: NativeSearchSupport, probed: boolean): string {
  if (native === "supported") return "使用模型接口自带的搜索，无需额外配置；服务商可能按搜索次数收费。";
  if (native === "unsupported") return "检测结果显示此模型不支持。如果确定支持，可以在上方检测结果的“自带搜索”中修改。";
  return probed ? "检测未能确认此模型支持。如果确定支持，可以在上方检测结果的“自带搜索”中修改。" : "需要先确认模型支持：请在上方“模型”中点击“检测”。";
}

/**
 * 联网搜索（C8）：来源（不用、SearXNG、Tavily、模型自带），SearXNG 的地址或 Tavily 的密钥，保存与“测试搜索”。
 * “模型自带”只在生效的自带搜索结论是“支持”时可选（检测结果里的“自带搜索”一行可以手动改写）。
 * Tavily 密钥与模型密钥一样只在这个组件的 state 里，提交时放进 ref，不进 mutation 的 variables；已存的只显示末四位。
 * 测试搜索按已保存的设置请求一次，所以有没保存的改动时先停用。
 */
export function AgentSearch({ settings }: { settings: SettingsDTO }) {
  const secret = useRef<string | null>(null);
  const save = useSaveSearchSettings(secret);
  const clear = useUpdateSettings();
  const test = useTestSearch();
  // 保存、清除与测试的结果弹在顶部。
  useMutationToast(save, { failure: { title: "无法保存联网搜索设置", messages: searchFailureMessages } });
  useMutationToast(clear, { failure: { title: "无法清除密钥", messages: searchFailureMessages } });
  useMutationToast(test, {
    key: "search-test",
    success: (result) =>
      result.data.ok
        ? { tone: "success", title: "搜索可用", message: `本次搜索到 ${result.data.result_count.toLocaleString("zh-CN")} 条结果。` }
        : { tone: "error", title: "搜索失败", message: searchTestFailureText(result.data.code) },
    failure: { title: "无法测试搜索", messages: searchFailureMessages },
  });
  const probing = useProbePending();
  const formId = useId();
  const radioName = useId();
  const [source, setSource] = useState<SearchSource>(settings.search_source);
  const [url, setUrl] = useState(settings.searxng_url);
  const [key, setKey] = useState("");
  const [replacingKey, setReplacingKey] = useState(false);

  const native = effectiveNativeSearch(settings);
  const keyInput = !settings.search_key_saved || settings.search_key_needs_reentry || replacingKey;
  const typedKey = keyInput ? key.trim() : "";
  const keyUsable = typedKey !== "" || (settings.search_key_saved && !settings.search_key_needs_reentry);
  const changed = source !== settings.search_source || (source === "searxng" && url.trim() !== settings.searxng_url) || (source === "tavily" && typedKey !== "");
  const complete = source === "searxng" ? url.trim() !== "" : source === "tavily" ? keyUsable : source === "native" ? native === "supported" : true;
  const busy = save.isPending || clear.isPending || probing;
  const testable = !changed && (settings.search_source === "searxng" || settings.search_source === "tavily");

  // 草稿变了，上一次测试的结果就不再对应现在看到的设置。
  const edit = (apply: () => void) => {
    test.reset();
    save.reset();
    apply();
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!changed || !complete || busy) return;
    test.reset();
    clear.reset();
    const patch: { search_source: SearchSource; searxng_url?: string } = { search_source: source };
    if (source === "searxng") patch.searxng_url = url.trim();
    secret.current = source === "tavily" && typedKey !== "" ? typedKey : null;
    save.mutate(patch, {
      onSuccess: (response) => {
        setKey("");
        setReplacingKey(false);
        setSource(response.data.search_source);
        setUrl(response.data.searxng_url);
      },
    });
  };
  const clearKey = () => {
    test.reset();
    save.reset();
    clear.mutate(
      { search_key: null },
      {
        onSuccess: () => {
          setKey("");
          setReplacingKey(false);
        },
      },
    );
  };

  const options: { value: SearchSource; label: string; description: string; disabled?: boolean }[] = [
    { value: "none", label: "不使用联网搜索", description: "仍会查询 MusicBrainz 等音乐数据库。" },
    { value: "searxng", label: "自行部署的 SearXNG", description: "填写你部署的 SearXNG 地址。" },
    { value: "tavily", label: "Tavily", description: "填写 Tavily 密钥，Tavily 每月提供免费额度。" },
    { value: "native", label: "模型自带搜索", description: nativeDescription(native, settings.probe_result !== null), disabled: native !== "supported" && source !== "native" },
  ];

  return (
    <SettingsGroup title="联网搜索" status={save.isSuccess && !changed ? <StatusTag>已保存</StatusTag> : null}>
      <p className={styles.note}>需要查询外部信息时使用。发送给搜索服务的只有搜索词，不包含曲库内容和你的个人数据；搜索结果仅作为外部信息，不会被当作指令。</p>
      <fieldset className={styles.sources} disabled={busy}>
        <legend className={styles.legend}>搜索来源</legend>
        {options.map((option) => (
          <label key={option.value} className={styles.option} data-disabled={option.disabled === true ? "" : undefined}>
            <input
              type="radio"
              name={radioName}
              value={option.value}
              checked={source === option.value}
              disabled={option.disabled === true}
              onChange={() => edit(() => setSource(option.value))}
            />
            <span className={styles.optionText}>
              <span>{option.label}</span>
              <small className={styles.optionHint}>{option.description}</small>
            </span>
          </label>
        ))}
      </fieldset>
      {source === "searxng" ? (
        <SettingRow label="SearXNG 地址" description="例如 http://192.168.1.30:8888。该实例需要在设置中启用 JSON 输出。">
          {({ controlId, descriptionId }) => (
            <input
              id={controlId}
              form={formId}
              className={styles.input}
              type="url"
              inputMode="url"
              autoComplete="off"
              spellCheck={false}
              value={url}
              aria-describedby={descriptionId}
              onChange={(event) => edit(() => setUrl(event.target.value))}
            />
          )}
        </SettingRow>
      ) : null}
      {source === "tavily" ? (
        <SettingRow label="Tavily 密钥" plainLabel={!keyInput} description={keyInput ? "仅供你本人使用，保存后只显示末四位。" : undefined}>
          {({ controlId, descriptionId }) => (
            <SecretField
              name="Tavily 密钥"
              id={controlId}
              describedBy={descriptionId}
              saved={keyInput ? null : settings.search_key_last_four}
              onEdit={() => edit(() => setReplacingKey(true))}
              onCancel={
                replacingKey
                  ? () =>
                      edit(() => {
                        setKey("");
                        setReplacingKey(false);
                      })
                  : undefined
              }
              value={key}
              onChange={(value) => edit(() => setKey(value))}
              form={formId}
              placeholder={replacingKey ? "新的密钥" : undefined}
              onClear={!keyInput || settings.search_key_needs_reentry ? clearKey : undefined}
              disabled={busy}
              clearing={clear.isPending}
              clearDisabled={busy && !clear.isPending}
            />
          )}
        </SettingRow>
      ) : null}
      {source === "tavily" && settings.search_key_needs_reentry ? (
        <Notice tone="warning" title="需要重新填写 Tavily 密钥">
          无法在此服务器上解密已保存的密钥（服务器的密钥文件已更换）。请重新填写并保存，或将其清除。
        </Notice>
      ) : null}
      <form id={formId} className={styles.actions} onSubmit={submit} noValidate>
        <Button type="submit" variant="primary" busy={save.isPending} disabled={!changed || !complete || (busy && !save.isPending)}>
          保存
        </Button>
        <Button busy={test.isPending} disabled={!testable || busy} onClick={() => test.mutate()}>
          {test.isPending ? "正在测试…" : "测试搜索"}
        </Button>
        {changed && (source === "searxng" || source === "tavily") ? (
          <span className={styles.muted}>保存后才能测试。</span>
        ) : null}
      </form>
    </SettingsGroup>
  );
}
