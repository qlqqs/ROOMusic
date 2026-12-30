import { describe, expect, it } from "vitest";
import { sampleBody } from "../../test/api-samples";
import { decodeReleaseComparison, type ComparedReleaseDTO } from "./api/decoders";
import { audioFormatText, audioSpecText, comparisonModel, formatSampleRate, type CellValue, type ComparisonModel, type FactKey } from "./comparison";

const sample = decodeReleaseComparison(sampleBody("release-groups/comparison"));

/** 以样本里的版本为底，造一个只改个别字段的版本；id 由序号决定。 */
function version(index: number, overrides: Partial<ComparedReleaseDTO> = {}): ComparedReleaseDTO {
  const base = sample.releases[1];
  if (base === undefined) throw new Error("样本里没有第二个版本");
  return { ...base, id: idOf(index), field_layers: {}, ...overrides };
}

const idOf = (index: number) => `00000000-0000-4000-8000-${String(index).padStart(12, "0")}`;
const rowOf = (model: ComparisonModel, key: FactKey) => model.rows.find((row) => row.key === key);
const sharedOf = (model: ComparisonModel, key: FactKey) => model.shared.find((fact) => fact.key === key);
const differsOf = (model: ComparisonModel, key: FactKey) => rowOf(model, key)?.cells.map((cell) => cell.differs);
/** 一格的文字：音频逐项、时长与曲目用完整写法，没有值时为 null。 */
function textOf(value: CellValue | null): string | null {
  if (value === null) return null;
  if (value.kind === "text") return value.text;
  if (value.kind === "audio") return value.entries.map((entry) => entry.text).join("；");
  if (value.kind === "content") return value.content.text;
  return [value.catalogNumber, value.barcode].join(" / ");
}
const textsOf = (model: ComparisonModel, key: FactKey) => rowOf(model, key)?.cells.map((cell) => textOf(cell.value));
const contentsOf = (model: ComparisonModel) => rowOf(model, "content")?.cells.map((cell) => (cell.value?.kind === "content" ? cell.value.content : null));
const entriesOf = (model: ComparisonModel) => rowOf(model, "formats")?.cells.map((cell) => (cell.value?.kind === "audio" ? cell.value.entries : null));
const flac = (bitDepth: number | null, sampleRate: number | null, tracks = 1) => ({ codec: "flac", bit_depth: bitDepth, sample_rate: sampleRate, track_count: tracks });

describe("音频格式的显示", () => {
  it.each([
    [{ codec: "flac", bit_depth: 24, sample_rate: 96000 }, "FLAC · 24 bit / 96 kHz"],
    [{ codec: "flac", bit_depth: 16, sample_rate: 44100 }, "FLAC · 16 bit / 44.1 kHz"],
    [{ codec: "alac", bit_depth: 24, sample_rate: 48000 }, "ALAC · 24 bit / 48 kHz"],
    [{ codec: "mp3", bit_depth: null, sample_rate: 44100 }, "MP3 · 44.1 kHz"],
    [{ codec: "aac", bit_depth: null, sample_rate: null }, "AAC"],
    [{ codec: null, bit_depth: 16, sample_rate: 44100 }, "16 bit / 44.1 kHz"],
    [{ codec: null, bit_depth: null, sample_rate: 22050 }, "22.05 kHz"],
    [{ codec: null, bit_depth: null, sample_rate: null }, "参数未知"],
    [{ codec: "future_codec", bit_depth: 32, sample_rate: 192000 }, "future_codec · 32 bit / 192 kHz"],
  ])("%j → %s", (format, expected) => {
    expect(audioFormatText(format)).toBe(expected);
  });

  it("采样率去掉多余的小数", () => {
    expect([44100, 48000, 88200, 96000, 176400, 192000, 22050, 11025].map(formatSampleRate)).toEqual(["44.1 kHz", "48 kHz", "88.2 kHz", "96 kHz", "176.4 kHz", "192 kHz", "22.05 kHz", "11.025 kHz"]);
  });

  it("从不出现质量结论：任何参数组合的文字里都没有“最高”“更好”“无损”之类的评价", () => {
    for (const bitDepth of [null, 8, 16, 24, 32]) {
      for (const rate of [null, 44100, 96000, 192000, 2822400]) {
        expect(audioFormatText({ codec: "flac", bit_depth: bitDepth, sample_rate: rate })).not.toMatch(/最高|更好|最佳|高解析|无损|音质/);
      }
    }
  });
});

