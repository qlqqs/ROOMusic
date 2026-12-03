import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { Composer } from "./composer";

function renderComposer(props: { running: boolean; queueable?: boolean; value?: string }) {
  const onSend = vi.fn();
  const onStop = vi.fn();
  render(
    <Composer
      value={props.value ?? "只看黑胶"}
      onChange={() => undefined}
      placeholder="回复管家"
      running={props.running}
      {...(props.queueable === undefined ? {} : { queueable: props.queueable })}
      sendDisabled={false}
      onSend={onSend}
      onStop={onStop}
      stopping={false}
      tools={null}
    />,
  );
  return { onSend, onStop };
}

it("回答中能插话：停止键旁边保留发送键（读屏名“插话”），回车即插话", () => {
  const { onSend, onStop } = renderComposer({ running: true, queueable: true });
  fireEvent.click(screen.getByRole("button", { name: "停止回答" }));
  expect(onStop).toHaveBeenCalledTimes(1);
  fireEvent.keyDown(screen.getByRole("textbox", { name: "回复管家" }), { key: "Enter" });
  fireEvent.click(screen.getByRole("button", { name: "插话" }));
  expect(onSend).toHaveBeenCalledTimes(2);
});

it("回答中不能插话（后台整理的对话）：只有停止键，回车不发送", () => {
  const { onSend } = renderComposer({ running: true });
  expect(screen.queryByRole("button", { name: "插话" })).toBeNull();
  fireEvent.keyDown(screen.getByRole("textbox", { name: "回复管家" }), { key: "Enter" });
  expect(onSend).not.toHaveBeenCalled();
});

it("没有文字时插话键停用", () => {
  renderComposer({ running: true, queueable: true, value: "  " });
  expect(screen.getByRole("button", { name: "插话" })).toHaveProperty("disabled", true);
});
