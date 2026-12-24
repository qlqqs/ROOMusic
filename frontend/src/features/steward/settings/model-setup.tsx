import { Check } from "lucide-react";
import { type FormEvent, type ReactNode, type RefObject, useEffect, useId, useRef, useState } from "react";
import { Button, Notice, OptionList, SecretField, SettingsGroup, useMutationToast, useToast } from "../../../shared/ui";
import type { SettingsDTO } from "../api/decoders";
import { useProbePending, useUpdateSettings } from "../hooks/use-agent-settings";
import { effectiveModelOf, readinessOf } from "../hooks/use-steward-settings";
import { ProbeFailures } from "./probe-failures";
import { protocolLabels, settingsFailureMessages } from "./settings-messages";
import styles from "./model-setup.module.css";
import { MODEL_PROBE_TOAST, type ModelProbe } from "./use-model-probe";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/** 主机与端口（主机名转小写、去掉末尾的点，未写端口时 http 取 80、https 取 443），与后端判断“换了地址”的规则一致；解析不了时是原文。 */
export function authorityOf(endpoint: string): string {
  try {
    const url = new URL(endpoint);
    const port = url.port !== "" ? url.port : url.protocol === "https:" ? "443" : "80";
    return `${url.hostname.toLowerCase().replace(/^\[|\]$/g, "").replace(/\.$/, "")}:${port}`;
  } catch {
    return endpoint;
  }
}

type ModelSetupProps = {
  settings: SettingsDTO;
  probe: ModelProbe;
  step: "connect" | "model";
  /** 正在更换已有的连接：可以取消。 */
  replacing: boolean;
  replaceButton: RefObject<HTMLButtonElement | null>;
  onReplace: () => void;
  onDone: () => void;
};

/** 首次配置与更换：一张两步的卡片，先连接模型服务，再选对话模型。 */
export function ModelSetup({ settings, probe, step, replacing, replaceButton, onReplace, onDone }: ModelSetupProps) {
  const m = useMessages(stewardMessages);
  const probing = useProbePending();
  const protocol = settings.overrides.protocol ?? settings.protocol;
  return (
    <SettingsGroup title={m.setupTitle}>
      {step === "connect" ? (
        <Step number={1} title={m.connectService}>
          <ConnectForm settings={settings} probe={probe} replacing={replacing} onDone={onDone} />
        </Step>
      ) : (
        <Step
          number={1}
          done
          title={settings.endpoint}
          detail={protocol === "" ? undefined : protocolLabels[protocol]}
          action={
            <Button ref={replaceButton} disabled={probing} onClick={onReplace}>
              {m.replace}
            </Button>
          }
        />
      )}
      <Step number={2} title={m.chooseChatModel} upcoming={step === "connect"}>
        {step === "model" ? <ChooseModel settings={settings} probe={probe} /> : null}
      </Step>
    </SettingsGroup>
  );
}

function Step({ number, title, detail, action, done = false, upcoming = false, children }: { number: number; title: string; detail?: string | undefined; action?: ReactNode; done?: boolean; upcoming?: boolean; children?: ReactNode }) {
  return (
    <div className={styles.step} data-settings-flush="" data-state={done ? "done" : upcoming ? "upcoming" : "current"} aria-current={!done && !upcoming ? "step" : undefined}>
      <span className={styles.number}>{done ? <Check size={16} aria-hidden="true" /> : number}</span>
      <div className={styles.head}>
        <div className={styles.titles}>
          <h3 className={styles.title}>{title}</h3>
          {detail === undefined ? null : <p className={styles.detail}>{detail}</p>}
        </div>
        {action}
      </div>
      {children === undefined || children === null ? null : <div className={styles.body}>{children}</div>}
    </div>
  );
}

/**
 * 第一步：接口地址与密钥。主机与端口没变时沿用已存的密钥与模型，一次检测就完成；换了主机时密钥要重填，
 * 并显式提交空模型（省略的话后端会拿旧模型去测新服务），连接后再选。
 */
