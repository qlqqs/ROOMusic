import type { ExtraProps } from "react-markdown";
import type { ReferenceRequest } from "../api/endpoints";

/** react-markdown 交给组件的语法树节点。 */
type Element = NonNullable<ExtraProps["node"]>;
type ElementContent = Element["children"][number];

// 回答里的站内引用（对话卡片）：管家把曲库对象写成 [名字](roomusic:<类>/<ID>)，MusicBrainz 发行写成它的发行页地址。
// 这里只认地址的形状；对象在不在、看不看得到由引用接口回答。

export type EntityKind = "album" | "release" | "track" | "artist" | "playlist";
export type AnswerReference = { kind: EntityKind; id: string } | { kind: "external"; id: string };

const uuid = "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}";
const entityPattern = new RegExp(`^roomusic:(album|release|track|artist|playlist)/(${uuid})$`);
const externalPattern = new RegExp(`^https?://(?:beta\\.)?musicbrainz\\.org/release/(${uuid})/?$`);
/** 回答全文里的引用地址（Markdown 链接的目标）。 */
const linkPattern = new RegExp(`\\]\\((roomusic:(?:album|release|track|artist|playlist)/${uuid}|https?://(?:beta\\.)?musicbrainz\\.org/release/${uuid}/?)\\)`, "g");

/** 一个链接地址是不是引用：站内对象或 MusicBrainz 发行；ID 统一小写。 */
export function referenceOf(href: string | undefined): AnswerReference | null {
  if (href === undefined) return null;
  const entity = entityPattern.exec(href);
  if (entity?.[1] !== undefined && entity[2] !== undefined) return { kind: entity[1] as EntityKind, id: entity[2].toLowerCase() };
  const external = externalPattern.exec(href);
  if (external?.[1] !== undefined) return { kind: "external", id: external[1].toLowerCase() };
  return null;
}

/** MusicBrainz 发行页（新标签页打开）。 */
export function musicBrainzReleaseUrl(mbid: string): string {
  return `https://musicbrainz.org/release/${mbid}`;
}

const requestKeys = { album: "albums", release: "releases", track: "tracks", artist: "artists", playlist: "playlists", external: "external_releases" } as const;
export type ReferenceGroup = (typeof requestKeys)[keyof typeof requestKeys];

export function groupOf(kind: AnswerReference["kind"]): ReferenceGroup {
  return requestKeys[kind];
}

/** 引用接口每类最多 50 个。 */
const MAX_PER_KIND = 50;

/** 从回答的全部文字里收集引用，按类去重排序（每类最多 50 个）；没有引用时返回 null。 */
export function referenceRequestOf(texts: readonly string[]): ReferenceRequest | null {
  const groups = new Map<ReferenceGroup, Set<string>>();
  for (const text of texts) {
    for (const match of text.matchAll(linkPattern)) {
      const reference = referenceOf(match[1]);
      if (reference === null) continue;
      const group = groupOf(reference.kind);
      const ids = groups.get(group) ?? new Set<string>();
      if (ids.size < MAX_PER_KIND) ids.add(reference.id);
      groups.set(group, ids);
    }
  }
  if (groups.size === 0) return null;
  const request: ReferenceRequest = {};
  for (const group of [...groups.keys()].sort()) request[group] = [...(groups.get(group) ?? [])].sort();
  return request;
}

/** 卡片列表里的一项：引用与链接文字。 */
export type ListedReference = { reference: AnswerReference; label: string };

const trailing = /^[\s,.;:!?，。；：！？、…]*$/u;

function textOf(node: ElementContent): string {
  if (node.type === "text") return node.value;
  if (node.type === "element") return node.children.map(textOf).join("");
  return "";
}

/**
 * 列表能不能排成卡片：每一项只有一个引用链接（前后只有空白与结尾标点，松散列表里包在一个段落中）时返回各项，否则 null。
 * 列表项里有别的文字、嵌套列表或多个链接时保持普通列表，引用显示为标签。
 */
export function referenceListOf(list: Element | undefined): ListedReference[] | null {
  if (list === undefined) return null;
  const items: ListedReference[] = [];
  for (const child of list.children) {
    if (child.type === "text" && child.value.trim() === "") continue;
    if (child.type !== "element" || child.tagName !== "li") return null;
    const significant = child.children.filter((node) => !(node.type === "text" && node.value.trim() === ""));
    const only = significant.length === 1 ? significant[0] : undefined;
    const content = only?.type === "element" && only.tagName === "p" ? only.children : child.children;
    let found: ListedReference | null = null;
    for (const node of content) {
      if (node.type === "text" && trailing.test(node.value)) continue;
      if (found !== null || node.type !== "element" || node.tagName !== "a") return null;
      const href = node.properties["href"];
      const reference = referenceOf(typeof href === "string" ? href : undefined);
      if (reference === null) return null;
      found = { reference, label: textOf(node) };
    }
    if (found === null) return null;
    items.push(found);
  }
  return items.length === 0 ? null : items;
}
