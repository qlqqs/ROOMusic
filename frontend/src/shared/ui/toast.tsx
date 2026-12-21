import { CircleAlert, CircleCheck, Info, TriangleAlert, X } from "lucide-react";
import { createContext, useContext, useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { describeError, type FailureContext } from "../api";
import { useMessages } from "../i18n";
import { Button } from "./button";
import { RequestIdButton } from "./notice";
import styles from "./toast.module.css";
import { uiMessages } from "./messages";

export type ToastTone = "success" | "info" | "warning" | "error";

export type ToastInput = {
  tone?: ToastTone;
  title?: string;
  message: ReactNode;
  /** 后端或客户端的请求 ID：行尾的图标按钮复制（同行内提示）。 */
  requestId?: string | null;
  /** 下一步：撤销、重试或打开某页的按钮与链接。 */
  action?: ReactNode;
  /** 同一 key 的新提示替换旧的（同一组命令的结果只留最新一条）。 */
  key?: string;
  /** 停留的毫秒数；null 是不自动消失。缺省：失败与警告不自动消失，有下一步的 8 秒，其余 4 秒。 */
  duration?: number | null;
};

type ToastItem = ToastInput & { id: string; version: number };

export type Toaster = {
  /** 弹出一条提示，返回它的编号。 */
  show: (input: ToastInput) => string;
  /** 换掉一条提示的内容（例如“撤销”之后写结果），重新计时；已经关掉时不再弹出。 */
  replace: (id: string, input: ToastInput) => void;
  dismiss: (id: string) => void;
  /** 关掉全部提示：会话结束时用，上一位用户的提示不留给下一位。 */
  clear: () => void;
};

const MAX_TOASTS = 3;

/** 提示的存储：每个应用一份，不放在模块里，测试之间互不影响。 */
function createToastStore() {
  let items: readonly ToastItem[] = [];
  let next = 0;
  const listeners = new Set<() => void>();
  const emit = () => listeners.forEach((listener) => listener());
  const toaster: Toaster = {
    show(input) {
      const existing = input.key === undefined ? undefined : items.find((item) => item.key === input.key);
      const id = existing?.id ?? `toast-${++next}`;
      const item: ToastItem = { ...input, id, version: (existing?.version ?? 0) + 1 };
      items = [...items.filter((other) => other.id !== id), item].slice(-MAX_TOASTS);
      emit();
      return id;
    },
    replace(id, input) {
      const existing = items.find((item) => item.id === id);
      if (existing === undefined) return;
      items = items.map((item) => (item.id === id ? { ...input, ...(existing.key === undefined ? {} : { key: existing.key }), id, version: existing.version + 1 } : item));
      emit();
    },
    dismiss(id) {
      if (!items.some((item) => item.id === id)) return;
      items = items.filter((item) => item.id !== id);
      emit();
    },
    clear() {
      if (items.length === 0) return;
      items = [];
      emit();
    },
  };
  return {
    toaster,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    snapshot: () => items,
  };
}

type ToastStore = ReturnType<typeof createToastStore>;

const ToastStoreContext = createContext<ToastStore | null>(null);

/** 应用根部持有提示的存储；显示区（ToastViewport）放在路由里，提示里的链接才能用。 */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [store] = useState(createToastStore);
  return <ToastStoreContext.Provider value={store}>{children}</ToastStoreContext.Provider>;
}

function useToastStore(): ToastStore {
  const store = useContext(ToastStoreContext);
  if (store === null) throw new Error("useToast 需要放在 ToastProvider 里");
  return store;
}

/** 弹出、替换与关闭顶部的短时提示。 */
export function useToast(): Toaster {
  return useToastStore().toaster;
}

/**
 * 结果出现时弹出一次提示：trigger 换成新的值（例如命令状态对象）时调用 build，返回 null 不弹。
 * 同一个结果不会因为重新渲染再弹一次。
 */
