import { expect, it } from "vitest";
import { stewardStatusText } from "./steward-marks";

it.each([
  [{ running: false, awaiting: 0, unread: 0 }, ""],
  [{ running: true, awaiting: 0, unread: 0 }, "正在回答"],
  [{ running: false, awaiting: 2, unread: 0 }, "2 项修改等待你确认"],
  [{ running: false, awaiting: 0, unread: 3 }, "3 个对话有新回答"],
  [{ running: true, awaiting: 2, unread: 3 }, "正在回答；2 项修改等待你确认；3 个对话有新回答"],
] as const)("按状态生成入口读屏说明 %j", (activity, expected) => {
  expect(stewardStatusText(activity)).toBe(expected);
});
