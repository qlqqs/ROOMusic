import { CircleAlert, CircleCheck, PlugZap } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { Button, FailureNotice, QueryContent, Segmented, SettingRow, SettingsGroup, Skeleton, StatusTag, Switch } from "../../../shared/ui";
import type { ProxyScheme, ProxySettingsDTO, ProxyTestCode } from "../api/decoders";
import { useProxySettings, useSaveProxySettings, useTestProxy } from "../hooks/use-proxy";
import styles from "./proxy-settings.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { networkMessages } from "../messages";

const schemeOptions = [
  { value: "http", label: "HTTP" },
  { value: "socks5", label: "SOCKS5" },
] as const satisfies readonly { value: ProxyScheme; label: string }[];

const testFailureText: Record<ProxyTestCode, string> = {
  get proxy_unreachable() { return messagesFor(networkMessages).proxyUnreachable; },
  get proxy_auth_failed() { return messagesFor(networkMessages).proxyAuthFailed; },
  get target_unreachable() { return messagesFor(networkMessages).targetUnreachable; },
  get timeout() { return messagesFor(networkMessages).timeout; },
};

const saveFailures = {
  get version_conflict() { return messagesFor(networkMessages).versionConflict; },
  get proxy_password_required() { return messagesFor(networkMessages).passwordRequired; },
} as const;
const testFailures = { get proxy_password_required() { return messagesFor(networkMessages).passwordRequired; } } as const;

/** 端口输入：只接受 1–65535 的整数；空串与其它输入都算没填。 */
function parsePort(text: string): number | null {
  if (!/^\d{1,5}$/.test(text.trim())) return null;
  const port = Number(text.trim());
  return port >= 1 && port <= 65535 ? port : null;
}

/** 设置 › 网络（管理员）：全局出站代理。 */
export function ProxySettings() {
  const m = useMessages(networkMessages);
  const settings = useProxySettings();
  return (
    <QueryContent query={settings} loading={<Skeleton label={m.loading} lines={4} />}>
      {(data) => <ProxyForm settings={data} />}
    </QueryContent>
  );
}

/**
 * 草稿表单：保存成功后按接口返回的设置重置草稿（保留“已保存”状态）；保存带读到时的 version，别处改过得到 409。
 * 密码与模型密钥一样只在组件 state 里，提交或测试时放进 ref，不进 mutation 的 variables；已保存的只显示“已保存”。
 * 测试按当前草稿发起，不必先保存；没改过密码时后端用已存的。已存密码只跟着原来的类型、地址与用户名：这几项改了就要重新输入密码，
 * 输入框直接展开并说明，没输入前不能保存或测试（后端同样拒绝，得 proxy_password_required）。
 */
