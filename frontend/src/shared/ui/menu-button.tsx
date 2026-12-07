import { Fragment, useEffect, useId, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { Button } from "./button";
import { useTooltip } from "./tooltip";
import styles from "./menu-button.module.css";
import { PRIVATE_PROPS } from "../diagnostics";

/**
 * group：相邻且 group 相同的项为一组，组与组之间画分隔线；组名不为空时在组首显示组标题（不可聚焦，方向键跳过）。
 * 不给 group 的项都在同一个无名组里，旧的调用方不受影响。破坏性的项（danger）与前面的项之间也画分隔线，不需要组名。
 * untitledGroup：这一组只用分隔线与相邻的组分开，不显示组标题（group 只用来区分组）。
 * hint：项右侧的灰色小字（例如“前往艺人”后面的艺人名），是菜单项名称的一部分。
 * description：项名下面一行灰色的说明（例如管家的模式说明），也是菜单项名称的一部分。
 */
export type MenuAction = {
  id: string;
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  icon?: ReactNode;
  group?: string;
  untitledGroup?: boolean;
  hint?: string;
  description?: string;
  /** 破坏性操作（停用、删除）：文字与图标用警示色，放在菜单最后一组。 */
  danger?: boolean;
};

/**
 * 一行单选（头像菜单的「外观」）：左边是名称，右边一排图标，每个是 menuitemradio，名称在读屏名与悬停提示里。
 * 点选立即生效、菜单不关闭；上下键与其他项一样经过每个图标，左右键在这一排里移动。
 */
export type MenuChoice = {
  kind: "choice";
  id: string;
  label: string;
  group?: string;
  untitledGroup?: boolean;
  options: readonly { value: string; label: string; icon: ReactNode }[];
  value: string;
  onChange: (value: string) => void;
};

type MenuEntry = MenuAction | MenuChoice;

/** 把相邻、group 相同且同为（或同不为）破坏性的项归成一段。 */
function groupActions(actions: readonly MenuEntry[]): { name: string; titled: boolean; danger: boolean; actions: MenuEntry[] }[] {
  const groups: { name: string; titled: boolean; danger: boolean; actions: MenuEntry[] }[] = [];
  for (const action of actions) {
    const name = action.group ?? "";
    const danger = !("kind" in action) && action.danger === true;
    const last = groups.at(-1);
    if (last !== undefined && last.name === name && last.danger === danger) last.actions.push(action);
    else groups.push({ name, titled: name !== "" && action.untitledGroup !== true, danger, actions: [action] });
  }
  return groups;
}

type MenuOptions = {
  /** 菜单的可访问名称。 */
  label: string;
  actions: readonly MenuEntry[];
  /** 菜单在触发器下方（默认）还是上方弹出；侧栏底部的按钮用上方。 */
  placement?: "below" | "above";
  /** 菜单与触发器同宽（至少 200px）；默认固定宽度。 */
  matchTriggerWidth?: boolean;
  /** 菜单底部一行不可聚焦的小字（例如快捷键提示）；只是视觉提示，读屏不读。 */
  footer?: ReactNode;
  /** 菜单项是私人内容（管家会话标题）：页面诊断的文字与截图里遮挡。 */
  private?: boolean;
};

type MenuTriggerProps = {
  ref: RefObject<HTMLButtonElement | null>;
  "aria-haspopup": "menu";
  "aria-expanded": boolean;
  "aria-controls": string | undefined;
  onClick: () => void;
  onKeyDown: (event: KeyboardEvent<HTMLButtonElement>) => void;
};

type Position = { style: CSSProperties; container: Element };

/** 在指定位置打开（右键菜单）：point 是视口坐标，anchor 是菜单所属的元素（通常是曲目行）；关闭后焦点回到打开前的元素。 */
export type OpenMenuAt = (point: { x: number; y: number }, anchor: HTMLElement) => void;

/**
 * 菜单的状态、键盘与浮层；触发器由调用方渲染，把 triggerProps 展开到一个按钮上。
 * 浮层渲染到触发器所在的模态 <dialog> 里（没有时是 body）：模态对话框之外的内容是惰性的，放在 body 上就点不到。
 * 浮在文档层也避免被曲目分段的 content-visibility 裁切。
 */
export function useMenu({ label, actions, placement = "below", matchTriggerWidth = false, footer, private: privateItems = false }: MenuOptions): { triggerProps: MenuTriggerProps; menu: ReactNode; open: boolean; openAt: OpenMenuAt } {
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  // 按坐标打开时：菜单锚在哪个元素上（滚动移动它就关闭），关闭后焦点回到哪里。按触发器打开时两者都是空的。
  const anchorElement = useRef<HTMLElement | null>(null);
  const restoreTo = useRef<HTMLElement | null>(null);
  const menu = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState<Position | null>(null);
  const first = useRef<"first" | "last">("first");
  const items = () => Array.from(menu.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);
  function close(restore = true) {
    setPosition(null);
    if (restore) (restoreTo.current ?? trigger.current)?.focus();
  }
  function openAt(point: { x: number; y: number }, anchor: HTMLElement) {
    const width = 240;
    anchorElement.current = anchor;
    const active = document.activeElement;
    // 已经打开时再次触发（键盘菜单键后浏览器补发的 contextmenu）：焦点已在菜单里，沿用原来的归还目标。
    if (!(active instanceof Node && menu.current?.contains(active))) restoreTo.current = active instanceof HTMLElement && active !== document.body ? active : anchor;
    first.current = "first";
    const left = Math.max(8, Math.min(point.x, window.innerWidth - width - 8));
    setPosition({ style: { left, top: point.y }, container: anchor.closest("dialog") ?? document.body });
  }
  function open(edge: "first" | "last" = "first") {
    const element = trigger.current;
    if (element === null) return;
    anchorElement.current = null;
    restoreTo.current = null;
    const rect = element.getBoundingClientRect();
    first.current = edge;
    const width = matchTriggerWidth ? Math.min(Math.max(rect.width, 200), window.innerWidth - 16) : 240;
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
    const style: CSSProperties =
      placement === "above"
        ? { left, bottom: window.innerHeight - rect.top + 4, maxHeight: Math.max(rect.top - 8, 0) }
        : { left, top: rect.bottom + 4 };
    if (matchTriggerWidth) style.width = width;
    setPosition({ style, container: element.closest("dialog") ?? document.body });
  }
  useEffect(() => {
    if (position === null) return;
    const buttons = items();
    const rect = menu.current?.getBoundingClientRect();
    if ((placement === "below" || anchorElement.current !== null) && rect !== undefined && rect.bottom > window.innerHeight - 8) {
      menu.current?.style.setProperty("top", `${Math.max(8, window.innerHeight - rect.height - 8)}px`);
    }
    if (menu.current !== null) menu.current.scrollTop = first.current === "last" ? menu.current.scrollHeight : 0;
    // 先把菜单移入视口，再聚焦；靠底边打开时不触发页面滚动，否则滚动监听会立即把菜单关闭。
    (first.current === "last" ? buttons.at(-1) : buttons[0])?.focus({ preventScroll: true });
    const anchorOf = () => (anchorElement.current ?? trigger.current)?.getBoundingClientRect();
    const anchor = anchorOf();
    const dismiss = (event: PointerEvent) => {
      if (event.target instanceof Node && !menu.current?.contains(event.target) && !trigger.current?.contains(event.target)) setPosition(null);
    };
    const resized = () => setPosition(null);
    const moved = () => {
      const current = anchorOf();
      // 点按前浏览器把触发器滚入视口的 scroll 事件可能迟到；只有打开后锚点真的移动才关闭，菜单内部滚动也不关闭。
      if (current?.top !== anchor?.top || current?.left !== anchor?.left) setPosition(null);
    };
    document.addEventListener("pointerdown", dismiss);
    window.addEventListener("resize", resized);
    document.addEventListener("scroll", moved, true);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      window.removeEventListener("resize", resized);
      document.removeEventListener("scroll", moved, true);
    };
  }, [position, placement]);
  function onMenuKey(event: KeyboardEvent) {
    const buttons = items();
    const at = buttons.findIndex((button) => button === document.activeElement);
    let next: HTMLButtonElement | undefined;
    if (event.key === "ArrowDown") next = buttons[(at + 1) % buttons.length];
    else if (event.key === "ArrowUp") next = buttons[(at - 1 + buttons.length) % buttons.length];
    else if (event.key === "Home") next = buttons[0];
    else if (event.key === "End") next = buttons.at(-1);
    else if (event.key === "Escape") { event.preventDefault(); close(); return; }
    else if (event.key === "Tab") { close(); return; }
    else if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
      // 只在单选一行里左右移动，到两端停住；其他项上左右键不处理。
      const row = Array.from(document.activeElement?.closest("[data-choice]")?.querySelectorAll<HTMLButtonElement>("button") ?? []);
      next = row[row.findIndex((button) => button === document.activeElement) + (event.key === "ArrowRight" ? 1 : -1)];
      if (row.length === 0 || next === undefined) return;
    }
    else return;
    event.preventDefault();
    next?.focus();
  }
  const triggerProps: MenuTriggerProps = {
    ref: trigger,
    "aria-haspopup": "menu",
    "aria-expanded": position !== null,
    "aria-controls": position === null ? undefined : id,
    onClick: () => (position === null ? open() : close()),
    onKeyDown: (event) => {
      if (["ArrowDown", "ArrowUp", "Enter", " "].includes(event.key)) { event.preventDefault(); open(event.key === "ArrowUp" ? "last" : "first"); }
    },
  };
  const item = (entry: MenuEntry) => "kind" in entry ? <ChoiceRow key={entry.id} choice={entry} /> : actionItem(entry);
  const actionItem = (action: MenuAction) => <button type="button" key={action.id} className={styles.item} role="menuitem" tabIndex={-1} disabled={action.disabled} data-icon={action.icon === undefined ? undefined : ""} data-danger={action.danger ? "" : undefined} data-hint={action.hint === undefined ? undefined : ""} onClick={() => { close(); action.onSelect(); }}>
    {action.icon === undefined ? null : <span className={styles.icon} aria-hidden="true">{action.icon}</span>}
    {action.description === undefined ? action.hint === undefined ? action.label : <span className={styles.label}>{action.label}</span> : <span className={styles.text}><span>{action.label}</span>{" "}<span className={styles.description}>{action.description}</span></span>}
    {/* 空格让可访问名称是“前往艺人 某某”而不是连在一起；弹性容器里只有空白的文字不占位。 */}
    {action.hint === undefined ? null : <>{" "}<span className={styles.hint}>{action.hint}</span></>}
  </button>;
  // 有名字的组用 role="group" 包起来，组标题是它的名称；无名组的项直接放在菜单里，与没有分组时的结构相同。
  const content = position === null ? null : createPortal(<div id={id} ref={menu} role="menu" aria-label={label} className={styles.menu} style={position.style} onKeyDown={onMenuKey} {...(privateItems ? PRIVATE_PROPS : {})}>
    {groupActions(actions).map((group, index, groups) => <Fragment key={`${index}:${group.name}`}>
      {index === 0 ? null : <div role="separator" className={styles.separator} />}
      {/* 同名组里的破坏性项另起一段，不再重复组标题。 */}
      {!group.titled || groups[index - 1]?.name === group.name ? group.actions.map(item) : <div role="group" aria-labelledby={`${id}-group-${index}`} className={styles.group}>
        <div aria-hidden="true" id={`${id}-group-${index}`} className={styles.groupTitle}>{group.name}</div>
        {group.actions.map(item)}
      </div>}
    </Fragment>)}
    {footer === undefined ? null : <div aria-hidden="true" className={styles.footer}>{footer}</div>}
  </div>, position.container);
  return { triggerProps, menu: content, open: position !== null, openAt };
}

