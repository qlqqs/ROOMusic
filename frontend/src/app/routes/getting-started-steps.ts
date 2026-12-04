import { formatCount } from "../../shared/lib/number";

/** 清单的三步，按做的顺序。 */
export type StepKey = "library" | "steward" | "curation";

/** 行尾的去处：添加目录、查看目录与扫描、管家设置、自动整理设置。完成的步骤没有去处。 */
export type StepAction = "add-root" | "view-library" | "steward" | "curation";

export type GettingStartedStep = { key: StepKey; done: boolean; status: string; action: StepAction | null };

export type GettingStartedInput = {
  /** 目录数（含停用的），以及正在运行的扫描（没有时为 null）。 */
  library: { roots: number; scan: { percent: number | null; stopping: boolean } | null };
  albums: number;
  /** 已接上管家模型（密钥要重填、模型不支持工具也算接上）。 */
  stewardConfigured: boolean;
  /** 自动整理：现在是否打开，是否打开过（enabled_at 不为空；打开过又关掉仍算做过这一步）。 */
  curation: { enabled: boolean; everEnabled: boolean };
};

function libraryStep({ library, albums }: GettingStartedInput): GettingStartedStep {
  if (library.roots > 0 && albums > 0) {
    return { key: "library", done: true, status: `${formatCount(library.roots)} 个目录，${formatCount(albums)} 张专辑`, action: null };
  }
  if (library.roots === 0) return { key: "library", done: false, status: "还没有音乐目录", action: "add-root" };
  const scan = library.scan;
  if (scan !== null) {
    const status = scan.stopping ? "正在停止扫描" : scan.percent === null ? "正在准备扫描" : `正在扫描 ${scan.percent}%`;
    return { key: "library", done: false, status, action: null };
  }
  return { key: "library", done: false, status: "还没有扫到专辑", action: "view-library" };
}

/**
 * 概览“开始使用”清单的三步：音乐目录（有目录且扫出了专辑）、管家模型（已接上）、自动整理（打开过）。
 * 完成的步骤留在原位打勾，不移走，剩余步数变化时其他行不跳动。
 */
export function gettingStartedSteps(input: GettingStartedInput): GettingStartedStep[] {
  return [
    libraryStep(input),
    input.stewardConfigured
      ? { key: "steward", done: true, status: "已接上", action: null }
      : { key: "steward", done: false, status: "接上你自己的模型后，可以对话、查询和整理曲库", action: "steward" },
    input.curation.everEnabled
      ? { key: "curation", done: true, status: input.curation.enabled ? "已打开" : "已关闭", action: null }
      : { key: "curation", done: false, status: "自动补全封面、歌词和缺失的信息，每一项都可以撤销", action: "curation" },
  ];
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
