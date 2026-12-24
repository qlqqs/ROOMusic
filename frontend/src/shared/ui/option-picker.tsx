import { Check, ChevronDown } from "lucide-react";
import { type KeyboardEvent, type RefObject, useEffect, useId, useRef, useState } from "react";
import { useMessages } from "../i18n";
import { cx } from "../lib/class-names";
import { uiMessages } from "./messages";
import styles from "./option-picker.module.css";
import { Spinner } from "./spinner";

export type PickerOption = { value: string; /** 名称后面的灰色小字，例如模型的显示名。 */ hint?: string | undefined };

type OptionListProps = {
  /** 列表与输入框的读屏名。 */
  label: string;
  options: readonly PickerOption[];
  /** 当前值；空字符串对应 emptyLabel 那一项。 */
  value: string;
  /** 给了才有“空值”一项（例如“与对话相同”），选它得到空字符串。 */
  emptyLabel?: string | undefined;
  placeholder: string;
  /** 正在提交的值：这一项显示进行中，整个列表停用。 */
  busyValue?: string | null | undefined;
  disabled?: boolean;
  inputRef?: RefObject<HTMLInputElement | null> | undefined;
  onPick: (value: string) => void;
};

/**
 * 可搜索、可手填的单选列表：输入框筛选下面的选项，列表里没有的内容可以直接使用。
 * 焦点一直在输入框里，上下键移动，Enter 选中（combobox 加 listbox）。直接放在页面里，或由 OptionPicker 放进弹出层。
 */
export function OptionList({ label, options, value, emptyLabel, placeholder, busyValue = null, disabled = false, inputRef, onPick }: OptionListProps) {
  const m = useMessages(uiMessages);
  const id = useId();
  const list = useRef<HTMLUListElement>(null);
  const [query, setQuery] = useState("");
  const typed = query.trim();
  const needle = typed.toLowerCase();
  const matched = options.filter((option) => option.value.toLowerCase().includes(needle) || option.hint?.toLowerCase().includes(needle) === true);
  const items: { value: string; text: string; hint?: string | undefined }[] = [
    ...(emptyLabel !== undefined && typed === "" ? [{ value: "", text: emptyLabel }] : []),
    // 当前值不在选项里（手动填的）时也列出来。
    ...(typed === "" && value !== "" && !options.some((option) => option.value === value) ? [{ value, text: value }] : []),
    ...matched.map((option) => ({ value: option.value, text: option.value, hint: option.hint })),
    ...(typed !== "" && !options.some((option) => option.value === typed) ? [{ value: typed, text: m.useTyped(typed) }] : []),
  ];
  const [active, setActive] = useState(() => Math.max(0, items.findIndex((item) => item.value === value)));
  const at = Math.min(active, items.length - 1);
  const locked = disabled || busyValue !== null;

  useEffect(() => {
    // 只在列表里滚动，不带动页面。
    const box = list.current;
    const option = box?.children[at];
    if (box === null || !(option instanceof HTMLElement)) return;
    if (option.offsetTop < box.scrollTop) box.scrollTop = option.offsetTop;
    else if (option.offsetTop + option.offsetHeight > box.scrollTop + box.clientHeight) box.scrollTop = option.offsetTop + option.offsetHeight - box.clientHeight;
  }, [at]);

  const pick = (item: { value: string } | undefined) => {
    if (item !== undefined && !locked) onPick(item.value);
  };
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing) return;
    if (event.key === "Enter") {
      event.preventDefault();
      pick(items[at]);
    } else if ((event.key === "ArrowDown" || event.key === "ArrowUp") && items.length > 0) {
      event.preventDefault();
      setActive((at + (event.key === "ArrowDown" ? 1 : -1) + items.length) % items.length);
    }
  };

  return (
    <div className={styles.picker}>
      <input
        ref={inputRef}
        className={styles.input}
        role="combobox"
        aria-label={label}
        aria-expanded={items.length > 0}
        aria-controls={`${id}-list`}
        aria-activedescendant={items.length > 0 ? `${id}-${at}` : undefined}
        aria-autocomplete="list"
        autoComplete="off"
        spellCheck={false}
        placeholder={placeholder}
        value={query}
        readOnly={busyValue !== null}
        disabled={disabled}
        onChange={(event) => {
          setQuery(event.target.value);
          setActive(0);
        }}
        onKeyDown={onKeyDown}
      />
      <ul ref={list} id={`${id}-list`} role="listbox" aria-label={label} aria-busy={busyValue !== null ? true : undefined} className={styles.list} hidden={items.length === 0}>
        {items.map((item, index) => (
          <li
            key={`${item.value}:${item.text}`}
            id={`${id}-${index}`}
            role="option"
            aria-selected={item.value === value}
            aria-disabled={locked ? true : undefined}
            data-active={index === at ? "" : undefined}
            className={styles.option}
            // 焦点留在输入框里。
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => pick(item)}
          >
            <span className={styles.text}>{item.text}</span>
            {item.hint === undefined || item.hint === item.value ? null : <span className={styles.hint}>{item.hint}</span>}
            {busyValue === item.value ? <Spinner /> : item.value === value ? <Check size={16} aria-hidden="true" /> : null}
          </li>
        ))}
      </ul>
    </div>
  );
}