function ChoiceRow({ choice }: { choice: MenuChoice }) {
  return <div role="group" aria-label={choice.label} className={styles.choice} data-choice="">
    <span aria-hidden="true" className={styles.choiceLabel}>{choice.label}</span>
    <span className={styles.choiceOptions}>
      {choice.options.map((option) => <ChoiceOption key={option.value} option={option} checked={option.value === choice.value} onSelect={() => choice.onChange(option.value)} />)}
    </span>
  </div>;
}

function ChoiceOption({ option, checked, onSelect }: { option: MenuChoice["options"][number]; checked: boolean; onSelect: () => void }) {
  const tip = useTooltip(option.label);
  return <>
    <button type="button" className={styles.choiceOption} data-icon="" role="menuitemradio" aria-checked={checked} aria-label={option.label} tabIndex={-1} onClick={onSelect} {...tip.triggerProps}>{option.icon}</button>
    {tip.tooltip}
  </>;
}

/** iconOnly 时触发器只显示图标（必须给 icon），label 作为读屏名和悬停提示。 */
export function MenuButton({ label, icon, iconOnly = false, actions, disabled = false, placement }: { label: string; icon?: ReactNode; iconOnly?: boolean; actions: readonly MenuEntry[]; disabled?: boolean; placement?: "below" | "above" }) {
  const menu = useMenu({ label, actions, ...(placement === undefined ? {} : { placement }) });
  return <>
    {iconOnly ? <Button {...menu.triggerProps} variant="icon" icon={icon} label={label} disabled={disabled} /> : <Button {...menu.triggerProps} icon={icon} disabled={disabled}>{label}</Button>}
    {menu.menu}
  </>;
}
