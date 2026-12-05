import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { reviewOf } from "../../../test/fake-steward";
import { ToastProvider } from "../../../shared/ui";
import { createSessionController, SessionProvider, ViewerScopeProvider } from "../../auth";
import type { PlanDTO, PlanItemDTO } from "../api/decoders";
import type { PlanEntry } from "../run/plan-store";
import { ReviewResult } from "./review-result";

const conversationId = "00000000-0000-4000-8000-000000000001";
const planId = "00000000-0000-4000-8000-000000000002";
const operationId = "00000000-0000-4000-8000-000000000003";

function item(index: number, target: string, decision: NonNullable<PlanItemDTO["decision"]>): PlanItemDTO {
  return {
    id: `00000000-0000-4000-8000-00000000001${index}`,
    call_id: `call-${index}`,
    tool: "correct_release",
    target,
    decision,
    changes: [{ field: "year", before: 1955, after: 1951 }],
    revertible: true,
  };
}

const rejected = item(1, "证据不足的专辑", "rejected_by_review");
const completed = { ...item(2, "已改年份的专辑", "accepted"), operation_id: operationId };
const running = item(3, "正在改年份的专辑", "accepted");
const escalated = item(4, "需管理员处理的专辑", "escalated");
const awaiting = item(5, "需听众确认的专辑", "pending");
const modelAwaiting = item(6, "模型建议确认的专辑", "pending");

const review = reviewOf(planId, [
  { item_id: rejected.id, decision: "rejected", risk: "medium", reasons: ["版本来源不明"], source: "model" },
  { item_id: completed.id, decision: "approved", risk: "low", reasons: [], source: "model" },
  { item_id: running.id, decision: "approved", risk: "low", reasons: [], source: "model" },
  { item_id: escalated.id, decision: "needs_human_confirmation", risk: "high", reasons: ["需要管理员判断"], source: "policy" },
  { item_id: awaiting.id, decision: "needs_human_confirmation", risk: "high", reasons: ["由用户确认"], source: "policy" },
  { item_id: modelAwaiting.id, decision: "needs_human_confirmation", risk: "medium", reasons: ["证据有分歧"], source: "model" },
]);

function renderReview(phase: PlanEntry["phase"], items: PlanItemDTO[], runningNow: boolean) {
  const plan: PlanDTO = { plan_id: planId, digest: "synthetic-digest", expires_at: review.expires_at, items };
  const entry: PlanEntry = {
    conversationId, plan, phase, failure: null, reverts: new Map(), autoApprove: new Set(),
    selected: new Set([awaiting.id]), accepted: phase === "decided" ? [running.id] : null,
  };
  const onContinue = vi.fn();
  const controller = createSessionController({ channel: null });
  const viewer = { id: conversationId, username: "curator", role: "admin" as const, locale: "zh-CN" as const };
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SessionProvider controller={controller}>
        <ViewerScopeProvider viewer={viewer} generation={controller.currentGeneration()}>
          <ToastProvider>
            <ReviewResult conversationId={conversationId} entry={entry} plan={plan} view={{ kind: "review", review }} reviewState={undefined}
              items={[]} baseSequence={0} busy={runningNow} resumable={phase === "decided"} onContinue={onContinue}
              name="小蓝" conversationModel="synthetic-model" mode="steward" />
          </ToastProvider>
        </ViewerScopeProvider>
      </SessionProvider>
    </QueryClientProvider>,
  );
  return { card: within(screen.getByRole("region", { name: "审查结果" })), onContinue };
}

it("五类审查结果按处理优先级排列，组头注明项数，按规则转管理员的项带规则标签", () => {
  const { card } = renderReview("pending", [rejected, completed, running, escalated, awaiting], true);
  const groups = ["等你确认", "转给管理员", "进行中", "已执行", "未执行"];
  expect(card.getAllByRole("region")).toEqual(groups.map((name) => card.getByRole("region", { name })));
  for (const name of groups) {
    const group = within(card.getByRole("region", { name }));
    const heading = group.getByRole("heading");
    const header = heading.closest("header") ?? heading;
    expect(header.textContent?.replace(/\s/g, "")).toBe(`${name}1`);
    expect(group.getAllByRole("listitem")).toHaveLength(1);
  }
  const admin = within(card.getByRole("region", { name: "转给管理员" }));
  expect(admin.getByText("需管理员处理的专辑")).toBeTruthy();
  expect(admin.getByText("规则")).toBeTruthy();
});

it("等你确认组只给按规则转来的项标“规则”，模型转来的项没有该标签", () => {
  const { card } = renderReview("pending", [awaiting, modelAwaiting], false);
  const waiting = within(card.getByRole("region", { name: "等你确认" }));
  const policyRow = waiting.getByRole("checkbox", { name: "修正专辑信息 需听众确认的专辑" }).closest("li");
  const modelRow = waiting.getByRole("checkbox", { name: "修正专辑信息 模型建议确认的专辑" }).closest("li");
  if (policyRow === null || modelRow === null) throw new Error("找不到等确认的审查项");
  expect(within(policyRow).getByTitle("按规则交给你确认，不是审查模型的判断").textContent).toBe("规则");
  expect(within(modelRow).queryByText("规则")).toBeNull();
});

it("已确认但执行未完成时，可继续审查结果里的剩余修改", async () => {
  const { card, onContinue } = renderReview("decided", [running], false);
  expect(card.getAllByRole("region")).toEqual([card.getByRole("region", { name: "进行中" })]);
  expect(card.getByText(/发送新消息不会执行这些修改/)).toBeTruthy();
  await userEvent.click(card.getByRole("button", { name: "继续" }));
  expect(onContinue).toHaveBeenCalledTimes(1);
});
