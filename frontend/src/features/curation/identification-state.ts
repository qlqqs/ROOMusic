import type { IdentificationSourceDTO, ReleaseMatchResultDTO, ReleaseMatchResultsDTO, UnresolvedDTO } from "./api/decoders";
import { messagesFor } from "../../shared/i18n";
import { curationMessages } from "./messages";

/** 一个来源对这张专辑的状态：有结论时是结论，没有结论时是原因；off 是停用的来源，pending 是还没轮到。 */
export type IdentificationState = "matched" | "conflict" | "dismissed" | UnresolvedDTO["state"] | "unmatched" | "pending" | "off";

export function resultOf(data: ReleaseMatchResultsDTO, source: IdentificationSourceDTO): ReleaseMatchResultDTO | undefined {
  return data.results.find((result) => result.source === source.id);
}

/** 重新查询出错时，已匹配、已忽略和有冲突的旧结论仍然有效；旧结论是没认出时写出错的原因。 */
export function identificationStateOf(source: IdentificationSourceDTO, result: ReleaseMatchResultDTO | undefined): IdentificationState {
  if (result?.status === "matched") return "matched";
  if (!source.enabled || !source.active) return "off";
  if (result?.dismissal != null) return "dismissed";
  if (result?.status === "conflict") return "conflict";
  return source.unresolved?.state ?? result?.status ?? "pending";
}

export const identificationStateText: Record<Exclude<IdentificationState, "off">, string> = {
  get matched() { return messagesFor(curationMessages).stateMatched; },
  get conflict() { return messagesFor(curationMessages).stateConflict; },
  get dismissed() { return messagesFor(curationMessages).confirmedNoMatch; },
  get query_error() { return messagesFor(curationMessages).stateQueryError; },
  get try_later() { return messagesFor(curationMessages).stateTryLater; },
  get unidentified() { return messagesFor(curationMessages).stateUnidentified; },
  get unmatched() { return messagesFor(curationMessages).stateUnmatched; },
  get pending() { return messagesFor(curationMessages).statePending; },
};

const verdictOrder = ["matched", "conflict", "query_error", "try_later", "pending", "unmatched", "unidentified"] as const;
export type SourcesVerdict = (typeof verdictOrder)[number] | null;

/** 整张专辑的来源结论：有任一来源认出就算认出（ADR 0012 D5），有一个还没查完就不说“都没认出”。没有启用的来源时是 null。 */
export function sourcesVerdict(data: ReleaseMatchResultsDTO): SourcesVerdict {
  const states = new Set(data.sources.map((source) => identificationStateOf(source, resultOf(data, source))));
  return verdictOrder.find((state) => states.has(state)) ?? null;
}
