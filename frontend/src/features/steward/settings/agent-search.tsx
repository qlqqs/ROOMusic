import { type FormEvent, useId, useRef, useState } from "react";
import { Button, Notice, OptionCard, SecretField, SettingRow, SettingsGroup, StatusTag, useMutationToast } from "../../../shared/ui";
import { effectiveNativeSearch, type NativeSearchSupport, type SearchSource, type SettingsDTO } from "../api/decoders";
import { useProbePending, useSaveSearchSettings, useTestSearch, useUpdateSettings } from "../hooks/use-agent-settings";
import { searchFailureMessages, searchTestFailureText } from "./settings-messages";
import styles from "./settings.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/** “模型自带”这一项的说明：可以选时说明用法，不能选时说明原因与去哪里改。 */
function nativeDescription(native: NativeSearchSupport, probed: boolean): string {
  const m = messagesFor(stewardMessages);
  if (native === "supported") return m.nativeSupported;
  if (native === "unsupported") return m.nativeUnsupported;
  return probed ? m.nativeUnconfirmed : m.nativeNeedProbe;
}

/**
 * 联网搜索（C8）：来源（不用、SearXNG、Tavily、模型自带），SearXNG 的地址或 Tavily 的密钥，保存与“测试搜索”。
 * “模型自带”只在生效的自带搜索结论是“支持”时可选（检测结果里的“自带搜索”一行可以手动改写）。
 * Tavily 密钥与模型密钥一样只在这个组件的 state 里，提交时放进 ref，不进 mutation 的 variables；已存的只显示末四位。
 * 测试搜索按已保存的设置请求一次，所以有没保存的改动时先停用。
 */
export function AgentSearch({ settings }: { settings: SettingsDTO }) {
  const m = useMessages(stewardMessages);
  const secret = useRef<string | null>(null);
  const save = useSaveSearchSettings(secret);
  const clear = useUpdateSettings();
  const test = useTestSearch();
  // 保存、清除与测试的结果弹在顶部。
  useMutationToast(save, { failure: { title: m.saveSearchFailed, messages: searchFailureMessages } });
  useMutationToast(clear, { failure: { title: m.clearKeyFailed, messages: searchFailureMessages } });
  useMutationToast(test, {
    key: "search-test",
    success: (result) =>
      result.data.ok
        ? { tone: "success", title: m.searchOk, message: m.searchFound(result.data.result_count) }
        : { tone: "error", title: m.searchFailed, message: searchTestFailureText(result.data.code) },
    failure: { title: m.testSearchFailed, messages: searchFailureMessages },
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
    { value: "none", label: m.srcNone, description: m.srcNoneHint },
    { value: "searxng", label: m.srcSearxng, description: m.srcSearxngHint },
    { value: "tavily", label: "Tavily", description: m.srcTavilyHint },
    { value: "native", label: m.srcNative, description: nativeDescription(native, settings.probe_result !== null), disabled: native !== "supported" && source !== "native" },
  ];

  return (
    <SettingsGroup title={m.webSearch} status={save.isSuccess && !changed ? <StatusTag>{m.saved}</StatusTag> : null}>
      <p className={styles.note}>{m.webSearchNote}</p>
      <fieldset className={styles.sources} disabled={busy}>
        <legend className={styles.legend}>{m.searchSource}</legend>
        {options.map((option) => (
          <OptionCard
            key={option.value}
            type="radio"
            name={radioName}
            value={option.value}
            checked={source === option.value}
            disabled={option.disabled === true}
            onChange={() => edit(() => setSource(option.value))}
            title={option.label}
            description={option.description}
          />
        ))}
      </fieldset>
      {source === "searxng" ? (
        <SettingRow label={m.searxngAddress} description={m.searxngHint}>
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
        <SettingRow label={m.tavilyKey} plainLabel={!keyInput} description={keyInput ? m.tavilyKeyHint : undefined}>
          {({ controlId, descriptionId }) => (
            <SecretField
              name={m.tavilyKey}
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
              placeholder={replacingKey ? m.newKey : undefined}
              onClear={!keyInput || settings.search_key_needs_reentry ? clearKey : undefined}
              disabled={busy}
              clearing={clear.isPending}
              clearDisabled={busy && !clear.isPending}
            />
          )}
        </SettingRow>
      ) : null}
      {source === "tavily" && settings.search_key_needs_reentry ? (
        <Notice tone="warning" title={m.tavilyKeyAgain}>
          {m.tavilyKeyAgainBody}
        </Notice>
      ) : null}
      <form id={formId} className={styles.actions} onSubmit={submit} noValidate>
        <Button type="submit" variant="primary" busy={save.isPending} disabled={!changed || !complete || (busy && !save.isPending)}>
          {m.save}
        </Button>
        <Button busy={test.isPending} disabled={!testable || busy} onClick={() => test.mutate()}>
          {test.isPending ? m.testing : m.testSearch}
        </Button>
        {changed && (source === "searxng" || source === "tavily") ? (
          <span className={styles.muted}>{m.saveBeforeTest}</span>
        ) : null}
      </form>
    </SettingsGroup>
  );
}
