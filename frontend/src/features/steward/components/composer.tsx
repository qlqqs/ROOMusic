import { ArrowUp, Square } from "lucide-react";
import { type KeyboardEvent, type ReactNode, type RefObject, useLayoutEffect, useRef } from "react";
import styles from "./composer.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";
import { PRIVATE_PROPS } from "../../../shared/diagnostics";

type ComposerProps = {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  /** 正在回答：显示停止键。 */
  running: boolean;
  /** 正在回答时也能发送（运行中插话）：停止键旁边保留发送键，读屏名是“插话”。 */
  queueable?: boolean;
  /** 不能发送（正在别处回答、正在创建会话等）；仍可输入。 */
  sendDisabled: boolean;
  onSend: () => void;
  onStop: () => void;
  stopping: boolean;
  /** 输入框下方左侧的工具（模式与模型菜单）。 */
  tools: ReactNode;
  /** 输入框正上方的内容（等回答的选择题）；没有时不渲染。 */
  above?: ReactNode;
  /** 输入框里、文字上方的上下文标签行；没有时不渲染。 */
  context?: ReactNode;
  /** 发送键左边的上下文圆环；没有时不渲染。 */
  meter?: ReactNode;
  /** 输入框下方的说明（“正在别处回答”等），有它时代替 hint。 */
  note?: ReactNode;
  /** 输入框下方的状态提示（方案会作废、可以插话等）；变化时读屏播报，没有时不渲染这一行。 */
  hint?: ReactNode;
  /** 输入框里按 Shift+Tab：轮换模式（C6）。没有时（不能切换）Shift+Tab 照常移动焦点。 */
  onShiftTab?: (() => void) | undefined;
  /** 调用方要操作文本框（点了建议后聚焦、光标放到末尾）时传入。 */
  inputRef?: RefObject<HTMLTextAreaElement | null>;
  /** 整页宽屏：与标题行、对话内容同一列（列宽由整页给出），上面不画分隔线。面板与手机不传。 */
  wide?: boolean;
};

/** 文本框随内容长高，最多这么高，再多就在框里滚动。 */
const MAX_HEIGHT = 200;

/**
 * 输入框：Enter 发送，Shift+Enter 换行，输入法组合期间（选字的回车）不发送；运行中显示停止按钮，能插话时发送按钮仍在、Enter 即插话。
 * 焦点在输入框里时 Shift+Tab 轮换模式（只在这里拦截，页面其余地方的 Shift+Tab 照常是反向移动焦点）。
 */
export function Composer({ value, onChange, placeholder, running, queueable = false, sendDisabled, onSend, onStop, stopping, tools, above, context, meter, note, hint, onShiftTab, inputRef, wide = false }: ComposerProps) {
  const m = useMessages(stewardMessages);
  const own = useRef<HTMLTextAreaElement>(null);
  const textarea = inputRef ?? own;
  useLayoutEffect(() => {
    const element = textarea.current;
    if (element === null) return;
    element.style.height = "auto";
    element.style.height = `${Math.min(element.scrollHeight, MAX_HEIGHT)}px`;
  }, [value, textarea]);
  const canSend = (!running || queueable) && !sendDisabled && value.trim() !== "";
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Tab" && event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey && onShiftTab !== undefined) {
      event.preventDefault();
      onShiftTab();
      return;
    }
    if (event.key !== "Enter" || event.shiftKey || event.nativeEvent.isComposing || event.keyCode === 229) return;
    event.preventDefault();
    if (canSend) onSend();
  };
  return (
    <div className={styles.compose} data-wide={wide ? "" : undefined}>
      {above === undefined ? null : <div className={styles.above}>{above}</div>}
      <div className={styles.box}>
        {context}
        <textarea
          ref={textarea}
          className={styles.input}
          {...PRIVATE_PROPS}
          rows={2}
          value={value}
          placeholder={placeholder}
          aria-label={placeholder}
          onChange={(event) => onChange(event.target.value)}
          onKeyDown={onKeyDown}
        />
        <div className={styles.tools}>
          <div className={styles.pick}>{tools}</div>
          <div className={styles.actions}>
            {meter}
            {running ? (
              <button type="button" className={styles.send} data-kind="stop" aria-label={m.stopAnswer} aria-busy={stopping ? true : undefined} onClick={() => !stopping && onStop()}>
                <Square size={10} fill="currentColor" aria-hidden="true" />
              </button>
            ) : null}
            {!running || queueable ? (
              <button type="button" className={styles.send} aria-label={running ? m.interject : m.send} disabled={!canSend} onClick={onSend}>
                <ArrowUp size={16} aria-hidden="true" />
              </button>
            ) : null}
          </div>
        </div>
      </div>
      {note !== undefined ? (
        <p className={styles.note}>{note}</p>
      ) : hint === undefined || hint === null || hint === "" ? null : (
        <p className={styles.note} aria-live="polite">
          {hint}
        </p>
      )}
    </div>
  );
}
