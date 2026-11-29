import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { ProcessAction, ProcessRow, ProcessTable } from "./process-table";
import styles from "./process-table.module.css";

describe("处理表", () => {
  it("使用带名称的 ul，行是直接子 li，行内内容留在所属行", () => {
    render(
      <ProcessTable label="全库处理">
        <ProcessRow
          icon={<span>图标</span>}
          name="扫描"
          status="还没有扫描过"
          action={<button>扫描改动</button>}
          feedback={<p role="status">已提交</p>}
        >
          <div role="dialog" aria-label="扫描确认" />
        </ProcessRow>
        <ProcessRow icon={<span>图标</span>} name="模型判断" action={<button aria-disabled="true">重新判断</button>} />
      </ProcessTable>,
    );

    const list = screen.getByRole("list", { name: "全库处理" });
    expect(list.tagName).toBe("UL");
    expect(list.getAttribute("aria-label")).toBe("全库处理");
    const rows = within(list).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    expect(Array.from(list.children)).toEqual(rows);
    const [scanRow, judgementRow] = rows;
    if (scanRow === undefined || judgementRow === undefined) throw new Error("缺少处理行");
    const scan = within(scanRow);
    expect(scan.getByText("扫描")).toBeTruthy();
    expect(scan.getByText("还没有扫描过")).toBeTruthy();
    expect(scan.getByRole("button", { name: "扫描改动" })).toBeTruthy();
    expect(scan.getByRole("status").textContent).toBe("已提交");
    expect(scan.getByRole("dialog", { name: "扫描确认" }).parentElement).toBe(scanRow);
    expect(judgementRow.querySelector(`.${styles.status}`)).toBeNull();
    expect(within(judgementRow).getByRole("button", { name: "重新判断" })).toBeTruthy();
  });

  it.each([
    { name: "操作", className: styles.action },
    { name: "反馈", className: styles.feedback },
  ])("省略$name时不渲染对应容器", ({ className }) => {
    render(
      <ProcessTable label="全库处理">
        <ProcessRow icon={<span>图标</span>} name="扫描" status="还没有扫描过" />
      </ProcessTable>,
    );

    expect(screen.getByRole("listitem").querySelector(`.${className}`)).toBeNull();
  });

  it("做法下拉默认第一项；换选项后“开始”的读屏名与说明跟着变，选中不能做的项时按钮停用、点击不触发", async () => {
    const onStart = vi.fn();
    const user = userEvent.setup();
    render(
      <ProcessAction
        label="模型判断的做法"
        options={[
          { value: "shelved", label: "重新判断", tooltip: "搁置项放回去", disabled: true },
          { value: "all", label: "全部重新判断", tooltip: "全部重判" },
        ]}
        onStart={onStart}
      />,
    );

    const choice = screen.getByRole<HTMLSelectElement>("combobox", { name: "模型判断的做法" });
    expect(choice.value).toBe("shelved");
    const idle = screen.getByRole("button", { name: "开始重新判断", description: "搁置项放回去" });
    expect(idle.getAttribute("aria-disabled")).toBe("true");
    await user.click(idle);
    expect(onStart).not.toHaveBeenCalled();

    await user.selectOptions(choice, "all");
    const start = screen.getByRole("button", { name: "开始全部重新判断", description: "全部重判" });
    expect(start.getAttribute("aria-disabled")).toBeNull();
    expect(start.textContent).toBe("开始");
    await user.click(start);
    expect(onStart).toHaveBeenCalledWith("all");
  });
});
