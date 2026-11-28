import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { Button } from "./button";

describe("Button", () => {
  it("默认 type 为 button，避免在表单里意外提交", () => {
    render(<Button>停用</Button>);
    expect(screen.getByRole("button", { name: "停用" }).getAttribute("type")).toBe("button");
  });

  it("点击时触发 onClick", async () => {
    const onClick = vi.fn();
    render(<Button onClick={onClick}>停用</Button>);
    await userEvent.click(screen.getByRole("button", { name: "停用" }));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("busy 时忽略点击，保留焦点能力，并通过 aria-busy 告知读屏", async () => {
    const onClick = vi.fn();
    render(
      <Button busy onClick={onClick}>
        正在提交
      </Button>,
    );
    const button = screen.getByRole("button", { name: "正在提交" });
    expect(button.getAttribute("aria-busy")).toBe("true");
    expect(button.getAttribute("aria-disabled")).toBe("true");
    expect((button as HTMLButtonElement).disabled).toBe(false);
    await userEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
  });

  it("没有悬停说明的停用按钮使用原生 disabled，点击不触发回调", async () => {
    const onClick = vi.fn();
    render(
      <Button disabled onClick={onClick}>
        恢复
      </Button>,
    );
    const button = screen.getByRole("button", { name: "恢复" });
    expect(button.hasAttribute("disabled")).toBe(true);
    await userEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
  });

  it.each(["primary", "secondary"] as const)("%s 文字按钮通过 aria-describedby 提供单独的说明", (variant) => {
    const tooltip = "只读取新增、改动和删除的文件";
    render(<Button variant={variant} tooltip={tooltip}>扫描改动</Button>);

    const button = screen.getByRole("button", { name: "扫描改动", description: tooltip });
    const description = document.getElementById(button.getAttribute("aria-describedby") ?? "");
    expect(description?.textContent).toBe(tooltip);
    expect(description?.hasAttribute("hidden")).toBe(true);
    expect(button.contains(description)).toBe(false);
  });

  it("带悬停说明的停用按钮使用 aria-disabled，点击不触发回调", async () => {
    const onClick = vi.fn();
    render(<Button disabled tooltip="没有搁置的项目可重试" onClick={onClick}>重新判断</Button>);

    const button = screen.getByRole("button", { name: "重新判断" });
    expect(button.getAttribute("aria-disabled")).toBe("true");
    expect(button.hasAttribute("disabled")).toBe(false);
    await userEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
  });

  it("图标只是装饰，不进入可访问名称", () => {
    render(<Button icon={<svg data-testid="icon" />}>新增目录</Button>);
    expect(screen.getByRole("button", { name: "新增目录" })).toBeTruthy();
    expect(screen.getByTestId("icon").closest("[aria-hidden='true']")).not.toBeNull();
  });
});
