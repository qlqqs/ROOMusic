import { messagesFor } from "../../i18n";
import { mediaTextMessages } from "./messages";

/** 简介、图片与介绍的来源：固定来源名、manual、web_search，或插件来源 plugin:<id>。 */
export type MediaSource = string;

/** 来源的种类：决定用哪个图标、什么色调。有许可的外部来源一类，插件一类，网络搜索（模型写的）一类，管理员提供一类。 */
export type MediaSourceKind = "licensed" | "plugin" | "web" | "manual";

const licensedNames: Record<string, string> = {
  fanarttv: "Fanart.tv",
  theaudiodb: "TheAudioDB",
  commons: "Wikimedia Commons",
};

export function sourceKindOf(source: MediaSource): MediaSourceKind {
  if (source === "manual") return "manual";
  if (source === "web_search") return "web";
  if (source.startsWith("plugin:")) return "plugin";
  return "licensed";
}

/** 来源的显示名：外部来源用它的名字，插件写“插件 <id>”，管理员提供的写“管理员提供”。 */
export function sourceNameOf(source: MediaSource): string {
  const m = messagesFor(mediaTextMessages);
  if (source === "manual") return m.manual;
  if (source === "web_search") return m.webSearch;
  if (source.startsWith("plugin:")) return m.plugin(source.slice("plugin:".length));
  if (source === "wikipedia") return m.wikipedia;
  return licensedNames[source] ?? source;
}

/** 来源与许可连成一句：“维基百科 · CC BY-SA 4.0”。 */
export function sourcePartsOf(media: { source: MediaSource; license: string | null }): string {
  return [sourceNameOf(media.source), media.license].filter((part): part is string => part !== null).join(" · ");
}

/** 外部给的地址只在是 http(s) 时做成链接，其余按纯文本显示。 */
export function safeUrl(url: string | null): string | null {
  if (url === null) return null;
  try {
    const parsed = new URL(url);
    return parsed.protocol === "https:" || parsed.protocol === "http:" ? parsed.href : null;
  } catch {
    return null;
  }
}

/** 引用网页的简短写法：主机名加路径（去掉协议与 www.）；不是 http(s) 时为 null（不显示）。 */
export function citationLabelOf(url: string): string | null {
  const safe = safeUrl(url);
  if (safe === null) return null;
  const parsed = new URL(safe);
  const path = parsed.pathname === "/" ? "" : decodeURIComponent(parsed.pathname);
  return `${parsed.hostname.replace(/^www\./, "")}${path}`;
}
