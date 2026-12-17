import { describe, expect, it } from "vitest";
import { navLabelOf, visibleNavGroups } from "./nav-items";

const listening = { label: "聆听", items: ["概览", "管家", "专辑", "歌曲", "艺人"] };
const myMusic = { label: "我的音乐", items: ["我喜欢的音乐", "我的收藏", "我的评分", "播放历史", "我的歌单"] };

describe("聆听、我的音乐与管理导航", () => {
  it("普通成员看到聆听与我的音乐两组", () => {
    expect(visibleNavGroups("user").map((group) => ({ label: group.label, items: group.items.map((item) => item.label) }))).toEqual([listening, myMusic]);
  });
  it("管理员额外看到“管理”分组的待办，不再显示配置入口或系统分组", () => {
    expect(visibleNavGroups("admin").map((group) => ({ label: group.label, items: group.items.map((item) => item.label) }))).toEqual([listening, myMusic, { label: "管理", items: ["待处理"] }]);
  });
  it.each(["user", "admin"] as const)("艺人能力不可用时 %s 不显示艺人入口", (role) => {
    expect(visibleNavGroups(role, { artists: false }).map((group) => ({ label: group.label, items: group.items.map((item) => item.label) }))).toEqual([
      { label: "聆听", items: ["概览", "管家", "专辑", "歌曲"] },
      myMusic,
      ...(role === "admin" ? [{ label: "管理", items: ["待处理"] }] : []),
    ]);
  });
  it.each(["user", "admin"] as const)("管家不可用时 %s 的侧栏没有管家入口", (role) => {
    expect(visibleNavGroups(role, { steward: false })[0]?.items.map((item) => item.label)).toEqual(["概览", "专辑", "歌曲", "艺人"]);
  });
  it("管家能识别歌曲页名称", () => {
    expect(navLabelOf("/songs")).toBe("歌曲");
  });
});