export function useResultToast(trigger: unknown, build: () => ToastInput | null) {
  const toaster = useToast();
  const emit = useEffectEvent(() => {
    const input = build();
    if (input !== null) toaster.show(input);
  });
  useEffect(() => {
    emit();
  }, [trigger]);
}

/** 写操作（useMutation 的结果）的状态：status 与这次提交的时间，同一次提交只弹一次。 */
type MutationLike<TData> = { status: "idle" | "pending" | "success" | "error"; submittedAt: number; data: TData | undefined; error: unknown };

type MutationToastOptions<TData> = {
  /** 成功时的提示（文字或完整的提示）；不给时成功不弹。 */
  success?: ((data: TData) => ToastInput | string | null) | ToastInput | string;
  /** 失败时的标题与错误码文案；false 是失败不弹（例如失败已经在对话框里显示）。 */
  failure?: { title?: string; context?: FailureContext; messages?: Readonly<Record<string, string>>; action?: ReactNode } | false;
  /** 同一 key 的新提示替换旧的。 */
  key?: string;
};

/** 请求失败的提示：与行内错误同一份文案规则，不自动消失。 */
export function failureToast(error: unknown, options: { title?: string; context?: FailureContext; messages?: Readonly<Record<string, string>>; key?: string; action?: ReactNode } = {}): ToastInput {
  const description = describeError(error, { ...(options.context === undefined ? {} : { context: options.context }), ...(options.messages === undefined ? {} : { messages: options.messages }) });
  return {
    tone: "error",
    message: description.message,
    requestId: description.requestId,
    ...(options.title === undefined ? {} : { title: options.title }),
    ...(options.key === undefined ? {} : { key: options.key }),
    ...(options.action === undefined ? {} : { action: options.action }),
  };
}

/** 写操作的结果弹在顶部：成功几秒后消失，失败不自动消失。 */
export function useMutationToast<TData>(mutation: MutationLike<TData>, { success, failure = {}, key }: MutationToastOptions<TData>) {
  const withKey = (input: ToastInput): ToastInput => (key === undefined ? input : { ...input, key });
  useResultToast(`${mutation.status}:${mutation.submittedAt}`, () => {
    if (mutation.status === "success" && success !== undefined) {
      const result = typeof success === "function" ? success(mutation.data as TData) : success;
      if (result === null) return null;
      return withKey(typeof result === "string" ? { tone: "success", message: result } : result);
    }
    if (mutation.status === "error" && failure !== false) return failureToast(mutation.error, { context: "write", ...failure, ...(key === undefined ? {} : { key }) });
    return null;
  });
}

type ToastItemControls = { id: string; dismiss: () => void; replace: (input: ToastInput) => void };

const ToastItemContext = createContext<ToastItemControls | null>(null);

/** 提示里的按钮（撤销、重试）拿到自己所在的这条提示：完成后换成结果或关掉。 */
export function useToastItem(): ToastItemControls {
  const item = useContext(ToastItemContext);
  if (item === null) throw new Error("useToastItem 只能用在提示的下一步里");
  return item;
}

/**
 * 提示里的按钮外观：一行里的小按钮，第一个实心，其后的和链接是淡色文字按钮。
 * 不关提示，适合做完后用 useToastItem 把提示换成结果的按钮（如撤销操作）。
 */
export function ToastAction({ onClick, busy = false, icon, children }: { onClick: () => void; busy?: boolean; icon?: ReactNode; children: ReactNode }) {
  return (
    <button
      type="button"
      className={styles.actionButton}
      aria-busy={busy ? true : undefined}
      onClick={() => {
        if (!busy) onClick();
      }}
    >
      {icon}
      {children}
    </button>
  );
}

/**
 * 提示里的按钮（撤销、重试、扫描）：先关掉所在的提示再做，新的结果另弹一条。
 * 同一个按钮也用在对话框的行内提示里，那里没有提示可关，按普通按钮显示。
 */
