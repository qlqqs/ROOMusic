import { ImageOff, ArrowLeftRight, BadgeCheck, Bot, Bug, CircleAlert, CirclePause, CloudAlert, Cpu, EqualApproximately, EyeOff, FileX, Globe, PencilLine, Plug, SearchX, Sparkles, Split, Tag, UserRound, Users } from "lucide-react";
import type { ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { QueueMark } from "../../../shared/ui";
import type { DoneCategory, DoneMarkDTO, HandledByDTO, InboxItemDTO, OpenCategory } from "../api/decoders";
import { messagesFor, punct } from "../../../shared/i18n";
import { inboxMessages } from "../messages";

export const openCategoryLabels: Readonly<Record<OpenCategory, string>> = {
  get source() { return messagesFor(inboxMessages).catSource; },
  get fields() { return messagesFor(inboxMessages).catFields; },
  get artwork() { return messagesFor(inboxMessages).catArtwork; },
  get grouping() { return messagesFor(inboxMessages).catGrouping; },
  get missing_tracks() { return messagesFor(inboxMessages).catMissingTracks; },
  get correction_shelved() { return messagesFor(inboxMessages).catCorrectionShelved; },
  get claim() { return messagesFor(inboxMessages).catClaim; },
  get artist() { return messagesFor(inboxMessages).catArtist; },
  get report() { return messagesFor(inboxMessages).catReport; },
};

export const doneCategoryLabels: Readonly<Record<DoneCategory, string>> = {
  get reviewed() { return messagesFor(inboxMessages).doneReviewed; },
  get ignored() { return messagesFor(inboxMessages).doneIgnored; },
  get relaxed() { return messagesFor(inboxMessages).doneRelaxed; },
  get corrected() { return messagesFor(inboxMessages).doneCorrected; },
};

export const openCategoryIcons: Readonly<Record<OpenCategory, ReactNode>> = {
  source: <SearchX size={14} />,
  fields: <Tag size={14} />,
  artwork: <ImageOff size={14} />,
  grouping: <Split size={14} />,
  missing_tracks: <FileX size={14} />,
  correction_shelved: <CirclePause size={14} />,
  claim: <ArrowLeftRight size={14} />,
  artist: <Users size={14} />,
  report: <Bug size={14} />,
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
  const m = messagesFor(inboxMessages);
  switch (by.kind) {
    case "user":
      if (by.user === null) return m.deletedUser;
      return by.user.id === viewerId ? m.you : by.user.username === "" ? m.deletedUser : by.user.username;
    case "steward":
      return m.steward;
    case "program":
      return m.program;
    case "model":
      return by.model === null || by.model === "" ? m.model : m.modelNamed(by.model);
  }
}

export function HandlerIcon({ by }: { by: HandledByDTO }) {
  return <>{handlerIcons[by.kind]}</>;
}

/** 待处理行尾的标记与读屏说明：外部来源（没认出、分不出版本带候选数、查询出错、线索不足）、字段、插件资料、归组、缺失、搁置、待认领（带修改数）、艺人、报告复查未通过。 */
export function openMarksOf(item: InboxItemDTO): { marks: ReactNode; text: string } {
  const m = messagesFor(inboxMessages);
  const parts: { key: string; icon: ReactNode; count?: string; tone?: "warning" | "accent"; text: string }[] = [];
  if (item.kind === "claim") {
    const holds = item.claim.holds;
    const changes = holds.corrections.length + holds.track_corrections + holds.reviews.length + holds.links + holds.suppressions;
    parts.push({ key: "claim", icon: <ArrowLeftRight size={14} />, text: m.catClaim });
    if (changes > 0) parts.push({ key: "changes", icon: <PencilLine size={14} />, count: formatCount(changes), text: m.changes(changes) });
  } else if (item.kind === "report") {
    // 报告的结论已经是行首的图标，行尾只标复查未通过。
    if (item.report.rechecked_at != null && item.report.state === "ready") parts.push({ key: "recheck", icon: <CircleAlert size={14} />, tone: "warning", text: m.recheckFailed });
  } else if (item.kind === "artist") {
    const identity = item.artist.kind === "identity";
    parts.push({ key: "artist", icon: identity ? <Globe size={14} /> : <Users size={14} />, text: identity ? m.identitySuggestion : m.maybeSameArtist });
  } else {
    const open = item.open;
    if (open !== null && open !== undefined) {
      const source = open.source;
      if (source !== null) {
        if (source.state === "conflict") parts.push({ key: "source", icon: <CircleAlert size={14} />, count: formatCount(source.candidates), tone: "accent", text: m.versionsTied(source.candidates) });
        else if (source.state === "query_error") parts.push({ key: "source", icon: <CloudAlert size={14} />, tone: "warning", text: m.sourceQueryFailed });
        else parts.push({ key: "source", icon: <SearchX size={14} />, tone: "warning", text: source.state === "unidentified" ? m.tooFewClues : m.noSourceMatched });
      }
      const fields = open.fields - open.plugin;
      if (fields > 0) parts.push({ key: "fields", icon: <Tag size={14} />, count: formatCount(fields), text: m.fieldsCount(fields) });
      if (open.plugin > 0) parts.push({ key: "plugin", icon: <Plug size={14} />, count: formatCount(open.plugin), text: m.pluginDataCount(open.plugin) });
      if (open.artwork !== null) parts.push({ key: "artwork", icon: <ImageOff size={14} />, text: open.artwork === "artwork_missing" ? m.artworkMissing : m.artworkUnselected });
      if (open.grouping) parts.push({ key: "grouping", icon: <Split size={14} />, text: m.catGrouping });
      if (open.missing_tracks > 0) parts.push({ key: "missing", icon: <FileX size={14} />, count: formatCount(open.missing_tracks), text: m.missingCount(open.missing_tracks) });
      if (open.correction_shelved) parts.push({ key: "shelved", icon: <CirclePause size={14} />, text: m.catCorrectionShelved });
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
    text: done.map((mark) => `${doneCategoryLabels[mark.category]}${punct().paren(handlerName(mark.by, viewerId))}`).join(" · "),
  };
}
