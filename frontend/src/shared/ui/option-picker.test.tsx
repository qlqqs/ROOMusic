import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { OptionList, OptionPicker } from "./option-picker";

const models = [{ value: "alpha-model" }, { value: "beta-model", hint: "Beta" }, { value: "gamma-model", hint: "gamma-model" }];

function Picker({ onPick, initial = "alpha-model", emptyLabel, busyValue, disabled }: { onPick: (value: string) => void; initial?: string; emptyLabel?: string; busyValue?: string | null; disabled?: boolean }) {
  const [value, setValue] = useState(initial);
  return (
    <>
      <OptionPicker
        label="对话模型"
        options={models}
        value={value}
        emptyLabel={emptyLabel}
        unset="未选择"
        placeholder="搜索或输入模型名称"
        busyValue={busyValue}
        disabled={disabled ?? false}
        onPick={(next) => {
          setValue(next);
          onPick(next);
        }}
      />
      <button type="button">别处</button>
    </>
  );
}

const options = () => within(screen.getByRole("listbox", { name: "对话模型" })).getAllByRole("option");
const activeText = () => {
  const input = screen.getByRole("combobox", { name: "对话模型" });
  return document.getElementById(input.getAttribute("aria-activedescendant") ?? "")?.textContent;
};

describe("OptionPicker", () => {
  it("按钮读出名称与当前值；点开后焦点在搜索框，当前值标为选中且是起始项，显示名不同时才写在后面", async () => {
    render(<Picker onPick={vi.fn()} initial="beta-model" />);
    const trigger = screen.getByRole("button", { name: "对话模型：beta-model" });
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("listbox")).toBeNull();
    await userEvent.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    const input = screen.getByRole("combobox", { name: "对话模型" });
    expect(document.activeElement).toBe(input);
    expect(input.getAttribute("placeholder")).toBe("搜索或输入模型名称");
    expect(options().map((option) => option.textContent)).toEqual(["alpha-model", "beta-modelBeta", "gamma-model"]);
    expect(options().map((option) => option.getAttribute("aria-selected"))).toEqual(["false", "true", "false"]);
    expect(activeText()).toBe("beta-modelBeta");
  });

  it("上下键移动并循环，Enter 选中：关闭、焦点回到按钮、按钮换成新值", async () => {
    const onPick = vi.fn();
    render(<Picker onPick={onPick} />);
    await userEvent.click(screen.getByRole("button", { name: "对话模型：alpha-model" }));
    expect(activeText()).toBe("alpha-model");
    await userEvent.keyboard("{ArrowDown}{ArrowDown}");
    expect(activeText()).toBe("gamma-model");
    await userEvent.keyboard("{ArrowDown}");
    expect(activeText()).toBe("alpha-model");
    await userEvent.keyboard("{ArrowUp}");
    expect(activeText()).toBe("gamma-model");
    await userEvent.keyboard("{ArrowUp}{Enter}");
    expect(onPick).toHaveBeenCalledExactlyOnceWith("beta-model");
    expect(screen.queryByRole("listbox")).toBeNull();
    const trigger = screen.getByRole("button", { name: "对话模型：beta-model" });
    expect(document.activeElement).toBe(trigger);
  });

  it("按钮上按下键打开；选当前值只关闭，不提交", async () => {
    const onPick = vi.fn();
    render(<Picker onPick={onPick} />);
    screen.getByRole("button", { name: "对话模型：alpha-model" }).focus();
    await userEvent.keyboard("{ArrowDown}");
    expect(screen.getByRole("listbox", { name: "对话模型" })).toBeTruthy();
    await userEvent.keyboard("{Enter}");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(onPick).not.toHaveBeenCalled();
  });

  it("Esc 关闭并把焦点还给按钮，不提交；点到外面也关闭", async () => {
    const onPick = vi.fn();
    render(<Picker onPick={onPick} />);
    const trigger = screen.getByRole("button", { name: "对话模型：alpha-model" });
    await userEvent.click(trigger);
    await userEvent.keyboard("{ArrowDown}{Escape}");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(document.activeElement).toBe(trigger);
    await userEvent.click(trigger);
    expect(screen.getByRole("listbox")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "别处" }));
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(onPick).not.toHaveBeenCalled();
  });

  it("输入筛选名称与显示名（不分大小写），起始项回到第一项；列表里没有的可以直接使用", async () => {
    const onPick = vi.fn();
    render(<Picker onPick={onPick} />);
    await userEvent.click(screen.getByRole("button", { name: "对话模型：alpha-model" }));
    const input = screen.getByRole("combobox", { name: "对话模型" });
    await userEvent.type(input, "BETA");
    expect(options().map((option) => option.textContent)).toEqual(["beta-modelBeta", "使用“BETA”"]);
    expect(activeText()).toBe("beta-modelBeta");
    await userEvent.clear(input);
    await userEvent.type(input, "  my-local ");
    expect(options().map((option) => option.textContent)).toEqual(["使用“my-local”"]);
    await userEvent.keyboard("{Enter}");
    expect(onPick).toHaveBeenCalledExactlyOnceWith("my-local");
    expect(screen.getByRole("button", { name: "对话模型：my-local" })).toBeTruthy();
  });

  it("输入和某一项完全相同时不另列“使用”", async () => {
    render(<Picker onPick={vi.fn()} />);
    await userEvent.click(screen.getByRole("button", { name: "对话模型：alpha-model" }));
    await userEvent.type(screen.getByRole("combobox", { name: "对话模型" }), "gamma-model");
    expect(options().map((option) => option.textContent)).toEqual(["gamma-model"]);
  });

  it("当前值不在列表里（手填的）时也列出来并标为选中；空值一项选它得到空字符串", async () => {
    const onPick = vi.fn();
    render(<Picker onPick={onPick} initial="typed-model" emptyLabel="与对话相同" />);
    await userEvent.click(screen.getByRole("button", { name: "对话模型：typed-model" }));
    expect(options().map((option) => option.textContent)).toEqual(["与对话相同", "typed-model", "alpha-model", "beta-modelBeta", "gamma-model"]);
    expect(options()[1]?.getAttribute("aria-selected")).toBe("true");
    expect(activeText()).toBe("typed-model");
    await userEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name: "与对话相同" }));
    expect(onPick).toHaveBeenCalledExactlyOnceWith("");
    expect(screen.getByRole("button", { name: "对话模型：与对话相同" })).toBeTruthy();
  });

  it("没有值也没有空值一项时按钮写 unset", () => {
    render(<Picker onPick={vi.fn()} initial="" />);
    expect(screen.getByRole("button", { name: "对话模型：未选择" })).toBeTruthy();
  });

  it("正在提交时按钮显示提交中的值、标记忙碌、打不开但保留焦点；停用时打不开", async () => {
    const { rerender } = render(<Picker onPick={vi.fn()} busyValue="beta-model" />);
    const trigger = screen.getByRole("button", { name: "对话模型：beta-model" }) as HTMLButtonElement;
    expect(trigger.getAttribute("aria-busy")).toBe("true");
    // 不用原生 disabled，焦点留在按钮上；点击与方向键都打不开。
    expect(trigger.getAttribute("aria-disabled")).toBe("true");
    expect(trigger.disabled).toBe(false);
    await userEvent.click(trigger);
    await userEvent.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(trigger);
    expect(screen.queryByRole("listbox")).toBeNull();
    rerender(<Picker onPick={vi.fn()} disabled />);
    const disabled = screen.getByRole("button", { name: "对话模型：alpha-model" }) as HTMLButtonElement;
    expect(disabled.disabled).toBe(true);
    await userEvent.click(disabled);
    expect(screen.queryByRole("listbox")).toBeNull();
  });
});