export function ToastButton({ onClick, variant, icon, children }: { onClick: () => void; variant?: "primary" | "secondary"; icon?: ReactNode; children: ReactNode }) {
  const toast = useContext(ToastItemContext);
  if (toast !== null) {
    return (
      <ToastAction
        {...(icon === undefined ? {} : { icon })}
        onClick={() => {
          toast.dismiss();
          onClick();
        }}
      >
        {children}
      </ToastAction>
    );
  }
  return (
    <Button {...(variant === undefined ? {} : { variant })} {...(icon === undefined ? {} : { icon })} onClick={onClick}>
      {children}
    </Button>
  );
}

const icons = { info: Info, success: CircleCheck, warning: TriangleAlert, error: CircleAlert } as const;

/** 收起时后面每条露出的高度与缩小比例；展开时相邻两条的间距。 */
const PEEK = 10;
const SHRINK = 0.05;
const GAP = 8;

function durationOf(item: ToastItem): number | null {
  if (item.duration !== undefined) return item.duration;
  const tone = item.tone ?? "info";
  if (tone === "error" || tone === "warning") return null;
  return item.action === undefined ? 4000 : 8000;
}

/**
 * 顶部居中的短时提示，最多同时三条：最新的在最前面，旧的缩小叠在后面只露一条边；
 * 鼠标移上去或焦点进来时整摞展开，这时所有提示都不走时间。成功与说明几秒后自动消失；
 * 失败与警告不自动消失，带关闭。不占页面位置：浮在内容上面。失败用 role="alert" 立即播报，其余用 role="status"。
 * top 是放在整摞上方的常驻内容（连接胶囊），和提示同在浏览器顶层，模态对话框挡不住。
 */
export function ToastViewport({ top = null }: { top?: ReactNode }) {
  const store = useToastStore();
  const items = useSyncExternalStore(store.subscribe, store.snapshot, store.snapshot);
  if (items.length === 0 && top === null) return null;
  return <ToastLayer items={items} toaster={store.toaster} top={top} />;
}

function ToastLayer({ items, toaster, top }: { items: readonly ToastItem[]; toaster: Toaster; top: ReactNode }) {
  const m = useMessages(uiMessages);
  const viewport = useRef<HTMLElement>(null);
  const hasTop = top !== null;
  // 提示放进浏览器的顶层（手动 popover），打开着的模态对话框（例如窄屏的整屏搜索层）盖不住它；
  // 每来一条新提示重新放一次，排到这期间打开的对话框上面。不支持 popover 的浏览器照旧靠 z-index。
  useLayoutEffect(() => {
    const element = viewport.current;
    if (element === null || typeof element.showPopover !== "function") return;
    // 属性只在支持时加：带 popover 属性却没打开的元素会被隐藏。
    if (!element.hasAttribute("popover")) element.setAttribute("popover", "manual");
    if (element.matches(":popover-open")) element.hidePopover();
    element.showPopover();
  }, [items, hasTop]);
  const [expanded, setExpanded] = useState(false);
  // 全部关掉时收起，下一条从收起状态开始（提示在指针下消失时不一定有离开事件）。
  if (items.length === 0 && expanded) setExpanded(false);
  return (
    <section
      ref={viewport}
      className={styles.viewport}
      aria-label={m.notifications}
      onPointerEnter={() => setExpanded(true)}
      onPointerLeave={() => setExpanded(false)}
      onFocus={() => setExpanded(true)}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setExpanded(false);
      }}
    >
      {hasTop ? <div className={styles.top}>{top}</div> : null}
      {items.length === 0 ? null : <ToastStack items={items} toaster={toaster} expanded={expanded} />}
    </section>
  );
}

