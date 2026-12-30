import type { ReleaseSummaryDTO } from "./api/decoders";
import { discsAndTracksText, releaseMediaText, trimmed } from "./format";
import { messagesFor } from "../../shared/i18n";
import { catalogMessages } from "./messages";

/** 区分项用到的字段：组详情的成员摘要与对比数据都有，所以专辑页的发行标签与对比的列头得到同样的结果。 */
export type LabelSource = Pick<ReleaseSummaryDTO, "year" | "title" | "source_type" | "media_type" | "medium_count" | "track_count"> & {
  edition?: string | null | undefined;
};

export type ReleaseLabel = {
  /** 年份；未知时为 null。 */
  year: string | null;
  /** 区分项（版本说明、标题、介质、碟曲数或“发行 N”，撞名时几项连起来）；只靠年份就分得开时为 null。 */
  detail: string | null;
  /** 区分项里的各项，按出现顺序：读屏名据此判断介质、碟曲数是否已经写过。 */
  parts: readonly string[];
  /** 看得见的文字连起来（“2001 首批限定版”）：读屏名与悬停提示以它开头。 */
  name: string;
};

/** 撞名的几组（键相同、不止一个成员），每组是成员在列表里的下标。 */
function collisions(count: number, keyOf: (index: number) => string): number[][] {
  const groups = new Map<string, number[]>();
  for (let index = 0; index < count; index += 1) {
    const key = keyOf(index);
    groups.set(key, [...(groups.get(key) ?? []), index]);
  }
  return [...groups.values()].filter((group) => group.length > 1);
}

/** 发行与它的短名，顺序同输入。 */
export type LabelledRelease<T extends LabelSource> = { release: T; label: ReleaseLabel };

/**
 * 每个发行的短名：年份加区分它的那一项。有版本说明就写版本说明；年份与区分项仍相同的几个，依次补上组内不同的标题、介质、碟曲数，
 * 每一步只补给还撞名的那几个；还分不开就补“发行 N”（N 是列表里的序号）。年份与区分项都没有时也写“发行 N”，短名不会是空的。
 */
export function labelReleases<T extends LabelSource>(releases: readonly T[]): LabelledRelease<T>[] {
  const m = messagesFor(catalogMessages);
  const details = releases.map((release) => {
    const edition = trimmed(release.edition);
    return edition === "" ? [] : [edition];
  });
  const keyOf = (index: number) => [String(releases[index]?.year ?? ""), ...(details[index] ?? [])].join("\u0000");
  const breakers: readonly ((release: LabelSource) => string)[] = [(release) => trimmed(release.title), releaseMediaText, discsAndTracksText];
  for (const breaker of breakers) {
    for (const group of collisions(releases.length, keyOf)) {
      const values = group.map((index) => {
        const release = releases[index];
        return release === undefined ? "" : breaker(release);
      });
      if (new Set(values).size < 2) continue;
      group.forEach((index, position) => {
        const value = values[position] ?? "";
        if (value !== "") details[index]?.push(value);
      });
    }
  }
  for (const group of collisions(releases.length, keyOf)) for (const index of group) details[index]?.push(m.releaseN(index + 1));
  return releases.map((release, index) => {
    const parts = details[index] ?? [];
    if (release.year === null && parts.length === 0) parts.push(m.releaseN(index + 1));
    const year = release.year === null ? null : String(release.year);
    const detail = parts.length === 0 ? null : parts.join(m.metaJoin);
    return { release, label: { year, detail, parts, name: [year, detail].filter((part) => part !== null).join(" ") } };
  });
}
