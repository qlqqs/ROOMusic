import { ArrowLeftRight, BadgeCheck, Bot, CircleAlert, CirclePause, Cpu, EqualApproximately, EyeOff, FileX, Globe, PencilLine, Plug, SearchX, Sparkles, Split, Tag, UserRound, Users } from "lucide-react";
import type { ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { QueueMark } from "../../../shared/ui";
import type { DoneCategory, DoneMarkDTO, HandledByDTO, InboxItemDTO, OpenCategory } from "../api/decoders";

export const openCategoryLabels: Readonly<Record<OpenCategory, string>> = {
  source: "外部来源",
  fields: "字段",
  grouping: "归组",
  missing_tracks: "缺失曲目",
  correction_shelved: "修正搁置",
  claim: "待认领",
  artist: "艺人",
};

export const doneCategoryLabels: Readonly<Record<DoneCategory, string>> = {
  reviewed: "已核对",
  ignored: "已忽略",
  relaxed: "放宽匹配",
  corrected: "模型修正",
};

export const openCategoryIcons: Readonly<Record<OpenCategory, ReactNode>> = {
  source: <SearchX size={14} />,
  fields: <Tag size={14} />,
  grouping: <Split size={14} />,
  missing_tracks: <FileX size={14} />,
  correction_shelved: <CirclePause size={14} />,
  claim: <ArrowLeftRight size={14} />,
  artist: <Users size={14} />,
};

export const doneCategoryIcons: Readonly<Record<DoneCategory, ReactNode>> = {
  reviewed: <BadgeCheck size={14} />,
  ignored: <EyeOff size={14} />,
  relaxed: <EqualApproximately size={14} />,
  corrected: <PencilLine size={14} />,
};

const handlerIcons: Readonly<Record<HandledByDTO["kind"], ReactNode>> = {
  user: <UserRound size={14} />,
  steward: <Sparkles size={14} />,
  program: <Cpu size={14} />,
  model: <Bot size={14} />,
};

/** 处理者的称呼：查看者本人是“你”，其他管理员用用户名（已删除的用户为“已删除的用户”）；管家、程序、模型（带模型名时写模型名）。 */
export function handlerName(by: HandledByDTO, viewerId: string | null): string {
  switch (by.kind) {
    case "user":
      if (by.user === null) return "已删除的用户";
      return by.user.id === viewerId ? "你" : by.user.username === "" ? "已删除的用户" : by.user.username;
    case "steward":
      return "管家";
    case "program":
      return "程序";
    case "model":
      return by.model === null || by.model === "" ? "模型" : `模型 ${by.model}`;
  }
}

export function HandlerIcon({ by }: { by: HandledByDTO }) {
  return <>{handlerIcons[by.kind]}</>;
}

/** 待处理行尾的标记与读屏说明：外部来源（没认出、分不出版本带候选数、线索不足）、字段、插件资料、归组、缺失、搁置、待认领（带修改数）、艺人。 */
export function openMarksOf(item: InboxItemDTO): { marks: ReactNode; text: string } {
  const parts: { key: string; icon: ReactNode; count?: string; tone?: "warning" | "accent"; text: string }[] = [];
  if (item.kind === "claim") {
    const holds = item.claim.holds;
    const changes = holds.corrections.length + holds.track_corrections + holds.reviews.length + holds.links + holds.suppressions;
    parts.push({ key: "claim", icon: <ArrowLeftRight size={14} />, text: "待认领" });
    if (changes > 0) parts.push({ key: "changes", icon: <PencilLine size={14} />, count: formatCount(changes), text: `${formatCount(changes)} 处修改` });
  } else if (item.kind === "artist") {
    const identity = item.artist.kind === "identity";
    parts.push({ key: "artist", icon: identity ? <Globe size={14} /> : <Users size={14} />, text: identity ? "身份建议" : "可能是同一位艺人" });
  } else {
    const open = item.open;
    if (open !== null && open !== undefined) {
      const source = open.source;
      if (source !== null) {
        if (source.state === "conflict") parts.push({ key: "source", icon: <CircleAlert size={14} />, count: formatCount(source.candidates), tone: "accent", text: `${formatCount(source.candidates)} 个版本分不出` });
        else parts.push({ key: "source", icon: <SearchX size={14} />, tone: "warning", text: source.state === "unidentified" ? "线索不足，没法查" : "外部来源都没认出" });
      }
      const fields = open.fields - open.plugin;
      if (fields > 0) parts.push({ key: "fields", icon: <Tag size={14} />, count: formatCount(fields), text: `${formatCount(fields)} 个字段` });
      if (open.plugin > 0) parts.push({ key: "plugin", icon: <Plug size={14} />, count: formatCount(open.plugin), text: `${formatCount(open.plugin)} 项插件资料` });
      if (open.grouping) parts.push({ key: "grouping", icon: <Split size={14} />, text: "归组" });
      if (open.missing_tracks > 0) parts.push({ key: "missing", icon: <FileX size={14} />, count: formatCount(open.missing_tracks), text: `缺失 ${formatCount(open.missing_tracks)} 首` });
      if (open.correction_shelved) parts.push({ key: "shelved", icon: <CirclePause size={14} />, text: "修正搁置" });
    }
  }
  return {
    marks: (
      <>
        {parts.map((part) => (
          <QueueMark key={part.key} icon={part.icon} count={part.count} tone={part.tone} />
        ))}
      </>
    ),
    text: parts.map((part) => part.text).join(" · "),
  };
}

/** 已处理行尾：各处理类别的图标（带数目），最后是最近一次处理者的图标。 */
export function doneMarksOf(done: readonly DoneMarkDTO[], viewerId: string | null): { marks: ReactNode; text: string } {
  const latest = done.reduce<DoneMarkDTO | null>((current, mark) => (current === null || mark.at > current.at ? mark : current), null);
  return {
    marks: (
      <>
        {done.map((mark) => (
          <QueueMark key={mark.category} icon={doneCategoryIcons[mark.category]} count={mark.count > 1 ? formatCount(mark.count) : undefined} />
        ))}
        {latest === null ? null : <QueueMark icon={<HandlerIcon by={latest.by} />} />}
      </>
    ),
    text: done.map((mark) => `${doneCategoryLabels[mark.category]}（${handlerName(mark.by, viewerId)}）`).join(" · "),
  };
}