describe("音频参数的短写法", () => {
  it.each([
    [{ bit_depth: 24, sample_rate: 96000 }, "24/96"],
    [{ bit_depth: 16, sample_rate: 44100 }, "16/44.1"],
    [{ bit_depth: 1, sample_rate: 2822400 }, "DSD64"],
    [{ bit_depth: null, sample_rate: 44100 }, "44.1 kHz"],
    [{ bit_depth: 24, sample_rate: null }, "24 bit"],
    [{ bit_depth: null, sample_rate: null }, ""],
  ])("%j → %s", (format, expected) => {
    expect(audioSpecText(format)).toBe(expected);
  });
});

describe("对比模型：列与基准", () => {
  const releases = [version(1, { year: 1998, label: "A" }), version(2, { year: 2001, label: "B" }), version(3, { year: 2005, label: "A" })];

  it("每个发行一列，顺序同接口，列名与发行标签同一规则", () => {
    expect(comparisonModel(releases, idOf(99)).columns).toEqual([
      { id: idOf(1), label: { year: "1998", detail: null, parts: [], name: "1998" } },
      { id: idOf(2), label: { year: "2001", detail: null, parts: [], name: "2001" } },
      { id: idOf(3), label: { year: "2005", detail: null, parts: [], name: "2005" } },
    ]);
  });

  it("基准是正在查看的发行：差异按它算，它自己不标，不与相邻列比较", () => {
    const first = comparisonModel(releases, idOf(1));
    expect([first.baseline, first.current]).toEqual([0, 0]);
    expect(differsOf(first, "label")).toEqual([false, true, false]);
    const second = comparisonModel(releases, idOf(2));
    expect([second.baseline, second.current]).toEqual([1, 1]);
    expect(differsOf(second, "label")).toEqual([true, false, true]);
  });

  it("正在查看的发行不在对比数据里：以第一列为基准，current 为 null", () => {
    const model = comparisonModel(releases, idOf(99));
    expect([model.baseline, model.current]).toEqual([0, null]);
    expect(differsOf(model, "label")).toEqual([false, true, false]);
  });
});

describe("对比模型：行与“相同”", () => {
  it("后端样本：标题、专辑艺人、时长与曲目、厂牌、流派、编号成行；格式相同，进“相同”", () => {
    const model = comparisonModel(sample.releases, sample.releases[0]?.id ?? "");
    expect(model.rows.map((row) => row.key)).toEqual(["title", "album_artist", "content", "label", "genre", "ids"]);
    expect(model.columns.map((column) => column.label.name)).toEqual(["Remastered", "2001", "2005"]);
    expect(textsOf(model, "content")).toEqual(["12:00 · 2 张碟 · 3 首", "4:00 · 1 首", "4:00 · 2 首"]);
    expect(textsOf(model, "label")).toEqual(["Corrected Label", null, null]);
    expect(model.shared).toEqual([{ key: "formats", label: "音频", text: "FLAC · 16 bit / 44.1 kHz" }]);
  });

  it("所有发行都相同的项进“相同”，不再成行；标题与专辑艺人相同时两处都不出现", () => {
    const same = { label: "Sample Label", genres: ["Classical", "Baroque"], source_type: "cd", media_type: "cd", formats: [flac(16, 44100, 2)], duration_seconds: 240, medium_count: 1, track_count: 2 };
    const model = comparisonModel([version(1, same), version(2, same)], idOf(1));
    expect(model.shared).toEqual([
      { key: "media", label: "介质", text: "CD" },
      { key: "formats", label: "音频", text: "FLAC · 16 bit / 44.1 kHz" },
      { key: "content", label: "时长与曲目", text: "4:00 · 2 首" },
      { key: "label", label: "厂牌", text: "Sample Label" },
      { key: "genre", label: "流派", text: "Classical · Baroque" },
    ]);
    expect(model.rows).toEqual([]);
  });

  it("标题与专辑艺人有一个不同就成行，专辑艺人没有时用艺人", () => {
    const model = comparisonModel([version(1), version(2, { title: "Another", album_artist: null, artist: "Soloist" }), version(3)], idOf(1));
    expect(textsOf(model, "title")).toEqual([sample.releases[1]?.title, "Another", sample.releases[1]?.title]);
    expect(textsOf(model, "album_artist")).toEqual([sample.releases[1]?.album_artist, "Soloist", sample.releases[1]?.album_artist]);
    expect(differsOf(model, "title")).toEqual([false, true, false]);
  });

  it("全空的行跳过，只有空白当作没有值；个别发行没有值时成行，没有值与有值算不同", () => {
    const empty = comparisonModel([version(1, { label: "  " }), version(2, { label: null })], idOf(1));
    expect(rowOf(empty, "label")).toBeUndefined();
    expect(sharedOf(empty, "label")).toBeUndefined();
    const partial = [version(1, { label: "A" }), version(2, { label: null }), version(3, { label: "A" })];
    expect(textsOf(comparisonModel(partial, idOf(1)), "label")).toEqual(["A", null, "A"]);
    expect(differsOf(comparisonModel(partial, idOf(1)), "label")).toEqual([false, true, false]);
    // 基准没有值时，有值的两列才是不同的。
    expect(differsOf(comparisonModel(partial, idOf(2)), "label")).toEqual([true, false, true]);
  });

  it("流派按次序比较：同序相同，次序不同算不同", () => {
    const model = comparisonModel([version(1, { genres: ["A", "B"] }), version(2, { genres: ["A", "B"] }), version(3, { genres: ["B", "A"] })], idOf(1));
    expect(differsOf(model, "genre")).toEqual([false, false, true]);
  });

  it("编号与条码永远成行、永远不标不同，相同时也不进“相同”；一样都没有的格为空，全都没有时整行跳过", () => {
    const different = comparisonModel([version(1, { catalog_number: "SL-1", barcode: "111" }), version(2, { catalog_number: "SL-2", barcode: null }), version(3, { catalog_number: null, barcode: null })], idOf(1));
    expect(rowOf(different, "ids")?.cells).toEqual([
      { value: { kind: "ids", catalogNumber: "SL-1", barcode: "111" }, differs: false },
      { value: { kind: "ids", catalogNumber: "SL-2", barcode: null }, differs: false },
      { value: null, differs: false },
    ]);
    const same = comparisonModel([version(1, { catalog_number: "SL-1" }), version(2, { catalog_number: "SL-1" })], idOf(1));
    expect(differsOf(same, "ids")).toEqual([false, false]);
    expect(sharedOf(same, "ids")).toBeUndefined();
    expect(rowOf(comparisonModel([version(1), version(2)], idOf(1)), "ids")).toBeUndefined();
  });
});

