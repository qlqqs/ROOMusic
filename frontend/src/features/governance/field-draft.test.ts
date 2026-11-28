import { describe, expect, it } from "vitest";
import { sampleBody } from "../../test/api-samples";
import { decodeCorrectionState, type CorrectableField, type CorrectionFieldDTO, type CorrectionStateDTO } from "./api/decoders";
import { displayValue } from "./labels";
import { baselineDraft, confirmScanDraft, draftOf, fieldError, normalizeText, planChanges, sortAlbumTypes, type DraftEdits } from "./field-draft";

const initial = decodeCorrectionState(sampleBody("corrections/get"));
const corrected = decodeCorrectionState(sampleBody("corrections/get-corrected"));

function fieldOf(state: CorrectionStateDTO, name: CorrectableField): CorrectionFieldDTO {
  const field = state.fields.find((item) => item.field === name);
  if (field === undefined) throw new Error(`状态里没有字段 ${name}`);
  return field;
}

describe("normalizeText", () => {
  it("去掉首尾空白并折叠内部空白，与后端一致", () => {
    expect(normalizeText("  新   标题\t\n续 ")).toBe("新 标题 续");
    expect(normalizeText("   ")).toBe("");
  });
});

describe("baselineDraft 与 draftOf", () => {
  it("没有修正是“使用扫描值”，文本预填扫描值；扫描值为空时预填空串", () => {
    expect(baselineDraft(fieldOf(initial, "title"))).toEqual({ mode: "scan", text: "Sample Symphonies", list: [] });
    expect(baselineDraft(fieldOf(initial, "year"))).toEqual({ mode: "scan", text: "1998", list: [] });
    const withoutScan: CorrectionFieldDTO = { field: "genre", scan_value: null, correction: null, auto: null, effective_value: null, uncertain: false };
    expect(baselineDraft(withoutScan)).toEqual({ mode: "scan", text: "", list: [] });
  });

  it("设值是“自定义”，设空是“留空”（保留扫描值作为再次自定义时的预填）", () => {
    expect(baselineDraft(fieldOf(corrected, "title"))).toEqual({ mode: "custom", text: "Sample Symphonies (corrected)", list: [] });
    expect(baselineDraft(fieldOf(corrected, "year"))).toEqual({ mode: "empty", text: "1998", list: [] });
  });

  it("动过的字段取用户的输入，没动过的取基线", () => {
    const edits: DraftEdits = { title: { mode: "custom", text: "我的标题", list: [] } };
    expect(draftOf(fieldOf(initial, "title"), edits)).toEqual({ mode: "custom", text: "我的标题", list: [] });
    expect(draftOf(fieldOf(initial, "genre"), edits)).toEqual({ mode: "scan", text: "", list: ["Classical", "Baroque"] });
  });
});

describe("fieldError", () => {
  it("使用扫描值永远没有错误", () => {
    expect(fieldError("title", { mode: "scan", text: "", list: [] })).toBeNull();
  });

  it("标题与专辑艺人不能留空，其余字段可以", () => {
    expect(fieldError("title", { mode: "empty", text: "", list: [] })).toBe("标题不能留空。");
    expect(fieldError("album_artist", { mode: "empty", text: "", list: [] })).toBe("专辑艺人不能留空。");
    for (const field of ["year", "genre", "label", "catalog_number", "edition", "barcode"] as const) {
      expect(fieldError(field, { mode: "empty", text: "", list: [] })).toBeNull();
    }
  });

  it("自定义的文本去掉空白后不能为空，并提示用“留空”清空", () => {
    expect(fieldError("label", { mode: "custom", text: "  \t ", list: [] })).toBe("请输入内容；要清空这个字段，请选择“留空”。");
    expect(fieldError("title", { mode: "custom", text: "", list: [] })).toBe("标题不能为空。");
    expect(fieldError("genre", { mode: "custom", text: " 古典 ", list: [] })).toBeNull();
  });

  it("流派最多 20 个，尚未加成标签的输入也计入数量", () => {
    const list = Array.from({ length: 20 }, (_, index) => `流派 ${index + 1}`);
    expect(fieldError("genre", { mode: "custom", text: "", list })).toBeNull();
    expect(fieldError("genre", { mode: "custom", text: "", list: [...list, "额外流派"] })).toBe("最多 20 个。");
    expect(fieldError("genre", { mode: "custom", text: "额外流派", list })).toBe("最多 20 个。");
  });

  it("年份必须是 1 到 9999 的整数，否则提示填写有效的年份", () => {
    for (const text of ["1", "1975", "9999", " 2001 "]) expect(fieldError("year", { mode: "custom", text, list: [] })).toBeNull();
    for (const text of ["0", "10000", "19.5", "二〇〇一", "1e3", "-5", "+5", "abc"]) {
      expect(fieldError("year", { mode: "custom", text, list: [] }), text).toBe("请填写有效的年份。");
    }
  });

  it("拒绝控制字符；文本不超过 4096 字节（中文按字节计），超限提示内容太长", () => {
    expect(fieldError("genre", { mode: "custom", text: "a\u0007b", list: [] })).toBe("含有不允许的字符。");
    expect(fieldError("genre", { mode: "custom", text: "x".repeat(4096), list: [] })).toBeNull();
    expect(fieldError("genre", { mode: "custom", text: "x".repeat(4097), list: [] })).toBe("内容太长了。");
    expect(fieldError("genre", { mode: "custom", text: "古".repeat(1365), list: [] })).toBeNull(); // 4095 字节
    expect(fieldError("genre", { mode: "custom", text: "古".repeat(1366), list: [] })).toBe("内容太长了。"); // 4098 字节
  });
});