describe("OptionList", () => {
  it("忙碌时列表标记忙碌，进行中的一项显示进度，点击与 Enter 都不提交", async () => {
    const onPick = vi.fn();
    render(<OptionList label="对话模型" options={models} value="" placeholder="搜索" busyValue="beta-model" onPick={onPick} />);
    const list = screen.getByRole("listbox", { name: "对话模型" });
    expect(list.getAttribute("aria-busy")).toBe("true");
    expect((screen.getByRole("combobox", { name: "对话模型" }) as HTMLInputElement).readOnly).toBe(true);
    for (const option of options()) expect(option.getAttribute("aria-disabled")).toBe("true");
    // 进行中的一项有转圈图标，其余没有（没有当前值，也就没有对勾）。
    expect(options().map((option) => option.querySelector("svg") !== null)).toEqual([false, true, false]);
    await userEvent.click(within(list).getByRole("option", { name: "gamma-model" }));
    screen.getByRole("combobox", { name: "对话模型" }).focus();
    await userEvent.keyboard("{Enter}");
    expect(onPick).not.toHaveBeenCalled();
  });

  it("直接放在页面里：没有当前值时从第一项开始，点击即选中；停用时不能输入也不提交", async () => {
    const onPick = vi.fn();
    const { rerender } = render(<OptionList label="对话模型" options={models} value="" placeholder="搜索" onPick={onPick} />);
    expect(options().every((option) => option.getAttribute("aria-selected") === "false")).toBe(true);
    expect(activeText()).toBe("alpha-model");
    await userEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name: "gamma-model" }));
    expect(onPick).toHaveBeenCalledExactlyOnceWith("gamma-model");
    rerender(<OptionList label="对话模型" options={models} value="" placeholder="搜索" disabled onPick={onPick} />);
    expect((screen.getByRole("combobox", { name: "对话模型" }) as HTMLInputElement).disabled).toBe(true);
    await userEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name: "alpha-model" }));
    expect(onPick).toHaveBeenCalledTimes(1);
  });

  it("没有选项也没有输入时列表隐藏、不指向任何项", () => {
    render(<OptionList label="对话模型" options={[]} value="" placeholder="输入模型名称" onPick={vi.fn()} />);
    const input = screen.getByRole("combobox", { name: "对话模型" });
    expect(input.getAttribute("aria-expanded")).toBe("false");
    expect(input.getAttribute("aria-activedescendant")).toBeNull();
  });
});
