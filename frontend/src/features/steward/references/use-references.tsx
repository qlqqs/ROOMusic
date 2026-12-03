import { useQuery } from "@tanstack/react-query";
import { createContext, useContext, type ReactNode } from "react";
import { useViewerScope } from "../../auth";
import type { ReferencesDTO } from "../api/decoders";
import { fetchReferences } from "../api/endpoints";
import { stewardKeys } from "../query-keys";
import { groupOf, referenceRequestOf, type AnswerReference } from "./references";

/**
 * 一个回答里引用的读取状态：pending 是回答还在生成或正在读取（显示与最终尺寸相同的占位），ready 带读到的对象，
 * failed 是读取失败或没有引用（引用按链接文字显示）。
 */
export type ReferenceState = { phase: "pending" } | { phase: "ready"; data: ReferencesDTO } | { phase: "failed" };

const ReferencesContext = createContext<ReferenceState>({ phase: "failed" });

/** 回答生成完之后，一次读取它引用的全部对象（各段文字合在一起）；生成中不读。 */
export function useAnswerReferences(texts: readonly string[], live: boolean): ReferenceState {
  const { generation } = useViewerScope();
  const request = referenceRequestOf(texts);
  const key = request === null ? "" : JSON.stringify(request);
  const query = useQuery({
    queryKey: stewardKeys.references(generation, key),
    queryFn: ({ signal }) => fetchReferences(request ?? {}, signal),
    select: (response) => response.data,
    enabled: request !== null && !live,
    staleTime: 60_000,
  });
  if (request === null || query.isError) return { phase: "failed" };
  if (live || query.data === undefined) return { phase: "pending" };
  return { phase: "ready", data: query.data };
}

/**
 * 一段回答的引用：texts 是整个回答（同一回合）的全部文字，各段用同一个查询键，只发一次请求。
 * 只在回答里有引用时由 Answer 包上，没有引用的回答不读取。
 */
export function AnswerReferences({ texts, live, children }: { texts: readonly string[]; live: boolean; children: ReactNode }) {
  return <ReferencesContext value={useAnswerReferences(texts, live)}>{children}</ReferencesContext>;
}

export function useReferenceState(): ReferenceState {
  return useContext(ReferencesContext);
}

/** 读到的对象（看不到或不存在时是 undefined），按引用的类取对应的形状。 */
export type ReferenceEntry =
  | { kind: "album"; entry: ReferencesDTO["albums"][string] }
  | { kind: "release"; entry: ReferencesDTO["releases"][string] }
  | { kind: "track"; entry: ReferencesDTO["tracks"][string] }
  | { kind: "artist"; entry: ReferencesDTO["artists"][string] }
  | { kind: "playlist"; entry: ReferencesDTO["playlists"][string] }
  | { kind: "external"; entry: ReferencesDTO["external_releases"][string] };

export function referenceEntryOf(data: ReferencesDTO, reference: AnswerReference): ReferenceEntry | undefined {
  const group = data[groupOf(reference.kind)];
  const entry = Object.hasOwn(group, reference.id) ? group[reference.id] : undefined;
  return entry === undefined ? undefined : ({ kind: reference.kind, entry } as ReferenceEntry);
}
