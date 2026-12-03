import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { PlayButton } from "./play-button";

describe("PlayButton", () => {
  it("用 label 作为读屏名，点击时发出播放意图", async () => {
    const onClick = vi.fn();
    render(<PlayButton label="播放整张专辑" size="page" tone="ink" onClick={onClick} />);

    const play = screen.getByRole("button", { name: "播放整张专辑" });
    expect(play.querySelector("svg.lucide-play")).not.toBeNull();
    await userEvent.click(play);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("正在播放时显示暂停图标，读屏名由调用方提供", () => {
    render(<PlayButton label="暂停播放" playing size="page" tone="ink" onClick={vi.fn()} />);

    const pause = screen.getByRole("button", { name: "暂停播放" });
    expect(pause.querySelector("svg.lucide-pause")).not.toBeNull();
  });

  it("忙碌时向读屏报告状态并忽略点击", async () => {
    const onClick = vi.fn();
    render(<PlayButton label="正在加载…" busy size="page" tone="ink" onClick={onClick} />);

    const play = screen.getByRole("button", { name: "正在加载…", busy: true });
    expect(play.getAttribute("aria-busy")).toBe("true");
    await userEvent.click(play);
    expect(onClick).not.toHaveBeenCalled();
  });
});