describe("对比模型：介质", () => {
  it("来源与介质在每个发行里写法都相同：合成一项“介质”，按显示名写", () => {
    const model = comparisonModel([version(1, { source_type: "web", media_type: "web" }), version(2, { source_type: "cd", media_type: "CD" })], idOf(1));
    expect(rowOf(model, "media")?.label).toBe("介质");
    expect(textsOf(model, "media")).toEqual(["Digital Media", "CD"]);
    expect(rowOf(model, "source_type")).toBeUndefined();
    expect(rowOf(model, "media_type")).toBeUndefined();
  });

  it("有一个发行两者不同就拆成两项，各自判断相同与否", () => {
    const model = comparisonModel([version(1, { source_type: "vinyl", media_type: "web" }), version(2, { source_type: "web", media_type: "web" })], idOf(1));
    expect(rowOf(model, "media")).toBeUndefined();
    expect(rowOf(model, "source_type")?.label).toBe("来源类型");
    expect(textsOf(model, "source_type")).toEqual(["Vinyl", "Digital Media"]);
    expect(sharedOf(model, "media_type")).toEqual({ key: "media_type", label: "介质类型", text: "Digital Media" });
  });
});

describe("对比模型：音频", () => {
  it("编码都相同、参数不同：格里只写参数，编码单独进“相同”；完整写法仍在 text 里", () => {
    const model = comparisonModel([version(1, { formats: [flac(16, 44100)] }), version(2, { formats: [flac(24, 96000)] })], idOf(1));
    expect(entriesOf(model)).toEqual([
      [{ spec: "16/44.1", codec: null, tracks: null, text: "FLAC · 16 bit / 44.1 kHz" }],
      [{ spec: "24/96", codec: null, tracks: null, text: "FLAC · 24 bit / 96 kHz" }],
    ]);
    expect(differsOf(model, "formats")).toEqual([false, true]);
    expect(sharedOf(model, "codec")).toEqual({ key: "codec", label: "编码", text: "FLAC" });
  });

  it("参数相同、编码不同也算不同：按完整文字比较，编码写在数字下面，不进“相同”", () => {
    const model = comparisonModel([version(1, { formats: [flac(16, 44100)] }), version(2, { formats: [{ ...flac(16, 44100), codec: "alac" }] })], idOf(1));
    expect(entriesOf(model)?.map((entries) => entries?.map(({ spec, codec }) => [spec, codec]))).toEqual([[["16/44.1", "FLAC"]], [["16/44.1", "ALAC"]]]);
    expect(differsOf(model, "formats")).toEqual([false, true]);
    expect(sharedOf(model, "codec")).toBeUndefined();
  });

  it("有一个发行没有格式、其余都是同一种编码：编码不进“相同”，写在有格式的格里", () => {
    const model = comparisonModel([version(1, { formats: [flac(16, 44100)] }), version(2, { formats: [] }), version(3, { formats: [flac(24, 96000)] })], idOf(1));
    expect(sharedOf(model, "codec")).toBeUndefined();
    expect(sharedOf(model, "formats")).toBeUndefined();
    expect(entriesOf(model)?.map((entries) => entries?.map(({ spec, codec }) => [spec, codec]) ?? null)).toEqual([[["16/44.1", "FLAC"]], null, [["24/96", "FLAC"]]]);
    expect(differsOf(model, "formats")).toEqual([false, true, true]);
  });

  it("整行相同时编码不另列一项", () => {
    const model = comparisonModel([version(1), version(2)], idOf(1));
    expect(sharedOf(model, "formats")?.text).toBe("FLAC · 16 bit / 44.1 kHz");
    expect(sharedOf(model, "codec")).toBeUndefined();
  });

  it("一个发行有多种格式：逐项列出并注明曲目数；只有一种时不写数量", () => {
    const mixed = [flac(24, 96000, 10), flac(16, 44100, 2)];
    const model = comparisonModel([version(1, { formats: mixed }), version(2, { formats: [flac(24, 96000, 12)] }), version(3, { formats: mixed })], idOf(1));
    expect(textsOf(model, "formats")).toEqual(["FLAC · 24 bit / 96 kHz（10 首）；FLAC · 16 bit / 44.1 kHz（2 首）", "FLAC · 24 bit / 96 kHz", "FLAC · 24 bit / 96 kHz（10 首）；FLAC · 16 bit / 44.1 kHz（2 首）"]);
    expect(entriesOf(model)?.map((entries) => entries?.map((entry) => entry.tracks))).toEqual([[10, 2], [null], [10, 2]]);
    expect(differsOf(model, "formats")).toEqual([false, true, false]);
  });

  it("参数未知时大号数字写编码，不重复写在下面；编码也未知时写“参数未知”", () => {
    const model = comparisonModel([version(1, { formats: [{ ...flac(null, null), codec: "aac" }] }), version(2, { formats: [{ ...flac(null, null), codec: null }] })], idOf(1));
    expect(entriesOf(model)?.map((entries) => entries?.map(({ spec, codec }) => [spec, codec]))).toEqual([[["AAC", null]], [["参数未知", null]]]);
  });
});