type OptionPickerProps = Omit<OptionListProps, "inputRef"> & {
  /** 还没有值、也没有 emptyLabel 时按钮上的文字。 */
  unset?: string | undefined;
  describedBy?: string | undefined;
};

/** 下拉形式的 OptionList：按钮显示当前值，点开是带搜索框的列表，选中即关闭并把焦点还给按钮。 */
export function OptionPicker({ unset = "", describedBy, ...listProps }: OptionPickerProps) {
  const { label, value, emptyLabel, busyValue = null, disabled = false, onPick } = listProps;
  const m = useMessages(uiMessages);
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const popover = useRef<HTMLDivElement>(null);
  const busy = busyValue !== null;
  const shown = busyValue ?? value;
  const text = shown === "" ? (emptyLabel ?? unset) : shown;

  useEffect(() => {
    if (!open) return;
    input.current?.focus({ preventScroll: true });
    popover.current?.scrollIntoView?.({ block: "nearest" });
    const dismiss = (event: PointerEvent) => {
      if (event.target instanceof Node && root.current?.contains(event.target) !== true) setOpen(false);
    };
    document.addEventListener("pointerdown", dismiss);
    return () => document.removeEventListener("pointerdown", dismiss);
  }, [open]);

  const close = () => {
    setOpen(false);
    trigger.current?.focus();
  };
  return (
    <div
      ref={root}
      className={styles.root}
      onKeyDown={(event) => {
        if (open && event.key === "Escape") {
          event.preventDefault();
          close();
        }
      }}
      onBlur={(event) => {
        if (event.relatedTarget instanceof Node && !event.currentTarget.contains(event.relatedTarget)) setOpen(false);
      }}
    >
      <button
        ref={trigger}
        type="button"
        className={cx(styles.trigger, shown === "" && styles.unset)}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={m.labelValue(label, text)}
        aria-describedby={describedBy}
        aria-busy={busy ? true : undefined}
        // 提交中不用 disabled：选中后焦点刚还给这个按钮，停用会让浏览器丢掉焦点。
        aria-disabled={busy ? true : undefined}
        disabled={disabled && !busy}
        onClick={() => {
          if (!busy) setOpen(!open);
        }}
        onKeyDown={(event) => {
          if (!open && !busy && event.key === "ArrowDown") {
            event.preventDefault();
            setOpen(true);
          }
        }}
      >
        <span className={styles.value}>{text}</span>
        {busy ? <Spinner /> : <ChevronDown size={16} aria-hidden="true" />}
      </button>
      {open ? (
        <div ref={popover} className={styles.popover}>
          <OptionList
            {...listProps}
            inputRef={input}
            onPick={(next) => {
              close();
              if (next !== value) onPick(next);
            }}
          />
        </div>
      ) : null}
    </div>
  );
}