function ConnectForm({ settings, probe, replacing, onDone }: { settings: SettingsDTO; probe: ModelProbe; replacing: boolean; onDone: () => void }) {
  const m = useMessages(stewardMessages);
  const formId = useId();
  const endpointId = useId();
  const keyId = useId();
  const hintId = useId();
  const keyHintId = useId();
  const probing = useProbePending();
  const clear = useUpdateSettings();
  useMutationToast(clear, { failure: { title: m.clearKeyFailed, messages: settingsFailureMessages } });
  const [endpoint, setEndpoint] = useState(settings.endpoint);
  const [key, setKey] = useState("");
  const [replacingKey, setReplacingKey] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const sameHost = settings.endpoint !== "" && authorityOf(endpoint.trim()) === authorityOf(settings.endpoint);
  const hostChanged = settings.key_saved && !sameHost;
  const keyInput = !settings.key_saved || settings.key_needs_reentry || replacingKey || hostChanged;
  const busy = probing || clear.isPending;

  useEffect(() => {
    if (replacing) input.current?.focus();
  }, [replacing]);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (endpoint.trim() === "" || busy) return;
    probe.run(
      { endpoint: endpoint.trim(), model: sameHost ? effectiveModelOf(settings) : "" },
      {
        key: keyInput && key.trim() !== "" ? key.trim() : null,
        onSuccess: () => {
          setKey("");
          onDone();
        },
      },
    );
  };
  const clearKey = () => {
    probe.clearFailed();
    clear.mutate(
      { key: null },
      {
        onSuccess: () => {
          setKey("");
          setReplacingKey(false);
        },
      },
    );
  };

  return (
    <>
      {settings.key_needs_reentry ? (
        <Notice tone="warning" title={m.needKeyAgain}>
          {m.needKeyAgainBody}
        </Notice>
      ) : null}
      <form id={formId} className={styles.form} onSubmit={submit} noValidate>
        <div className={styles.fields}>
          <div className={styles.field}>
            <label htmlFor={endpointId}>{m.endpoint}</label>
            <input
              ref={input}
              id={endpointId}
              className={styles.input}
              type="url"
              inputMode="url"
              autoComplete="off"
              spellCheck={false}
              placeholder="https://api.deepseek.com"
              value={endpoint}
              aria-describedby={hintId}
              readOnly={probing}
              onChange={(event) => setEndpoint(event.target.value)}
            />
          </div>
          <div className={styles.field}>
            {keyInput ? <label htmlFor={keyId}>{m.key}</label> : <span>{m.key}</span>}
            <SecretField
              name={m.modelKey}
              id={keyId}
              describedBy={keyHintId}
              saved={keyInput ? null : settings.key_last_four}
              onEdit={() => setReplacingKey(true)}
              onCancel={
                replacingKey && !hostChanged
                  ? () => {
                      setKey("");
                      setReplacingKey(false);
                    }
                  : undefined
              }
              value={key}
              onChange={setKey}
              form={formId}
              placeholder={replacingKey && !hostChanged ? m.newKey : m.noKeyBlank}
              onClear={settings.key_saved && !hostChanged && (!keyInput || settings.key_needs_reentry) ? clearKey : undefined}
              disabled={busy}
              clearing={clear.isPending}
              clearDisabled={probing}
              fill
            />
          </div>
        </div>
        <p id={hintId} className={styles.hint}>
          {m.supportedApis}
        </p>
        <div className={styles.actions}>
          <Button type="submit" variant="primary" busy={probing} disabled={endpoint.trim() === "" || clear.isPending}>
            {probing ? m.connecting : m.connect}
          </Button>
          {replacing ? (
            <Button disabled={probing} onClick={onDone}>
              {m.cancel}
            </Button>
          ) : null}
          <span id={keyHintId} className={styles.hint}>
            {hostChanged ? m.keyHostChanged : m.keyPrivate}
          </span>
        </div>
      </form>
      {probe.failed === null ? null : <ProbeFailures failed={probe.failed} />}
    </>
  );
}

/** 第二步：选中或填好就检测并保存。检测不过时可以换一个，也可以仍然使用。 */
function ChooseModel({ settings, probe }: { settings: SettingsDTO; probe: ModelProbe }) {
  const m = useMessages(stewardMessages);
  const toast = useToast();
  const probing = useProbePending();
  const input = useRef<HTMLInputElement>(null);
  const models = settings.probe_result?.models ?? [];

  const { connected } = probe;
  useEffect(() => {
    // 刚连接成功时原来的按钮没了，焦点接到这里；直接打开页面时不抢焦点。
    if (connected) input.current?.focus({ preventScroll: true });
  }, [connected]);

  return (
    <>
      {models.length === 0 ? <p className={styles.hint}>{m.noModelsListed}</p> : null}
      <OptionList
        label={m.chatModel}
        options={models.map((model) => ({ value: model.id, hint: model.display_name }))}
        value=""
        placeholder={models.length === 0 ? m.typeModel : m.searchModel}
        busyValue={probe.pending?.model ?? null}
        disabled={probing && probe.pending === null}
        inputRef={input}
        onPick={(model) =>
          probe.run(
            { model },
            {
              onSuccess: (next) => {
                if (readinessOf(next) === "ready") toast.show({ key: MODEL_PROBE_TOAST, tone: "success", message: m.agentReady });
              },
            },
          )
        }
      />
      {probe.pending === null ? null : (
        <p role="status" className={styles.hint}>
          {m.checkingModel}
        </p>
      )}
      {probe.failed === null ? null : <ProbeFailures failed={probe.failed} onSaved={probe.clearFailed} />}
    </>
  );
}