describe("planChanges", () => {
  it("没动过的字段既不校验也不提交", () => {
    expect(planChanges(initial, {})).toEqual({ changes: {}, fields: [], errors: {} });
  });

  it("设值：文本规范化、年份是整数，流派标签与未加成标签的输入一起保存", () => {
    const planned = planChanges(initial, {
      title: { mode: "custom", text: "  新   标题 ", list: [] },
      year: { mode: "custom", text: " 1975 ", list: [] },
      genre: { mode: "custom", text: "Baroque", list: ["Classical"] },
    });
    expect(planned.changes).toEqual({
      title: { mode: "set", value: "新 标题" },
      year: { mode: "set", value: 1975 },
      genre: { mode: "set", value: ["Classical", "Baroque"] },
    });
    expect(planned.fields).toEqual(["title", "year", "genre"]);
    expect(planned.errors).toEqual({});
  });

  it("自定义里删光流派标签时按留空提交，不报错", () => {
    expect(planChanges(corrected, { genre: { mode: "custom", text: "", list: [] } })).toEqual({
      changes: { genre: { mode: "null" } },
      fields: ["genre"],
      errors: {},
    });
  });

  it("留空与恢复为扫描值", () => {
    expect(planChanges(initial, { year: { mode: "empty", text: "", list: [] } }).changes).toEqual({ year: { mode: "null" } });
    // 有修正时选“使用扫描值”是 clear；没有修正时选“使用扫描值”没有变化。
    expect(planChanges(corrected, { title: { mode: "scan", text: "", list: [] } }).changes).toEqual({ title: { mode: "clear" } });
    expect(planChanges(initial, { title: { mode: "scan", text: "", list: [] } }).changes).toEqual({});
  });

  it("相对基线没有变化的字段不提交（改回原样、重复选择同一个状态）", () => {
    expect(planChanges(corrected, { title: { mode: "custom", text: "Sample Symphonies (corrected)", list: [] } }).changes).toEqual({});
    expect(planChanges(corrected, { title: { mode: "custom", text: " Sample   Symphonies (corrected) ", list: [] } }).changes).toEqual({});
    expect(planChanges(corrected, { year: { mode: "empty", text: "", list: [] } }).changes).toEqual({});
    expect(planChanges(corrected, { genre: { mode: "custom", text: "", list: ["Romantic", "Classical"] } })).toEqual({ changes: {}, fields: [], errors: {} });
    expect(planChanges(corrected, { label: { mode: "custom", text: "Corrected Label", list: [] } }).changes).toEqual({});
    expect(planChanges(corrected, { label: { mode: "custom", text: "Another Label", list: [] } }).changes).toEqual({ label: { mode: "set", value: "Another Label" } });
  });

  it("有错误的字段只报告错误，不进入提交；其余字段照常提交", () => {
    const planned = planChanges(initial, { title: { mode: "empty", text: "", list: [] }, year: { mode: "custom", text: "abc", list: [] }, genre: { mode: "empty", text: "", list: [] } });
    expect(planned.errors).toEqual({ title: "标题不能留空。", year: "请填写有效的年份。" });
    expect(planned.changes).toEqual({ genre: { mode: "null" } });
    expect(planned.fields).toEqual(["genre"]);
  });

  it("字段按接口里的固定顺序，不是输入的顺序", () => {
    const planned = planChanges(initial, { barcode: { mode: "empty", text: "", list: [] }, title: { mode: "custom", text: "甲", list: [] } });
    expect(planned.fields).toEqual(["title", "barcode"]);
  });

  it("基线刷新后，动过的字段与最新的基线比较，没动过的字段不会被提交", () => {
    // 我只改了标题；别人在此期间把流派设成了空，基线刷新之后流派仍然不在我的提交里。
    const refreshed: CorrectionStateDTO = {
      ...initial,
      revision: 3,
      fields: initial.fields.map((field) => (field.field === "genre" ? { ...field, correction: { mode: "null" as const }, effective_value: null } : field)),
    };
    const edits: DraftEdits = { title: { mode: "custom", text: "我的标题", list: [] } };
    expect(planChanges(refreshed, edits).changes).toEqual({ title: { mode: "set", value: "我的标题" } });
    expect(draftOf(fieldOf(refreshed, "genre"), edits).mode).toBe("empty");
  });
});

