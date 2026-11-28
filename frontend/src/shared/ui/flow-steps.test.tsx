import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import { FlowStep, FlowSteps } from "./flow-steps";

it("步骤按顺序排列，整步可聚焦，链接的读屏名含现状", async () => {
  const user = userEvent.setup();
  render(
    <FlowSteps label="曲库的处理流程">
      <FlowStep icon={<span>◇</span>} name="目录" value={null} valueText="读取中" renderLink={(props) => <a href="/settings/library" {...props} />} />
      <FlowStep icon={<span>◇</span>} name="扫描" value={<>正在扫描 <b>42%</b></>} valueText="正在扫描 42%" tone="active" renderLink={(props) => <a href="/settings/library?tab=records" {...props} />} />
    </FlowSteps>,
  );
  const flow = within(screen.getByRole("list", { name: "曲库的处理流程" }));
  const [directory, scan] = flow.getAllByRole("listitem").map((item) => within(item).getByRole("link"));
  expect(directory?.getAttribute("aria-label")).toBe("目录：读取中");
  expect(directory?.textContent).toContain("…");
  expect(scan?.getAttribute("aria-label")).toBe("扫描：正在扫描 42%");
  expect(scan?.getAttribute("href")).toBe("/settings/library?tab=records");
  expect(scan?.closest("li")?.getAttribute("data-tone")).toBe("active");
  await user.tab();
  expect(document.activeElement).toBe(directory);
  await user.tab();
  expect(document.activeElement).toBe(scan);
});
