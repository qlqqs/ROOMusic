import { afterEach, describe, expect, it } from "vitest";
import { gettingStartedSteps, readCollapsed, writeCollapsed, type GettingStartedInput } from "./getting-started-steps";

const fresh: GettingStartedInput = {
  library: { roots: 0, scan: null },
  albums: 0,
  stewardConfigured: false,
  curation: { enabled: false, everEnabled: false },
};

const with_ = (patch: Partial<GettingStartedInput>): GettingStartedInput => ({ ...fresh, ...patch });
const first = (input: GettingStartedInput) => gettingStartedSteps(input)[0];

describe("开始使用的三步", () => {
  it("新装：三步都没做，按目录、管家、自动整理排，各有去处", () => {
    expect(gettingStartedSteps(fresh)).toEqual([
      { key: "library", done: false, status: "还没有音乐目录", action: "add-root" },
      { key: "steward", done: false, status: "接上你自己的模型后，可以对话、查询和整理曲库", action: "steward" },
      { key: "curation", done: false, status: "自动补全封面、歌词和缺失的信息，每一项都可以撤销", action: "curation" },
    ]);
  });

  it("音乐目录：扫描中写百分比、准备中与停止中不写百分比，都没有去处", () => {
    expect(first(with_({ library: { roots: 1, scan: { percent: 42, stopping: false } } }))).toEqual({ key: "library", done: false, status: "正在扫描 42%", action: null });
    expect(first(with_({ library: { roots: 1, scan: { percent: null, stopping: false } } }))?.status).toBe("正在准备扫描");
    expect(first(with_({ library: { roots: 1, scan: { percent: 42, stopping: true } } }))?.status).toBe("正在停止扫描");
  });

  it("音乐目录：有目录、没在扫描、还没有专辑时去查看；扫出专辑后完成，写目录数与专辑数", () => {
    expect(first(with_({ library: { roots: 2, scan: null } }))).toEqual({ key: "library", done: false, status: "还没有扫到专辑", action: "view-library" });
    expect(first(with_({ library: { roots: 2, scan: null }, albums: 1234 }))).toEqual({ key: "library", done: true, status: "2 个目录，1,234 张专辑", action: null });
    // 重扫进行中但已有专辑：仍算完成。
    expect(first(with_({ library: { roots: 1, scan: { percent: 10, stopping: false } }, albums: 3 }))?.done).toBe(true);
  });

  it("管家接上、自动整理打开过（之后关掉也算）即完成", () => {
    const steps = gettingStartedSteps(with_({ stewardConfigured: true, curation: { enabled: false, everEnabled: true } }));
    expect(steps[1]).toEqual({ key: "steward", done: true, status: "已接上", action: null });
    expect(steps[2]).toEqual({ key: "curation", done: true, status: "已关闭", action: null });
    expect(gettingStartedSteps(with_({ curation: { enabled: true, everEnabled: true } }))[2]?.status).toBe("已打开");
  });
});

describe("收起状态", () => {
  afterEach(() => window.localStorage.clear());

  it("按用户记在本地，展开时清掉", () => {
    expect(readCollapsed("a")).toBe(false);
    writeCollapsed("a", true);
    expect(readCollapsed("a")).toBe(true);
    expect(readCollapsed("b")).toBe(false);
    writeCollapsed("a", false);
    expect(readCollapsed("a")).toBe(false);
  });

  it("本地存储不可用时当作没有收起，写入也不报错", () => {
    const original = Object.getOwnPropertyDescriptor(window, "localStorage");
    Object.defineProperty(window, "localStorage", { configurable: true, get: () => { throw new Error("blocked"); } });
    try {
      expect(readCollapsed("a")).toBe(false);
      expect(() => writeCollapsed("a", true)).not.toThrow();
    } finally {
      if (original !== undefined) Object.defineProperty(window, "localStorage", original);
    }
  });
});
