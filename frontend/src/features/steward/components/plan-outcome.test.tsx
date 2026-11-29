import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { PlanOutcome } from "./plan-outcome";
import styles from "./plan-outcome.module.css";

function cards(region: HTMLElement) {
  return Array.from(region.querySelectorAll(`.${styles.card}`)).map((card) => ({ tone: card.getAttribute("data-tone"), text: card.textContent }));
}

describe("改法", () => {
  it("保留现值：保留的值在前、标为生效，不采用的值写来源", () => {
    render(<PlanOutcome outcome={{ kind: "keep", field: "曲目艺人", current: "トウカイテイオー (CV.Machico)", other: "トウカイテイオー", source: "MusicBrainz" }} />);
    const region = screen.getByRole("region", { name: "改法：保留现值" });
    expect(within(region).getByText("曲目艺人")).toBeTruthy();
    expect(cards(region)).toEqual([
      { tone: "chosen", text: "保留トウカイテイオー (CV.Machico)" },
      { tone: "dropped", text: "不采用 · MusicBrainzトウカイテイオー" },
    ]);
  });

  it("保留现值没有另一个值时只有一块", () => {
    render(<PlanOutcome outcome={{ kind: "keep", current: "Album" }} />);
    expect(cards(screen.getByRole("region", { name: "改法：保留现值" }))).toEqual([{ tone: "chosen", text: "保留Album" }]);
  });

  it.each([
    [{ kind: "adopt", current: "線乱縁舞 (Game Size)", next: "線乱縁舞 - Game Size", source: "MusicBrainz" }, "改法：改用外部写法", "改用 MusicBrainz線乱縁舞 - Game Size"],
    [{ kind: "set", current: "2026 年", next: "2026 年 11 月 18 日" }, "改法：改成新值", "改为2026 年 11 月 18 日"],
  ] as const)("%j：现在的值在前，改后的值标为生效", (outcome, name, after) => {
    render(<PlanOutcome outcome={outcome} />);
    const [before, chosen] = cards(screen.getByRole("region", { name }));
    expect(before?.tone).toBe("before");
    expect(before?.text).toBe(`现在${outcome.current}`);
    expect(chosen).toEqual({ tone: "chosen", text: after });
  });

  it("需要你先做一步：列出先做的一步与之后的一步", () => {
    render(<PlanOutcome outcome={{ kind: "step", step: "先在曲目 7 删掉「ウマ娘」署名", then: "再标为已核对" }} />);
    const steps = within(screen.getByRole("region", { name: "改法：需要你先做一步" })).getAllByRole("listitem");
    expect(steps.map((step) => step.textContent)).toEqual(["先在曲目 7 删掉「ウマ娘」署名", "2再标为已核对"]);
  });
});