describe("专辑类型", () => {
  // 专辑类型的修正状态：样本之外单独构造，扫描值来自本地标签。
  const typeField = (scan: string[] | null, correction: CorrectionFieldDTO["correction"] = null): CorrectionFieldDTO => ({
    field: "album_type",
    scan_value: scan,
    correction,
    auto: null,
    effective_value: correction === null ? scan : correction.mode === "null" ? null : (correction.value ?? null),
    uncertain: false,
  });
  const stateWith = (field: CorrectionFieldDTO): CorrectionStateDTO => ({ release_id: initial.release_id, revision: 3, fields: [field] });

  it("修改记录与对话框里的值：专辑类型用“ + ”连接，流派仍用“ · ”", () => {
    expect(displayValue(["Album", "Live"], "album_type")).toBe("Album + Live");
    expect(displayValue(["Jazz", "Funk"], "genre")).toBe("Jazz · Funk");
  });

  it("按规范顺序提交：主类型在前，副类型按类型表顺序，表外的值去掉", () => {
    expect(sortAlbumTypes(["Live", "Bogus", "Compilation", "Album"])).toEqual(["Album", "Compilation", "Live"]);
    expect(planChanges(stateWith(typeField(["Single"])), { album_type: { mode: "custom", text: "", list: ["Live", "Album"] } }).changes).toEqual({
      album_type: { mode: "set", value: ["Album", "Live"] },
    });
  });

  it("主类型只能选一个；一个都没选按留空提交；与已有修正相同（顺序不同也算相同）不提交", () => {
    expect(fieldError("album_type", { mode: "custom", text: "", list: ["Album", "Single"] })).toBe("主类型只能选一个。");
    expect(planChanges(stateWith(typeField(["Album"])), { album_type: { mode: "custom", text: "", list: [] } }).changes).toEqual({ album_type: { mode: "null" } });
    const corrected = stateWith(typeField(null, { mode: "set", value: ["Album", "Live"] }));
    expect(planChanges(corrected, { album_type: { mode: "custom", text: "", list: ["Live", "Album"] } })).toEqual({ changes: {}, fields: [], errors: {} });
  });
});

describe("confirmScanDraft", () => {
  it("把当前扫描值存为修正；提交的是 set，值等于扫描值", () => {
    const title = fieldOf(initial, "title");
    expect(confirmScanDraft(title)).toEqual({ mode: "custom", text: "Sample Symphonies", list: [] });
    expect(planChanges(initial, { title: confirmScanDraft(title) }).changes).toEqual({ title: { mode: "set", value: "Sample Symphonies" } });
    expect(planChanges(initial, { year: confirmScanDraft(fieldOf(initial, "year")) }).changes).toEqual({ year: { mode: "set", value: 1998 } });
  });

  it("扫描值为空时确认的是“空”", () => {
    const missing: CorrectionFieldDTO = { field: "genre", scan_value: null, correction: null, auto: null, effective_value: null, uncertain: true };
    expect(confirmScanDraft(missing)).toEqual({ mode: "empty", text: "", list: [] });
  });
});

describe("新增的发行字段", () => {
  const custom = (text: string) => ({ mode: "custom" as const, text, list: [] });

  it("发行日期与首发日期按精度填写，月与日要真实存在", () => {
    for (const field of ["release_date", "first_release_date"] as const) {
      expect(fieldError(field, custom("2021"))).toBeNull();
      expect(fieldError(field, custom("2021-05"))).toBeNull();
      expect(fieldError(field, custom("2020-02-29"))).toBeNull();
      expect(fieldError(field, custom("2021-02-29"))).toBe("请按 2021、2021-05 或 2021-05-14 填写。");
      expect(fieldError(field, custom("2021-13"))).toBe("请按 2021、2021-05 或 2021-05-14 填写。");
      expect(fieldError(field, custom("May 2021"))).toBe("请按 2021、2021-05 或 2021-05-14 填写。");
      expect(fieldError(field, { mode: "empty", text: "", list: [] })).toBeNull();
    }
  });

  it("地区是两位代码，提交时转成大写", () => {
    expect(fieldError("country", custom("jp"))).toBeNull();
    expect(fieldError("country", custom("Japan"))).toBe("请填写两位地区代码，如 CN、JP、US；全球写 XW。");
    const state = decodeCorrectionState(sampleBody("corrections/get"));
    expect(planChanges(state, { country: custom("jp") }).changes).toEqual({ country: { mode: "set", value: "JP" } });
  });

  it("显示名不能留空", () => {
    expect(fieldError("album_title", { mode: "empty", text: "", list: [] })).toBe("专辑名（显示名）不能留空。");
  });
});
