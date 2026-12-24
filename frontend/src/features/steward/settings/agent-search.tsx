import { type FormEvent, useId, useRef, useState } from "react";
import { Button, Notice, SecretField, Segmented, SettingRow, SettingsGroup, useMutationToast } from "../../../shared/ui";
import { effectiveNativeSearch, type SearchSource, type SettingsDTO } from "../api/decoders";
import { useProbePending, useSaveSearchSettings, useTestSearch, useUpdateSettings } from "../hooks/use-agent-settings";
import { searchFailureMessages, searchTestFailureText } from "./settings-messages";
import styles from "./settings.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 联网搜索（C8）：来源是分段选择。不使用与模型自带选中即保存；SearXNG、Tavily 展开地址或密钥，“保存并测试”先保存、再按已保存的设置搜索一次。
 * “模型自带”只在生效的自带搜索结论是“支持”时可选（连接卡的“自带搜索”可以手动改），不能选时说明里写原因。
 * Tavily 密钥与模型密钥一样只在这个组件的 state 里，提交时放进 ref，不进 mutation 的 variables；已存的只显示末四位。
 */
export function AgentSearch({ settings }: { settings: SettingsDTO }) {
  const m = useMessages(stewardMessages);
  const secret = useRef<string | null>(null);
  const save = useSaveSearchSettings(secret);
  const clear = useUpdateSettings();
  const test = useTestSearch();
  // 保存、清除与测试的结果弹在顶部。
  useMutationToast(save, { success: (response) => (response.data.search_source === "none" || response.data.search_source === "native" ? m.saved : null), failure: { title: m.saveSearchFailed, messages: searchFailureMessages } });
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
  const [source, setSource] = useState<SearchSource>(settings.search_source);
  const [url, setUrl] = useState(settings.searxng_url);
  const [key, setKey] = useState("");
  const [replacingKey, setReplacingKey] = useState(false);

  const native = effectiveNativeSearch(settings);
  const keyInput = !settings.search_key_saved || settings.search_key_needs_reentry || replacingKey;
  const typedKey = keyInput ? key.trim() : "";
  const keyUsable = typedKey !== "" || (settings.search_key_saved && !settings.search_key_needs_reentry);
  const changed = source !== settings.search_source || (source === "searxng" && url.trim() !== settings.searxng_url) || (source === "tavily" && typedKey !== "");
  const complete = source === "searxng" ? url.trim() !== "" : keyUsable;
  const busy = save.isPending || clear.isPending || test.isPending || probing;

  const store = (next: SearchSource, onSaved?: () => void) => {
    const patch: { search_source: SearchSource; searxng_url?: string } = { search_source: next };
    if (next === "searxng") patch.searxng_url = url.trim();
    secret.current = next === "tavily" && typedKey !== "" ? typedKey : null;
    save.mutate(patch, {
      onSuccess: (response) => {
        setKey("");
        setReplacingKey(false);
        setUrl(response.data.searxng_url);
        onSaved?.();
      },
      // 选中即保存的来源没存上时回到原来的；填写中的草稿留着。
      onError: () => {
        if (next === "none" || next === "native") setSource(settings.search_source);
      },
    });
  };
  const choose = (next: SearchSource) => {
    setSource(next);
    if ((next === "none" || next === "native") && next !== settings.search_source) store(next);
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!complete || busy) return;
    if (changed) store(source, () => test.mutate());
    else test.mutate();
  };
  const clearKey = () => {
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

  const hint = { none: m.srcNoneHint, searxng: m.srcSearxngHint, tavily: m.srcTavilyHint, native: m.nativeHint }[source];
  const nativeReason = source === "native" || native === "supported" ? "" : native === "unsupported" ? m.nativeUnsupported : m.nativeUnconfirmed;
  const submitButton = (
    <Button type="submit" form={formId} variant="primary" busy={save.isPending || test.isPending} disabled={!complete || clear.isPending || probing}>
      {test.isPending ? m.testing : changed || save.isPending ? m.saveAndTest : m.testSearch}
    </Button>
  );

  return (
    <SettingsGroup title={m.webSearch}>
      <SettingRow label={m.searchSource} description={m.joinSentences(hint, nativeReason)}>
        {(ids) => (
          <Segmented<SearchSource>
            {...ids}
            options={[
              { value: "none", label: m.srcNone },
              { value: "searxng", label: "SearXNG" },
              { value: "tavily", label: "Tavily" },
              { value: "native", label: m.srcNative, disabled: native !== "supported" && settings.search_source !== "native" },
            ]}
            value={source}
            disabled={busy}
            onChange={choose}
          />
        )}
      </SettingRow>
      {source === "searxng" ? (
        <SettingRow label={m.searxngAddress} description={m.searxngHint}>
          {({ controlId, descriptionId }) => (
            <div className={styles.inline}>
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
              onChange={(event) => setUrl(event.target.value)}
            />
            {submitButton}
            </div>
          )}
        </SettingRow>
      ) : null}
      {source === "tavily" ? (
        <SettingRow label={m.tavilyKey} plainLabel={!keyInput} description={keyInput ? m.tavilyKeyHint : undefined}>
          {({ controlId, descriptionId }) => (
            <div className={styles.secret}>
            <SecretField
              name={m.tavilyKey}
              id={controlId}
              describedBy={descriptionId}
              saved={keyInput ? null : settings.search_key_last_four}
              onEdit={() => setReplacingKey(true)}
              onCancel={
                replacingKey
                  ? () => {
                      setKey("");
                      setReplacingKey(false);
                    }
                  : undefined
              }
              value={key}
              onChange={setKey}
              form={formId}
              placeholder={replacingKey ? m.newKey : undefined}
              onClear={!keyInput || settings.search_key_needs_reentry ? clearKey : undefined}
              disabled={busy}
              clearing={clear.isPending}
              clearDisabled={busy && !clear.isPending}
              fill
            />
            {submitButton}
            </div>
          )}
        </SettingRow>
      ) : null}
      {source === "tavily" && settings.search_key_needs_reentry ? (
        <Notice tone="warning" title={m.tavilyKeyAgain}>
          {m.tavilyKeyAgainBody}
        </Notice>
      ) : null}
      {source === "searxng" || source === "tavily" ? <form id={formId} hidden onSubmit={submit} noValidate /> : null}
    </SettingsGroup>
  );
}