function ToastStack({ items, toaster, expanded }: { items: readonly ToastItem[]; toaster: Toaster; expanded: boolean }) {
  const [heights, setHeights] = useState<Readonly<Record<string, number>>>({});
  const onHeight = useMemo(() => (id: string, height: number) => setHeights((current) => (current[id] === height ? current : { ...current, [id]: height })), []);
  const shown = [...items].reverse();
  const front = shown[0] === undefined ? undefined : heights[shown[0].id];
  // 展开时每条的位置：前面各条的高度加间距。
  const offsets = shown.map((_, index) => shown.slice(0, index).reduce((sum, other) => sum + (heights[other.id] ?? 0) + GAP, 0));
  return (
    <div className={styles.stack}>
      {shown.map((item, index) => (
        <Toast key={item.id} item={item} toaster={toaster} stack={{ index, count: shown.length, offset: offsets[index] ?? 0, front }} expanded={expanded} onHeight={onHeight} />
      ))}
    </div>
  );
}

type StackPlace = { index: number; count: number; offset: number; front: number | undefined };

function Toast({ item, toaster, stack, expanded, onHeight }: { item: ToastItem; toaster: Toaster; stack: StackPlace; expanded: boolean; onHeight: (id: string, height: number) => void }) {
  const m = useMessages(uiMessages);
  const tone = item.tone ?? "info";
  const Icon = icons[tone];
  const [mounted, setMounted] = useState(false);
  const content = useRef<HTMLDivElement>(null);
  const duration = durationOf(item);
  const remaining = useRef<number | null>(duration);
  const startedAt = useRef(0);
  const controls = useMemo<ToastItemControls>(
    () => ({ id: item.id, dismiss: () => toaster.dismiss(item.id), replace: (input) => toaster.replace(item.id, input) }),
    [item.id, toaster],
  );

  useEffect(() => {
    const frame = window.requestAnimationFrame(() => setMounted(true));
    return () => window.cancelAnimationFrame(frame);
  }, []);

  // 量内容的高度（含边框），叠放与展开都按它排；jsdom 没有 ResizeObserver，只量一次。
  useLayoutEffect(() => {
    const node = content.current;
    if (node === null) return;
    const measure = () => onHeight(item.id, node.getBoundingClientRect().height + 2);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, [item.id, onHeight]);

  // 换了内容（version 变化）重新计时。
  useEffect(() => {
    remaining.current = duration;
  }, [item.version, duration]);

  useEffect(() => {
    if (item.requestId) console.info(`请求 ID：${item.requestId}`);
  }, [item.requestId]);

  useEffect(() => {
    const left = remaining.current;
    if (expanded || left === null) return;
    startedAt.current = Date.now();
    const timer = window.setTimeout(() => toaster.dismiss(item.id), left);
    return () => {
      window.clearTimeout(timer);
      remaining.current = Math.max(0, left - (Date.now() - startedAt.current));
    };
  }, [expanded, item.id, item.version, toaster]);

  const behind = !expanded && stack.index > 0;
  const transform = !mounted
    ? "translateY(-12px) scale(0.98)"
    : expanded
      ? `translateY(${stack.offset}px)`
      : `translateY(${stack.index * PEEK}px) scale(${1 - stack.index * SHRINK})`;

  return (
    <ToastItemContext.Provider value={controls}>
      <div
        className={styles.toast}
        data-tone={tone}
        data-behind={behind ? "" : undefined}
        data-sticky={duration === null ? "" : undefined}
        role={tone === "error" ? "alert" : "status"}
        style={{
          transform,
          opacity: mounted ? 1 : 0,
          zIndex: stack.count - stack.index,
          ...(behind && stack.front !== undefined ? { height: stack.front } : {}),
        }}
      >
        <div ref={content} className={styles.content}>
          <Icon className={styles.icon} size={18} aria-hidden="true" />
          <div className={styles.text}>
            {item.title === undefined ? null : <p className={styles.title}>{item.title}</p>}
            <div className={styles.message}>{item.message}</div>
          </div>
          {item.requestId || item.action !== undefined ? (
            <div className={styles.actions}>
              {item.action}
              {item.requestId ? <RequestIdButton requestId={item.requestId} /> : null}
            </div>
          ) : null}
          <span className={styles.close}>
            <Button variant="icon" icon={<X size={16} />} label={m.dismiss} onClick={controls.dismiss} />
          </span>
        </div>
      </div>
    </ToastItemContext.Provider>
  );
}
