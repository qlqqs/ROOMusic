import { afterEach, describe, expect, it } from "vitest";
import { gettingStartedSteps, readCollapsed, writeCollapsed, type GettingStartedInput } from "./getting-started-steps";

const fresh: GettingStartedInput = {
  library: { roots: 0, scan: null },
  albums: 0,
  listened: false,
  stewardConfigured: false,
  curation: { enabled: false, everEnabled: false },
};

const steps = (patch: Partial<GettingStartedInput> = {}) => gettingStartedSteps({ ...fresh, ...patch });

describe("开始使用的必做步骤和可选项", () => {
  it("新装：音乐目录和开始听是必做，管家模型和自动整理可选", () => {
    expect(steps()).toEqual({
      required: [
        { key: "library", done: false, status: "还没有音乐目录", action: "add-root" },
        { key: "listen", done: false, status: "加好音乐后，在网页或手机上播放", action: null },
      ],
      optional: [
        { key: "steward", done: false, status: "接上你自己的模型后，可以对话、查询和整理曲库", action: "steward" },
        { key: "curation", done: false, status: "自动补全封面、歌词和缺失的信息，每一项都可以撤销", action: "curation" },
      ],
    });
  });

  it.each([
    { percent: 42, stopping: false, status: "正在扫描 42.0000%" },
    { percent: null, stopping: false, status: "正在准备扫描" },
    { percent: 42, stopping: true, status: "正在停止扫描" },
  ])("音乐目录：$status 时没有去处", ({ percent, stopping, status }) => {
    expect(steps({ library: { roots: 1, scan: { percent, stopping } } }).required[0]).toEqual({ key: "library", done: false, status, action: null });
  });

  it("扫描结束但没有专辑时，提示检查所选文件夹并可以去查看", () => {
    expect(steps({ library: { roots: 2, scan: null } }).required[0]).toEqual({
      key: "library", done: false, status: "没有扫到专辑，请检查选择的文件夹", action: "view-library",
    });
  });

  it("目录内已有专辑时展示目录数与专辑数，即使正在重扫也可以去听", () => {
    expect(steps({ library: { roots: 2, scan: { percent: 10, stopping: false } }, albums: 1234 }).required).toEqual([
      { key: "library", done: true, status: "2 个目录，1,234 张专辑", action: null },
      { key: "listen", done: false, status: "在网页上播放，或在手机上用第三方客户端", action: "listen" },
    ]);
  });

  it("有过播放即完成开始听，当前音乐目录未完成也一样", () => {
    expect(steps({ listened: true }).required[1]).toEqual({ key: "listen", done: true, status: "已经听过", action: null });
  });

  it.each([
    { enabled: true, status: "已打开" },
    { enabled: false, status: "已关闭" },
  ])("管家接上、自动整理打开过（当前$status）即完成", ({ enabled, status }) => {
    expect(steps({ stewardConfigured: true, curation: { enabled, everEnabled: true } }).optional).toEqual([
      { key: "steward", done: true, status: "已接上", action: null },
      { key: "curation", done: true, status, action: null },
    ]);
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
