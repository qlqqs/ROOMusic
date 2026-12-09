import { ArrowUpLeft, AudioWaveform, CalendarPlus, ClipboardCheck, CloudRain, Disc3, FileQuestion, Footprints, History, ListPlus, type LucideIcon, MicVocal, Play, ScanSearch, Sparkles, Users } from "lucide-react";
import type { StewardPageContext } from "../context/context";
import { type NewConversationTopic, useDockState } from "../dock-store";
import { handoffPrompts } from "../handoff-prompts";
import styles from "./suggestions.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

export type Suggestion = { icon: LucideIcon; text: string };

const general: readonly Suggestion[] = [
  { icon: CalendarPlus, get text() { return messagesFor(stewardMessages).sgRecent; } },
  { icon: ScanSearch, get text() { return messagesFor(stewardMessages).sgAnalyze; } },
  { icon: FileQuestion, get text() { return messagesFor(stewardMessages).sgIncomplete; } },
  { icon: Play, get text() { return messagesFor(stewardMessages).sgResume; } },
];

/**
 * 空白对话的建议：从“用 AI 生成歌单”进来的新对话（topic 为 playlist）不论在哪一页都是四个生成歌单的例子；其余按当前页面：专辑与曲目、艺人、歌单各三条；待处理页是与“交给管家”同源的三句；歌单列表是四个生成歌单的例子；
 * 其他页面与整页对话（没有页面上下文）是通用的四条。
 */
export function suggestionsOf(page: StewardPageContext | null, topic: NewConversationTopic | null = null): readonly Suggestion[] {
  const m = messagesFor(stewardMessages);
  if (topic === "playlist") return playlistSuggestions();
  if (page === null) return general;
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
      return general;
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

/**
 * 空白对话：名字（金色星标）、一句说明，下面是按当前页面的建议（图标＋文字）。点一条把文字填进输入框、光标放在末尾，不自动发送。
 */
export function EmptyConversation({ name, page, onPick }: { name: string; page: StewardPageContext | null; onPick: (text: string) => void }) {
  const m = useMessages(stewardMessages);
  const { newTopic } = useDockState();
  const suggestions = suggestionsOf(page, newTopic);
  return (
    <div className={styles.empty}>
      <div className={styles.hello}>
        <p className={styles.name}>
          <Sparkles size={18} aria-hidden="true" />
          {name}
        </p>
        <p className={styles.lead}>{m.suggestionLead(name)}</p>
      </div>
      <ul className={styles.list} aria-label={m.suggestions}>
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
    </div>
  );
}
