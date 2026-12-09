import { describe, expect, it } from "vitest";
import { settingsSectionAt, visibleSettingsSections } from "./settings-sections";

describe("设置分栏", () => {
  it("管理员看到固定顺序的十四栏与对应地址", () => {
    expect(visibleSettingsSections("admin").map(({ label, to }) => ({ label, to }))).toEqual([
      { label: "账号", to: "/settings/account" },
      { label: "播放", to: "/settings/playback" },
      { label: "Agent", to: "/settings/agent" },
      { label: "关于", to: "/settings/about" },
      { label: "曲库", to: "/settings/library" },
      { label: "推荐", to: "/settings/recommendations" },
      { label: "插件", to: "/settings/plugins" },
      { label: "成员", to: "/settings/members" },
      { label: "局域网设备", to: "/settings/devices" },
      { label: "网络", to: "/settings/network" },
      { label: "第三方客户端", to: "/settings/clients" },
      { label: "操作记录", to: "/settings/operations" },
      { label: "备份", to: "/settings/backups" },
      { label: "匿名统计", to: "/settings/insights" },
    ]);
  });

  it("插件属于管理组，仅管理员可见", () => {
    expect(settingsSectionAt("/settings/plugins")).toMatchObject({ label: "插件", group: "管理", adminOnly: true });
  });

  it("成员看到账号、播放、Agent 与关于栏，重复读取不会改变管理员分栏", () => {
    expect(visibleSettingsSections("user").map(({ label, to }) => ({ label, to }))).toEqual([
      { label: "账号", to: "/settings/account" },
      { label: "播放", to: "/settings/playback" },
      { label: "Agent", to: "/settings/agent" },
      { label: "关于", to: "/settings/about" },
    ]);
    expect(visibleSettingsSections("admin")).toHaveLength(14);
  });
});
