import { useRouterState } from "@tanstack/react-router";
import { ArrowUpLeft, CalendarPlus, ClipboardCheck, Disc3, FileQuestion, ListPlus, MicVocal, Play, Sparkles, Users, type LucideIcon } from "lucide-react";
import type { StewardPageContext } from "../context/context";
import { handoffPrompts } from "../handoff-prompts";
import styles from "./suggestions.module.css";

export type Suggestion = { icon: LucideIcon; text: string };

const general: readonly Suggestion[] = [
  { icon: CalendarPlus, text: "最近添加了哪些专辑" },
  { icon: FileQuestion, text: "哪些专辑信息还不全" },
  { icon: Play, text: "继续播放上次的内容" },
];

/**
 * 空白对话的建议，按当前页面：专辑与曲目、艺人、歌单各三条；管理列表（元数据、外部匹配、待认领、重复艺人）是与“交给管家”相同的那句；
 * 其他页面与整页对话（没有页面上下文）是通用的三条。search 是地址里的查询参数（外部匹配页按标签页选句子）。
 */
export function suggestionsOf(page: StewardPageContext | null, search: Readonly<Record<string, unknown>>): readonly Suggestion[] {
  if (page === null) return general;
  switch (page.kind) {
    case "album":
    case "track":
      return [
        { icon: ClipboardCheck, text: "核对此专辑的信息" },
        { icon: Disc3, text: "找出同一作品的其他版本" },
        { icon: Play, text: "播放此专辑" },
      ];
    case "artist":
      return [
        { icon: Disc3, text: "此艺人有哪些专辑" },
        { icon: Play, text: "播放此艺人的作品" },
        { icon: Users, text: "检查是否有重复的艺人" },
      ];
    case "playlist":
      return [
        { icon: Play, text: "播放此歌单" },
        { icon: MicVocal, text: "此歌单中有哪些艺人" },
        { icon: ListPlus, text: "查找并添加几首风格相近的曲目" },
      ];
    case "other":
      break;
  }
  switch (page.path) {
    case "/issues":
      return [{ icon: Sparkles, text: handoffPrompts.issues }];
    case "/claims":
      return [{ icon: Sparkles, text: handoffPrompts.claims }];
    case "/artist-candidates":
      return [{ icon: Sparkles, text: handoffPrompts.artistCandidates }];
    case "/matches":
      return search["tab"] === "unmatched"
        ? [
            { icon: Sparkles, text: handoffPrompts.unmatched },
            { icon: Sparkles, text: handoffPrompts.conflicts },
          ]
        : [
            { icon: Sparkles, text: handoffPrompts.conflicts },
            { icon: Sparkles, text: handoffPrompts.unmatched },
          ];
    default:
      return general;
  }
}

/**
 * 空白对话：名字（金色星标）、一句说明，下面是按当前页面的建议（图标＋文字）。点一条把文字填进输入框、光标放在末尾，不自动发送。
 */
export function EmptyConversation({ name, page, onPick }: { name: string; page: StewardPageContext | null; onPick: (text: string) => void }) {
  const search = useRouterState({ select: (state) => state.location.search as Record<string, unknown> });
  const suggestions = suggestionsOf(page, search);
  return (
    <div className={styles.empty}>
      <div className={styles.hello}>
        <p className={styles.name}>
          <Sparkles size={18} aria-hidden="true" />
          {name}
        </p>
        <p className={styles.lead}>{`可以询问${name}曲库中有什么、哪些专辑信息不完整，也可以让它播放音乐。`}</p>
      </div>
      <ul className={styles.list} aria-label="建议">
        {suggestions.map(({ icon: Icon, text }) => (
          <li key={text}>
            <button type="button" className={styles.item} onClick={() => onPick(text)} title="填进输入框">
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
