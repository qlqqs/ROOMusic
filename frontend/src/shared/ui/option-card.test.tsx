import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { OptionCard } from "./option-card";

describe("OptionCard", () => {
  it.each(["radio", "checkbox"] as const)("%s 的标签可点击，选中后展开内容", async (type) => {
    const onChange = vi.fn();
    const user = userEvent.setup();

    function Harness() {
      const [checked, setChecked] = useState(false);
      return (
        <OptionCard
          type={type}
          name="source"
          checked={checked}
          title="自定义来源"
          onChange={(next) => {
            onChange(next);
            setChecked(next);
          }}
        >
          <input aria-label="来源地址" />
        </OptionCard>
      );
    }

    render(<Harness />);
    const option = screen.getByRole(type, { name: "自定义来源", checked: false });
    expect(screen.queryByRole("textbox", { name: "来源地址" })).toBeNull();

    await user.click(screen.getByText("自定义来源"));
    expect(onChange).toHaveBeenNthCalledWith(1, true);
    expect(screen.getByRole(type, { name: "自定义来源", checked: true })).toBe(option);
    expect(screen.getByRole("textbox", { name: "来源地址" })).toBeTruthy();

    if (type === "checkbox") {
      await user.click(option);
      expect(onChange).toHaveBeenNthCalledWith(2, false);
      expect(screen.getByRole(type, { name: "自定义来源", checked: false })).toBe(option);
      expect(screen.queryByRole("textbox", { name: "来源地址" })).toBeNull();
    }
  });

  it("停用后点标签也不触发切换", async () => {
    const onChange = vi.fn();
    render(<OptionCard type="checkbox" checked={false} title="自定义来源" disabled onChange={onChange} />);

    const option = screen.getByRole("checkbox", { name: "自定义来源", checked: false });
    expect(option).toHaveProperty("disabled", true);
    await userEvent.click(screen.getByText("自定义来源"));
    expect(onChange).not.toHaveBeenCalled();
  });
});
