import { messagesFor } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 清单的步骤：必做的音乐目录、开始听，可选的管家模型、自动整理。 */
export type StepKey = "library" | "listen" | "steward" | "curation";

/** 行尾的去处：添加目录、查看目录与扫描、去听（专辑页与第三方客户端）、管家设置、自动整理设置。完成的步骤没有去处。 */
export type StepAction = "add-root" | "view-library" | "listen" | "steward" | "curation";

export type GettingStartedStep = { key: StepKey; done: boolean; status: string; action: StepAction | null };

export type GettingStartedInput = {
  /** 目录数（含停用的），以及正在运行的扫描（没有时为 null）。 */
  library: { roots: number; scan: { percent: number | null; stopping: boolean } | null };
  albums: number;
  /** 当前用户有过任意播放（网页或第三方客户端）。 */
  listened: boolean;
  /** 已接上管家模型（密钥要重填、模型不支持工具也算接上）。 */
  stewardConfigured: boolean;
  /** 自动整理：现在是否打开，是否打开过（enabled_at 不为空；打开过又关掉仍算做过这一步）。 */
  curation: { enabled: boolean; everEnabled: boolean };
};

function libraryStep({ library, albums }: GettingStartedInput): GettingStartedStep {
  const m = messagesFor(routeMessages);
  if (library.roots > 0 && albums > 0) {
    return { key: "library", done: true, status: m.libraryReady(library.roots, albums), action: null };
  }
  if (library.roots === 0) return { key: "library", done: false, status: m.noFolders, action: "add-root" };
  const scan = library.scan;
  if (scan !== null) {
    const status = scan.stopping ? m.stoppingScan : scan.percent === null ? m.preparingScan : m.scanning(scan.percent);
    return { key: "library", done: false, status, action: null };
  }
  return { key: "library", done: false, status: m.noAlbumsYet, action: "view-library" };
}

/** 开始听：听过即完成；音乐目录还没就绪时只写说明，不给去处。 */
function listenStep(input: GettingStartedInput, libraryDone: boolean): GettingStartedStep {
  const m = messagesFor(routeMessages);
  if (input.listened) return { key: "listen", done: true, status: m.listenDone, action: null };
  return libraryDone
    ? { key: "listen", done: false, status: m.listenPitch, action: "listen" }
    : { key: "listen", done: false, status: m.listenWaiting, action: null };
}

export type GettingStartedSteps = { required: GettingStartedStep[]; optional: GettingStartedStep[] };

/**
 * 概览“开始使用”清单：必做的音乐目录（有目录且扫出了专辑）与开始听（听过），可选的管家模型（已接上）与自动整理（打开过）。
 * 剩余步数与清单是否出现只看必做两步；可选项不设置也能听歌。完成的步骤留在原位打勾，不移走，剩余步数变化时其他行不跳动。
 */
export function gettingStartedSteps(input: GettingStartedInput): GettingStartedSteps {
  const m = messagesFor(routeMessages);
  const library = libraryStep(input);
  const required = [library, listenStep(input, library.done)];
  const optional: GettingStartedStep[] = [
    input.stewardConfigured
      ? { key: "steward", done: true, status: m.stewardConnected, action: null }
      : { key: "steward", done: false, status: m.stewardPitch, action: "steward" },
    input.curation.everEnabled
      ? { key: "curation", done: true, status: input.curation.enabled ? m.curationOn : m.curationOff, action: null }
      : { key: "curation", done: false, status: m.curationPitch, action: "curation" },
  ];
  return { required, optional };
}

/** 收起状态的本地键：按用户区分；只是这个浏览器上这位查看者的便利，不是要可靠保存的状态。 */
function storageKey(userId: string): string {
  return `roomusic.overview.getting-started.${userId}`;
}

/** 这位用户是否在这个浏览器上收起过清单。存储不可用（隐私模式、被禁用）时当作没有收起。 */
export function readCollapsed(userId: string): boolean {
  try {
    return window.localStorage.getItem(storageKey(userId)) === "collapsed";
  } catch {
    return false;
  }
}

/** 记下收起或展开；存储不可用时什么都不做（这次会话里由调用方的状态决定）。 */
export function writeCollapsed(userId: string, collapsed: boolean): void {
  try {
    if (collapsed) window.localStorage.setItem(storageKey(userId), "collapsed");
    else window.localStorage.removeItem(storageKey(userId));
  } catch {
    // 存储不可用：只在这次会话里生效。
  }
}