describe("对比模型：时长与曲目", () => {
  it("长度条按最长的时长，曲目数差相对基准；基准列与曲目数相同的列没有差", () => {
    const releases = [
      version(1, { duration_seconds: 1200, medium_count: 1, track_count: 10 }),
      version(2, { duration_seconds: 2400, medium_count: 2, track_count: 12 }),
      version(3, { duration_seconds: 600, medium_count: 1, track_count: 10 }),
    ];
    const first = contentsOf(comparisonModel(releases, idOf(1)));
    expect(first?.map((content) => content?.share)).toEqual([0.5, 1, 0.25]);
    expect(first?.map((content) => content?.delta)).toEqual([null, 2, null]);
    expect(first?.map((content) => content?.counts)).toEqual(["10 首", "2 张碟 · 12 首", "10 首"]);
    expect(contentsOf(comparisonModel(releases, idOf(2)))?.map((content) => content?.delta)).toEqual([-2, null, -2]);
  });

  it("时长未知：没有时长与长度条，完整写法写“时长未知”，不显示成 0:00；其余列仍按已知的最长时长", () => {
    const some = comparisonModel([version(1, { duration_seconds: 3661 }), version(2, { duration_seconds: null })], idOf(1));
    expect(contentsOf(some)?.map((content) => [content?.duration, content?.share])).toEqual([["1:01:01", 1], [null, null]]);
    expect(textsOf(some, "content")).toEqual(["1:01:01 · 1 首", "时长未知 · 1 首"]);
    expect(differsOf(some, "content")).toEqual([false, true]);
    const none = comparisonModel([version(1, { duration_seconds: null }), version(2, { duration_seconds: null })], idOf(1));
    expect(sharedOf(none, "content")?.text).toBe("时长未知 · 1 首");
  });

  it("按显示的时长比较：差零点几秒、写出来一样的算相同", () => {
    const model = comparisonModel([version(1, { duration_seconds: 240.1 }), version(2, { duration_seconds: 240.3 })], idOf(1));
    expect(sharedOf(model, "content")?.text).toBe("4:00 · 1 首");
    expect(rowOf(model, "content")).toBeUndefined();
  });
});
