import { describe, expect, it } from "vitest";
import { labelReleases, type LabelSource } from "./release-label";

/** 一个发行的摘要：默认各项都一样（1998 年、单碟 10 首、没有版本说明与介质），各用例只改有关的字段。 */
function source(overrides: Partial<LabelSource> = {}): LabelSource {
  return { year: 1998, title: "Sample Symphonies", edition: null, source_type: null, media_type: null, medium_count: 1, track_count: 10, ...overrides };
}

const labelsOf = (releases: readonly LabelSource[]) => labelReleases(releases).map(({ label }) => label);
const namesOf = (releases: readonly LabelSource[]) => labelsOf(releases).map((label) => label.name);

describe("发行的短名", () => {
  it("年份加版本说明；没有版本说明而年份分得开时只写年份，不附其他项", () => {
    const labels = labelsOf([source({ edition: "Remastered" }), source({ year: 2001, title: "Another", media_type: "cd", track_count: 12 })]);
    expect(labels).toEqual([
      { year: "1998", detail: "Remastered", parts: ["Remastered"], name: "1998 Remastered" },
      { year: "2001", detail: null, parts: [], name: "2001" },
    ]);
  });

  it("同一年、版本说明不同：版本说明已经分得开，不再补别的", () => {
    expect(namesOf([source({ edition: "首批限定版", track_count: 11 }), source({ edition: "通常版", track_count: 12 })])).toEqual(["1998 首批限定版", "1998 通常版"]);
  });

  it("只有空白的版本说明当作没有，两端的空白去掉", () => {
    expect(namesOf([source({ edition: "  " }), source({ edition: " Deluxe " })])).toEqual(["1998", "1998 Deluxe"]);
  });

  it.each([
    ["标题", { title: "Sample Symphonies (Live)" }, ["1998 Sample Symphonies", "1998 Sample Symphonies (Live)"]],
    ["介质", { media_type: "vinyl" }, ["1998 CD", "1998 Vinyl"]],
    ["碟数", { medium_count: 2 }, ["1998 10 首", "1998 2 张碟 · 10 首"]],
    ["曲目数", { track_count: 12 }, ["1998 10 首", "1998 12 首"]],
  ] as const)("重名时只补组内有差别的那一项：%s", (_field, overrides, expected) => {
    expect(namesOf([source({ media_type: "cd" }), source({ media_type: "cd", ...overrides })])).toEqual(expected);
  });

  it("几项都有差别时按标题、介质、碟曲数的次序，补到分得开为止", () => {
    expect(namesOf([source({ title: "A", media_type: "cd" }), source({ title: "B", media_type: "vinyl", track_count: 12 })])).toEqual(["1998 A", "1998 B"]);
    // 标题只分开第三个；前两个仍重名，再补介质，第三个不受影响。
    expect(namesOf([source({ title: "A", media_type: "cd" }), source({ title: "A", media_type: "web" }), source({ title: "B", media_type: "cd" })])).toEqual(["1998 A · CD", "1998 A · Digital Media", "1998 B"]);
  });

  it("组内有的有介质、有的没有：只给有的写", () => {
    expect(labelsOf([source({ media_type: "cd" }), source()])).toEqual([
      { year: "1998", detail: "CD", parts: ["CD"], name: "1998 CD" },
      { year: "1998", detail: null, parts: [], name: "1998" },
    ]);
  });

  it("各项都相同时补“发行 N”，N 是列表里的序号；没有重名的发行不补", () => {
    expect(namesOf([source({ year: 1990 }), source(), source()])).toEqual(["1990", "1998 发行 2", "1998 发行 3"]);
    expect(namesOf([source({ edition: "Remastered" }), source({ edition: "Remastered" })])).toEqual(["1998 Remastered · 发行 1", "1998 Remastered · 发行 2"]);
  });

  it("没有年份：有版本说明写版本说明，两样都没有时写“发行 N”，短名不会是空的", () => {
    expect(labelsOf([source(), source({ year: null }), source({ year: null, edition: "Hi-Res" })])).toEqual([
      { year: "1998", detail: null, parts: [], name: "1998" },
      { year: null, detail: "发行 2", parts: ["发行 2"], name: "发行 2" },
      { year: null, detail: "Hi-Res", parts: ["Hi-Res"], name: "Hi-Res" },
    ]);
  });

  it("parts 是区分项里的各项，按出现次序，detail 由它们连起来", () => {
    const partsOf = (releases: readonly LabelSource[]) => labelsOf(releases).map(({ parts, detail }) => ({ parts, detail }));
    // 单项：只有版本说明；碟曲数当区分项时“2 张碟 · 10 首”是一项。
    expect(partsOf([source({ edition: "Remastered" }), source({ medium_count: 2 }), source()])).toEqual([
      { parts: ["Remastered"], detail: "Remastered" },
      { parts: ["2 张碟 · 10 首"], detail: "2 张碟 · 10 首" },
      { parts: ["10 首"], detail: "10 首" },
    ]);
    // 几项连起来：版本说明相同，再补标题，前两个仍重名，再补介质。
    const edition = "Remastered";
    expect(partsOf([source({ edition, title: "A", media_type: "cd" }), source({ edition, title: "A", media_type: "web" }), source({ edition, title: "B" })])).toEqual([
      { parts: ["Remastered", "A", "CD"], detail: "Remastered · A · CD" },
      { parts: ["Remastered", "A", "Digital Media"], detail: "Remastered · A · Digital Media" },
      { parts: ["Remastered", "B"], detail: "Remastered · B" },
    ]);
    // 补“发行 N”：排在已有的项后面；什么都没有时它是唯一一项。
    expect(partsOf([source({ edition }), source({ edition }), source({ year: null })])).toEqual([
      { parts: ["Remastered", "发行 1"], detail: "Remastered · 发行 1" },
      { parts: ["Remastered", "发行 2"], detail: "Remastered · 发行 2" },
      { parts: ["发行 3"], detail: "发行 3" },
    ]);
  });

  it("每个短名与它的发行配成对，顺序同输入；没有发行时是空列表", () => {
    const releases = [source({ year: 2005 }), source({ year: 1998 })];
    const labelled = labelReleases(releases);
    expect(labelled.map(({ label }) => label.name)).toEqual(["2005", "1998"]);
    labelled.forEach(({ release }, index) => expect(release).toBe(releases[index]));
    expect(labelReleases([])).toEqual([]);
  });
});
