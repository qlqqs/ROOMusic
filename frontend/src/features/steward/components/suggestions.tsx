import { ArrowUpLeft, AudioWaveform, Bug, CalendarPlus, ClipboardCheck, CloudRain, Disc3, Footprints, History, ListPlus, type LucideIcon, MicVocal, Play, ScanSearch, Sparkles, Users } from "lucide-react";
import type { StewardPageContext } from "../context/context";
import { useViewerScope } from "../../auth";
import { type NewConversationTopic, useDockState } from "../dock-store";
import { handoffPrompts } from "../handoff-prompts";
import styles from "./suggestions.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

export type Suggestion = { icon: LucideIcon; text: string };

/** 通用建议：提交 issue 与分析入库整理只给管理员（查 issue、提交报告、扫描记录和整理工具只有管理员能用）。 */
function general(admin: boolean): readonly Suggestion[] {
  const m = messagesFor(stewardMessages);
  const recent: Suggestion = { icon: CalendarPlus, text: m.sgRecent };
  const resume: Suggestion = { icon: Play, text: m.sgResume };
  if (!admin) return [recent, resume];
  return [recent, { icon: Bug, text: m.sgReportIssue }, resume, { icon: ScanSearch, text: m.sgAnalyze }];
}

/**
 * 空白对话的建议：从“用 AI 生成歌单”进来的新对话（topic 为 playlist）不论在哪一页都是四个生成歌单的例子；其余按当前页面：专辑与曲目、艺人、歌单各三条；待处理页是与“交给管家”同源的三句；歌单列表是四个生成歌单的例子；
 * 其他页面与整页对话（没有页面上下文）是通用建议（管理员四条、普通成员两条）。
 */
export function suggestionsOf(page: StewardPageContext | null, topic: NewConversationTopic | null = null, admin = false): readonly Suggestion[] {
  const m = messagesFor(stewardMessages);
  if (topic === "playlist") return playlistSuggestions();
  if (page === null) return general(admin);
  switch (page.kind) {
    case "album":
    case "track":
      return [
        { icon: ClipboardCheck, text: m.sgCheckAlbum },
        { icon: Disc3, text: m.sgOtherVersions },
        { icon: Play, text: m.sgPlayAlbum },
      ];
    case "artist":
      return [
        { icon: Disc3, text: m.sgArtistAlbums },
        { icon: Play, text: m.sgPlayArtist },
        { icon: Users, text: m.sgDuplicates },
      ];
    case "playlist":
      return [
        { icon: Play, text: m.sgPlayPlaylist },
        { icon: MicVocal, text: m.sgPlaylistArtists },
        { icon: ListPlus, text: m.sgSimilar },
      ];
    case "other":
      break;
  }
  switch (page.path) {
    case "/inbox":
      return [
        { icon: Sparkles, text: handoffPrompts.inbox },
        { icon: Sparkles, text: handoffPrompts.sources },
        { icon: Sparkles, text: handoffPrompts.artistCandidates },
      ];
    case "/me/playlists":
      return playlistSuggestions();
    default:
      return general(admin);
  }
}

function playlistSuggestions(): readonly Suggestion[] {
  const m = messagesFor(stewardMessages);
  return [
    { icon: CloudRain, text: m.sgRainy },
    { icon: Footprints, text: m.sgRunning },
    { icon: History, text: m.sgLongAgo },
    { icon: AudioWaveform, text: m.sgLikeRecent },
  ];
}

/** 空白对话的开头：名字（金色星标）与一句说明。wide 是整页宽屏的大一号写法。 */
export function ConversationIntro({ name, wide = false }: { name: string; wide?: boolean }) {
  const m = useMessages(stewardMessages);
  return (
    <div className={styles.hello} data-wide={wide ? "" : undefined}>
      <p className={styles.name}>
        <Sparkles size={wide ? 22 : 18} aria-hidden="true" />
        {name}
      </p>
      <p className={styles.lead}>{m.suggestionLead(name)}</p>
    </div>
  );
}

/**
 * 按当前页面的建议（图标＋文字）：点一条把文字填进输入框、光标放在末尾，不自动发送。
 * 面板里是一列细线分隔的行；整页宽屏（wide）是两列带细框的格子，放在输入框下面。
 */
export function SuggestionList({ page, onPick, wide = false }: { page: StewardPageContext | null; onPick: (text: string) => void; wide?: boolean }) {
  const m = useMessages(stewardMessages);
  const { newTopic } = useDockState();
  const { viewer } = useViewerScope();
  const suggestions = suggestionsOf(page, newTopic, viewer.role === "admin");
  return (
    <ul className={styles.list} data-wide={wide ? "" : undefined} aria-label={m.suggestions}>
      {suggestions.map(({ icon: Icon, text }) => (
        <li key={text}>
          <button type="button" className={styles.item} onClick={() => onPick(text)} title={m.fillInput}>
            <Icon size={14} aria-hidden="true" />
            <span>{text}</span>
            <ArrowUpLeft className={styles.fill} size={14} aria-hidden="true" />
          </button>
        </li>
      ))}
    </ul>
  );
}

/** 面板与手机整页的空白对话：开头与建议排在对话内容里，输入框在底部。 */
export function EmptyConversation({ name, page, onPick }: { name: string; page: StewardPageContext | null; onPick: (text: string) => void }) {
  return (
    <div className={styles.empty}>
      <ConversationIntro name={name} />
      <SuggestionList page={page} onPick={onPick} />
    </div>
  );
}