function ProxyForm({ settings }: { settings: ProxySettingsDTO }) {
  const m = useMessages(networkMessages);
  const formId = useId();
  const saveSecret = useRef<string | null>(null);
  const testSecret = useRef<string | null>(null);
  const save = useSaveProxySettings(saveSecret);
  const test = useTestProxy(testSecret);
  const [enabled, setEnabled] = useState(settings.enabled);
  const [scheme, setScheme] = useState<ProxyScheme>(settings.scheme);
  const [host, setHost] = useState(settings.host);
  const [portText, setPortText] = useState(settings.port === null ? "" : String(settings.port));
  const [username, setUsername] = useState(settings.username);
  const [password, setPassword] = useState("");
  const [replacingPassword, setReplacingPassword] = useState(!settings.password_set);
  const [clearPassword, setClearPassword] = useState(false);

  const port = parsePort(portText);
  const endpointChanged = scheme !== settings.scheme || host.trim() !== settings.host || port !== settings.port || username.trim() !== settings.username;
  // 已存的密码不能带到改过的类型、地址或用户名上：输入框直接展开。
  const passwordInput = replacingPassword || (settings.password_set && endpointChanged && !clearPassword);
  const typedPassword = passwordInput ? password : "";
  const needsPassword = enabled && settings.password_set && endpointChanged && !clearPassword && typedPassword === "";
  const passwordChanged = clearPassword || typedPassword !== "";
  const changed =
    enabled !== settings.enabled ||
    scheme !== settings.scheme ||
    host.trim() !== settings.host ||
    port !== settings.port ||
    username.trim() !== settings.username ||
    passwordChanged;
  const addressComplete = host.trim() !== "" && port !== null;
  const portError = portText.trim() !== "" && port === null ? m.portInvalid : null;
  const savable = changed && (!enabled || addressComplete) && portError === null && !needsPassword;
  const busy = save.isPending || test.isPending;

  // 草稿变了，上一次测试和保存的结果就不再对应现在看到的设置。
  const edit = (apply: () => void) => {
    test.reset();
    save.reset();
    apply();
  };
  const draft = () => ({ scheme, host: host.trim(), port, username: username.trim() });
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!savable || busy) return;
    test.reset();
    saveSecret.current = clearPassword ? "" : typedPassword !== "" ? typedPassword : null;
    save.mutate(
      { draft: { enabled, ...draft() }, version: settings.version },
      {
        onSuccess: ({ data }) => {
          setEnabled(data.enabled);
          setScheme(data.scheme);
          setHost(data.host);
          setPortText(data.port === null ? "" : String(data.port));
          setUsername(data.username);
          setPassword("");
          setReplacingPassword(!data.password_set);
          setClearPassword(false);
        },
      },
    );
  };
  const runTest = () => {
    if (!addressComplete || needsPassword || busy) return;
    save.reset();
    testSecret.current = typedPassword !== "" ? typedPassword : null;
    test.mutate(draft());
  };

  return (
    <SettingsGroup
      title={m.proxy}
      status={save.isSuccess && !changed ? <StatusTag>{m.saved}</StatusTag> : null}
      footer={save.isError ? <FailureNotice error={save.error} context="write" messages={saveFailures} title={m.saveFailed} /> : undefined}
    >
      <SettingRow label={m.useProxy} description={m.useProxyDescription}>
        {({ controlId, descriptionId }) => <Switch id={controlId} aria-describedby={descriptionId} checked={enabled} disabled={busy} onChange={(next) => edit(() => setEnabled(next))} />}
      </SettingRow>
      {enabled ? (
        <>
          <SettingRow label={m.type} plainLabel nested>
            {({ labelId }) => <Segmented options={schemeOptions} value={scheme} labelId={labelId} disabled={busy} onChange={(next) => edit(() => setScheme(next))} />}
          </SettingRow>
          <SettingRow label={m.address} plainLabel nested description={portError ?? m.addressDescription}>
            {({ labelId, descriptionId }) => (
              <div className={styles.address} role="group" aria-labelledby={labelId}>
                <input
                  form={formId}
                  className={styles.input}
                  aria-label={m.host}
                  aria-describedby={descriptionId}
                  autoComplete="off"
                  spellCheck={false}
                  value={host}
                  disabled={busy}
                  onChange={(event) => edit(() => setHost(event.target.value))}
                />
                <input
                  form={formId}
                  className={styles.port}
                  aria-label={m.port}
                  aria-invalid={portError === null ? undefined : true}
                  aria-describedby={descriptionId}
                  inputMode="numeric"
                  autoComplete="off"
                  value={portText}
                  disabled={busy}
                  onChange={(event) => edit(() => setPortText(event.target.value))}
                />
              </div>
            )}
          </SettingRow>
          <SettingRow label={m.username} nested description={m.usernameDescription}>
            {({ controlId, descriptionId }) => (
              <input
                id={controlId}
                form={formId}
                className={styles.input}
                aria-describedby={descriptionId}
                autoComplete="off"
                spellCheck={false}
                value={username}
                disabled={busy}
                onChange={(event) => edit(() => setUsername(event.target.value))}
              />
            )}
          </SettingRow>
          <SettingRow label={m.password} nested plainLabel={!passwordInput} description={needsPassword ? m.passwordRequired : undefined}>
            {({ controlId, descriptionId }) =>
              passwordInput ? (
                <div className={styles.inline}>
                  <input
                    id={controlId}
                    form={formId}
                    className={styles.input}
                    type="password"
                    autoComplete="new-password"
                    aria-invalid={needsPassword ? true : undefined}
                    aria-describedby={descriptionId}
                    value={password}
                    disabled={busy}
                    onChange={(event) => edit(() => setPassword(event.target.value))}
                  />
                  {settings.password_set && !endpointChanged ? (
                    <Button
                      disabled={busy}
                      onClick={() =>
                        edit(() => {
                          setPassword("");
                          setReplacingPassword(false);
                        })
                      }
                    >
                      {m.cancel}
                    </Button>
                  ) : null}
                </div>
              ) : (
                <div className={styles.inline}>
                  <span className={styles.value}>{clearPassword ? m.clearOnSave : m.set}</span>
                  {clearPassword ? (
                    <Button disabled={busy} onClick={() => edit(() => setClearPassword(false))}>
                      {m.cancelClear}
                    </Button>
                  ) : (
                    <>
                      <Button aria-label={m.replacePassword} disabled={busy} onClick={() => edit(() => setReplacingPassword(true))}>
                        {m.replace}
                      </Button>
                      <Button aria-label={m.clearPassword} disabled={busy} onClick={() => edit(() => setClearPassword(true))}>
                        {m.clear}
                      </Button>
                    </>
                  )}
                </div>
              )
            }
          </SettingRow>
        </>
      ) : null}
      <form id={formId} className={styles.actions} onSubmit={submit} noValidate>
        <Button type="submit" variant="primary" busy={save.isPending} disabled={!savable || (busy && !save.isPending)}>
          {save.isPending ? m.saving : m.save}
        </Button>
        {enabled ? (
          <Button variant="icon" icon={<PlugZap size={16} aria-hidden="true" />} label={m.testConnection} tooltip={m.testTooltip} busy={test.isPending} disabled={!addressComplete || needsPassword || (busy && !test.isPending)} onClick={runTest} />
        ) : null}
        <TestResult test={test} />
      </form>
    </SettingsGroup>
  );
}

function TestResult({ test }: { test: ReturnType<typeof useTestProxy> }) {
  const m = useMessages(networkMessages);
  if (test.isPending) return <span className={styles.muted} role="status">{m.testing}</span>;
  if (test.isError) return <FailureNotice error={test.error} context="write" messages={testFailures} title={m.testFailed} />;
  if (!test.isSuccess) return null;
  const result = test.data.data;
  if (result.ok)
    return (
      <span className={styles.result} role="status">
        <CircleCheck size={14} aria-hidden="true" />
        {result.latency_ms === null ? m.proxyOk : m.proxyOkLatency(result.latency_ms)}
      </span>
    );
  return (
    <span className={styles.failure} role="status">
      <CircleAlert size={14} aria-hidden="true" />
      {result.code === null || result.code === "other" ? m.proxyFailed : testFailureText[result.code]}
    </span>
  );
}
