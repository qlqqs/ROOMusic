import { Check, PenLine, Trash2, X } from "lucide-react";
import { useEffect, useId, useRef } from "react";
import { cx } from "../lib/class-names";
import { Button } from "./button";
import styles from "./secret-field.module.css";
import { useTooltip } from "./tooltip";

type SecretFieldProps = {
  /** 读屏与悬停提示里的名字，例如“AcoustID 的用户密钥”“Tavily 密钥”。 */
  name: string;
  /** 输入框的 id（SettingRow 的 controlId，名称经 label 关联）与说明。 */
  id?: string | undefined;
  describedBy?: string | undefined;
  /** 已保存且能显示时给末四位：框里是掩码加末四位，点框就地更换；null 时直接是输入框。 */
  saved: string | null;
  /** 正在更换（saved 不为 null 时由调用方控制）。 */
  editing?: boolean | undefined;
  onEdit?: (() => void) | undefined;
  /** 给了才有 ✕（更换中放弃，回到已保存）。 */
  onCancel?: (() => void) | undefined;
  value: string;
  onChange: (value: string) => void;
  /** 自己保存：框内有 ✓，Enter 也保存。不给时输入框属于 form 指定的表单，由那个表单的按钮保存。 */
  onSave?: (() => void) | undefined;
  form?: string | undefined;
  /** 给了才有清除图标；清除不另确认。 */
  onClear?: (() => void) | undefined;
  placeholder?: string | undefined;
  invalid?: boolean | undefined;
  /** 保存进行中（✓ 忙碌）；disabled 停用更换与保存。 */
  busy?: boolean | undefined;
  disabled?: boolean | undefined;
  clearing?: boolean | undefined;
  clearDisabled?: boolean | undefined;
  /** 占满所在行的宽度（上下排的设置行里用）。 */
  fill?: boolean | undefined;
};

/** “清除 Tavily 密钥”“清除模型密钥”：名字以拉丁字母开头时中间留空格。 */
function verb(action: string, name: string): string {
  return /^[A-Za-z]/.test(name) ? `${action} ${name}` : `${action}${name}`;
}

/**
 * 密钥框：已保存、没填与更换三种状态是同一个框，和设置行里的其他输入框同宽对齐，切换时不跳。
 * 已保存时整个框是“更换”按钮，显示掩码加末四位与铅笔，读屏另有“已保存，末四位 …”的说明；框内右侧是清除图标。
 * 点了就地换成密码输入框并聚焦，输入了内容才出现 ✓ 保存，✕ 取消（Enter 与 Esc 同样）；保存或取消后焦点回到框上。
 * 密钥只在调用方的 state 里，这里不保存任何值。
 */
export function SecretField({
  name,
  id,
  describedBy,
  saved,
  editing = false,
  onEdit,
  onCancel,
  value,
  onChange,
  onSave,
  form,
  onClear,
  placeholder,
  invalid = false,
  busy = false,
  disabled = false,
  clearing = false,
  clearDisabled = false,
  fill = false,
}: SecretFieldProps) {
  const savedId = useId();
  const display = saved !== null && !editing;
  const reveal = useRef<HTMLButtonElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const previous = useRef(display);
  const tip = useTooltip(display ? verb("更换", name) : undefined);

  // 状态一换，原来聚焦的按钮或输入框就没了，焦点掉到 body：从已保存换到输入时聚焦输入框，保存或取消后回到框上。
  // 焦点在别处时（例如改接口地址让模型密钥变回输入框）不抢焦点。
  useEffect(() => {
    if (previous.current === display) return;
    previous.current = display;
    const active = document.activeElement;
    if (active !== null && active !== document.body && box.current?.contains(active) !== true) return;
    if (display) reveal.current?.focus();
    else input.current?.focus();
  }, [display]);

  const clear =
    onClear === undefined ? null : (
      <Button variant="icon" icon={<Trash2 size={15} />} label={verb("清除", name)} busy={clearing} disabled={clearDisabled} onClick={onClear} />
    );

  return (
    <div ref={box} className={cx(styles.field, fill && styles.fill)} data-mode={display ? "saved" : "input"} data-invalid={invalid ? "" : undefined}>
      {display ? (
        <>
          <button
            ref={reveal}
            type="button"
            className={styles.reveal}
            aria-label={verb("更换", name)}
            aria-describedby={[savedId, describedBy].filter(Boolean).join(" ")}
            disabled={disabled}
            onClick={onEdit}
            {...tip.triggerProps}
          >
            <span className={styles.mask} aria-hidden="true">
              ••••••••
            </span>
            <span className={styles.tail} aria-hidden="true">
              {saved}
            </span>
            <PenLine className={styles.pen} size={15} aria-hidden="true" />
          </button>
          <span id={savedId} hidden>
            已保存，末四位 {saved}
          </span>
          {tip.tooltip}
        </>
      ) : (
        <>
          <input
            ref={input}
            id={id}
            form={form}
            className={styles.input}
            type="password"
            autoComplete="off"
            spellCheck={false}
            placeholder={placeholder}
            value={value}
            aria-describedby={describedBy}
            aria-invalid={invalid ? true : undefined}
            onChange={(event) => onChange(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Escape" && onCancel !== undefined) {
                event.preventDefault();
                onCancel();
              } else if (event.key === "Enter" && onSave !== undefined) {
                event.preventDefault();
                if (value.trim() !== "" && !busy && !disabled) onSave();
              }
            }}
          />
          {onSave === undefined || value.trim() === "" ? null : (
            <Button variant="icon" icon={<Check size={16} />} label={verb("保存", name)} busy={busy} disabled={disabled} onClick={onSave} />
          )}
          {onCancel === undefined ? null : <Button variant="icon" icon={<X size={16} />} label="取消更换" disabled={busy} onClick={onCancel} />}
        </>
      )}
      {clear}
    </div>
  );
}
