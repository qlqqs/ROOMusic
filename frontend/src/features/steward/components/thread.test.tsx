import { render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { sampleBody } from "../../../test/api-samples";
import { storedMessage } from "../../../test/fake-steward";
import { decodeConversationDetail } from "../api/decoders";
import { threadOf } from "../hooks/use-run";
import type { RunSnapshot } from "../run/run-store";
import { Thread } from "./thread";

it("只为成功的提问渲染卡片，用紧接的用户回合标记答案", () => {
  const detail = decodeConversationDetail(sampleBody("steward/conversation-question"));
  const assistant = detail.messages.find((message) => message.role === "assistant");
  const call = assistant?.tool_calls[0];
  if (assistant === undefined || call === undefined) throw new Error("缺少提问样本");
  const messages = detail.messages.map((message) => message.id !== assistant.id ? message : {
    ...message,
    tool_calls: [...message.tool_calls, {
      ...call,
      id: "00000000-0000-4000-8000-000000000099",
      input: { question: "失败的提问", options: [{ label: "一" }, { label: "二" }] },
      status: "failed" as const,
      error_code: "invalid_input",
    }],
  });
  const snapshot: RunSnapshot = { runs: new Map(), ends: new Map(), detached: new Map() };
  const onAnswer = vi.fn();
  const onContinue = vi.fn();
  const { rerender } = render(<Thread view={threadOf({ ...detail, messages }, snapshot, detail.id)} busy={false} onContinue={onContinue} onAnswer={onAnswer} />);
  const card = within(screen.getByRole("region", { name: "管家的提问" }));
  expect(card.getByRole("heading", { name: /年份/ })).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "失败的提问" })).toBeNull();
  const button = card.getByRole("button", { name: /首发年份/ });
  expect(button).toHaveProperty("disabled", false);

  const answered = decodeConversationDetail({
    ...detail,
    messages: [...messages, storedMessage(4, "user", [{ type: "text", text: "首发年份" }]), storedMessage(5, "user", [{ type: "text", text: "当前版本年份" }])],
  });
  rerender(<Thread view={threadOf(answered, snapshot, detail.id)} busy={false} onContinue={onContinue} onAnswer={onAnswer} />);
  expect(card.getByRole("button", { name: /首发年份/, pressed: true })).toHaveProperty("disabled", true);
  expect(card.getByRole("button", { name: /当前版本年份/, pressed: false })).toHaveProperty("disabled", true);
});
